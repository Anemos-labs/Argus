package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

type removalRequest struct {
	Repo    string
	Confirm bool
}

// Standard struct decoding accepts repeated fields and can leave an earlier
// true value in place when a later value is null. Destructive requests must
// express a single, unambiguous choice for both fields.
func (v *removalRequest) UnmarshalJSON(data []byte) error {
	invalid := errors.New("invalid project removal confirmation")
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	var repo *string
	var confirm *bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return invalid
		}
		switch key {
		case "repo":
			if repo != nil || d.Decode(&repo) != nil || repo == nil {
				return invalid
			}
		case "confirm":
			if confirm != nil || d.Decode(&confirm) != nil || confirm == nil {
				return invalid
			}
		default:
			return invalid
		}
	}
	if _, err := d.Token(); err != nil || repo == nil || confirm == nil {
		return invalid
	}
	v.Repo, v.Confirm = *repo, *confirm
	return nil
}

// projectBusy runs under Service.mu, which excludes queue admission. A
// canceled worker can still be finishing disk writes after its history entry
// shows a completion time, so also consult the queue's live snapshot.
func (s *Service) projectBusy(p Project) bool {
	for _, run := range s.db.Runs {
		if run.ProjectID == p.ID && run.FinishedAt == nil {
			return true
		}
	}
	waiting, running := s.q.Snapshot()
	match := func(job webhook.Job) bool {
		if job.Installation != p.Installation {
			return false
		}
		if job.RepositoryID == 0 {
			return strings.EqualFold(job.Repo, p.Repo)
		}
		return job.RepositoryID == p.RepositoryID
	}
	return slices.ContainsFunc(waiting, match) || slices.ContainsFunc(running, match)
}

func (s *Service) removeProject(w http.ResponseWriter, r *http.Request) {
	var req removalRequest
	if !body(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := s.db.project(r.PathValue("id"))
	if found == nil {
		reject(w, 404, "Project not found.")
		return
	}
	p := *found
	if !req.Confirm || req.Repo != p.Repo {
		reject(w, 400, "Enter the exact owner/repository and confirm removal.")
		return
	}
	if p.Installation <= 0 || p.RepositoryID <= 0 || p.ID != projectID(p.Installation, p.RepositoryID) || !github.ValidRepo(p.Repo) {
		reject(w, 500, "Could not verify the stored project identity.")
		return
	}
	if s.projectBusy(p) {
		reject(w, 409, "Stop this project's queued and running jobs and wait for workers to exit.")
		return
	}
	if r.Context().Err() != nil {
		reject(w, 408, "Request ended before removal started.")
		return
	}

	// Commit the pause first. A crash or partial cleanup leaves an explicit,
	// retryable project with webhook admission disabled. Remove the catalog
	// entry last so the authoritative ID remains available for any retry.
	paused := s.db.clone()
	paused.project(p.ID).Enabled = false
	if !s.commit(paused) {
		reject(w, 500, "Could not pause the project. No data was removed.")
		return
	}
	if s.app != nil {
		s.app.ForgetRepository(p.Installation, p.Repo)
	}
	// Complete an authorized removal even if the browser disconnects.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	if err := codemap.Remove(ctx, codemap.Request{
		CacheDir: s.cfg.Review.CacheDir, Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo,
	}); err != nil {
		reject(w, 500, "Project paused. Check local map storage and retry removal.")
		return
	}
	if err := s.mem.RemoveProject(p.scope()); err != nil {
		reject(w, 500, "Project paused. Check local memory storage and retry removal.")
		return
	}
	next := s.db.clone()
	delete(next.AutomaticUsage, p.ID)
	delete(next.MapChecks, p.ID)
	next.Runs = slices.DeleteFunc(next.Runs, func(run Run) bool { return run.ProjectID == p.ID })
	next.Projects = slices.DeleteFunc(next.Projects, func(project Project) bool { return project.ID == p.ID })
	if !s.commit(next) {
		reject(w, 500, "Project paused. Check local catalog storage and retry removal.")
		return
	}
	ok(w)
}
