package console

import (
	"context"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/anemos-labs/argus/internal/github"
)

const (
	pullStatusLimit   = 30
	pullStatusTTL     = 30 * time.Second
	pullStatusTimeout = 8 * time.Second
)

type pullStatusRow struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	Head    string `json:"head"`
	Base    string `json:"base"`
	BaseRef string `json:"baseRef"`
}

type pullStatusResponse struct {
	Pulls []pullStatusRow `json:"pulls"`
}

// Catalog order is newest admission first. A new attempt for a PR should
// never be compared against a status observed before its admission.
type pullStatusTarget struct {
	number int
	runID  string
}

func retainedPulls(db *catalog, p Project) []pullStatusTarget {
	seen := make(map[int]bool)
	var targets []pullStatusTarget
	for i := range db.Runs {
		r := &db.Runs[i]
		if r.ProjectID != p.ID || !strings.EqualFold(r.Repo, p.Repo) || r.Number < 1 || r.Number > math.MaxInt32 || seen[r.Number] {
			continue
		}
		seen[r.Number] = true
		targets = append(targets, pullStatusTarget{number: r.Number, runID: r.ID})
		if len(targets) == pullStatusLimit {
			break
		}
	}
	return targets
}

// This cache is display-only and guarded by Service.mu. Nothing here enters
// the catalog, project policies, approval permits or review admission.
type pullStatusCache struct {
	projects map[string]*projectPullStatuses
	slots    chan struct{}
}

type projectPullStatuses struct {
	app              weak.Pointer[github.App] // Do not retain replaced App credentials.
	revision         string
	rows             map[pullStatusTarget]pullObservation
	done             chan struct{}
	unavailableUntil time.Time
}

type pullObservation struct {
	row     pullStatusRow
	expires time.Time
}

func (s *Service) pullCache(p Project) *projectPullStatuses {
	cache := &s.pullStatuses
	if cache.projects == nil {
		cache.projects = make(map[string]*projectPullStatuses)
		cache.slots = make(chan struct{}, 8)
	}
	if len(cache.projects) >= maxProjects {
		for id := range cache.projects {
			if s.db.project(id) == nil {
				delete(cache.projects, id)
			}
		}
	}
	entry := cache.projects[p.ID]
	if entry == nil || entry.app.Value() != s.app || entry.revision != p.PolicyRevision {
		entry = &projectPullStatuses{app: weak.Make(s.app), revision: p.PolicyRevision}
		cache.projects[p.ID] = entry
	}
	return entry
}

// pullStatus accepts only an enrolled project ID. All PR numbers come from
// retained runs. Every read runs under the initiating HTTP request deadline.
func (s *Service) pullStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		reject(w, 400, "Pull request status uses retained reviews only.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), pullStatusTimeout)
	defer cancel()
	s.mu.Lock()
	p := s.db.project(r.PathValue("id"))
	if p == nil {
		s.mu.Unlock()
		reject(w, 404, "Project not found.")
		return
	}
	if s.closing || !s.cfg.Live || s.app == nil || !p.Enabled {
		s.mu.Unlock()
		reject(w, 409, "Enable this project on a connected deployment first.")
		return
	}
	prj, app := *p, s.app
	targets := retainedPulls(&s.db, prj)
	result := pullStatusResponse{Pulls: []pullStatusRow{}}
	if len(targets) == 0 {
		s.mu.Unlock()
		response(w, 200, result)
		return
	}
	const unavailable = "Could not verify pull request status on GitHub."
	entry := s.pullCache(prj)
	if done := entry.done; done != nil {
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			reject(w, 502, unavailable)
			return
		}
		s.mu.Lock()
	} else if !time.Now().Before(entry.unavailableUntil) {
		now := time.Now()
		kept := make(map[pullStatusTarget]pullObservation, len(targets))
		var need []pullStatusTarget
		for _, target := range targets {
			if cached := entry.rows[target]; now.Before(cached.expires) {
				kept[target] = cached
			} else {
				need = append(need, target)
			}
		}
		if len(need) > 0 {
			entry.done = make(chan struct{})
			slots := s.pullStatuses.slots
			s.mu.Unlock()
			rows, ok := readPullStatuses(ctx, app, prj, need, slots)
			s.mu.Lock()
			if r.Context().Err() == nil {
				if !ok {
					entry.rows = nil
					entry.unavailableUntil = time.Now().Add(pullStatusTTL)
				} else {
					for i, target := range need {
						kept[target] = rows[i]
					}
					entry.rows = kept
				}
			}
			close(entry.done)
			entry.done = nil
		}
	}

	// A refresh, removal or app rotation may have raced the remote reads.
	// A pruned run may also have fallen outside the retained window.
	current := s.db.project(prj.ID)
	if current == nil || !current.Enabled || current.scope() != prj.scope() || current.Private != prj.Private ||
		current.PolicyRevision != prj.PolicyRevision || s.closing || !s.cfg.Live || s.app != app {
		s.mu.Unlock()
		reject(w, 409, "Project access changed. Refresh the project list.")
		return
	}
	now := time.Now()
	if now.Before(entry.unavailableUntil) {
		s.mu.Unlock()
		reject(w, 502, unavailable)
		return
	}
	for _, target := range retainedPulls(&s.db, *current) {
		if observed := entry.rows[target]; observed.row.Number > 0 && now.Before(observed.expires) {
			result.Pulls = append(result.Pulls, observed.row)
		}
	}
	s.mu.Unlock()
	response(w, 200, result)
}

// Up to four concurrent reads for this project and eight across the service.
// A missing or inconsistent individual PR contributes no row. Briefly cache
// these misses as well, so a failed request cannot amplify dashboard traffic.
func readPullStatuses(ctx context.Context, app *github.App, p Project, targets []pullStatusTarget, slots chan struct{}) ([]pullObservation, bool) {
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	client, err := app.InboxClientFor(ctx, p.Installation, p.Repo)
	if err != nil {
		<-slots
		return nil, false
	}
	meta, err := client.Repository(ctx, p.Repo)
	<-slots
	if err != nil || meta.Installation != p.Installation || meta.ID != p.RepositoryID || meta.Private != p.Private || meta.Disabled || meta.Archived {
		return nil, false
	}
	rows := make([]pullObservation, len(targets))
	next := make(chan int, len(targets))
	for i := range targets {
		next <- i
	}
	close(next)
	var wg sync.WaitGroup
	for range min(4, len(targets)) {
		wg.Go(func() {
			for i := range next {
				select {
				case slots <- struct{}{}:
				case <-ctx.Done():
					return
				}
				pr, err := client.ReadPR(ctx, p.Repo, targets[i].number)
				<-slots
				if err == nil && pr.Base.Repo.ID == p.RepositoryID && len(pr.Head.SHA) == len(pr.Base.SHA) {
					rows[i] = observePull(pr)
				}
			}
		})
	}
	wg.Wait()
	missing := time.Now().Add(pullStatusTTL)
	for i := range rows {
		if rows[i].row.Number == 0 {
			rows[i].expires = missing
		}
	}
	return rows, true
}

func observePull(pr *github.PullRequest) pullObservation {
	ttl := pullStatusTTL
	state := pr.State
	switch {
	case state == "open" && (pr.Merged == nil || !*pr.Merged):
	case state == "closed" && pr.Merged != nil:
		ttl = 2 * time.Minute
		if *pr.Merged {
			state = "merged"
			ttl = 15 * time.Minute
		}
	default:
		return pullObservation{}
	}
	return pullObservation{
		row:     pullStatusRow{Number: pr.Number, State: state, Head: pr.Head.SHA, Base: pr.Base.SHA, BaseRef: pr.Base.Ref},
		expires: time.Now().Add(ttl),
	}
}
