package console

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

// The old format omitted false, so there was no way to tell an untouched
// default from Off. Apply the new default once and respect all later edits.
func (db *catalog) enableDiscussionDefaults() {
	if db.DiscussionDefaults {
		return
	}
	db.DiscussionDefaults = true
	for i := range db.Projects {
		p := &db.Projects[i]
		if !p.DiscussionContext {
			p.DiscussionContext, p.MergedDiscussions = true, true
			p.PolicyRevision = rand.Text()
		}
	}
}

type checkTarget struct {
	run     Run
	project Project
	app     *github.App
}

// Only the newest job on a PR is eligible, even if a later attempt has
// merely been queued. A shared head cannot identify two different PRs.
func (s *Service) checkTargets() []checkTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app == nil || s.closing || !s.cfg.Live {
		return nil
	}
	type key struct {
		id     string
		number int
	}
	seen := map[key]bool{}
	type revision struct{ id, sha string }
	heads := map[revision]int{}
	var targets []checkTarget
	for _, r := range s.db.Runs {
		if r.Number <= 0 {
			continue
		}
		k := key{r.ProjectID, r.Number}
		if seen[k] {
			continue
		}
		seen[k] = true
		heads[revision{r.ProjectID, r.Head}]++
		d := r.CheckDecision
		if r.StartedAt == nil || r.FinishedAt == nil || d == nil || r.DiscussionGate == nil || r.DiscussionGate.Unavailable ||
			r.Status != "completed" && r.Status != "partial" || r.GateConclusion != d.Reason.Conclusion() ||
			!d.Refreshed && d.Reason != github.CheckFinding && d.Reason != github.CheckDiscussions {
			continue
		}
		p := s.db.project(r.ProjectID)
		if p == nil || !p.Enabled || p.Gate == "off" || p.Gate != d.Mode || p.Repo != r.Repo {
			continue
		}
		targets = append(targets, checkTarget{r, *p, s.app})
	}
	out := targets[:0]
	for _, v := range targets {
		if heads[revision{v.project.ID, v.run.Head}] == 1 {
			out = append(out, v)
		}
	}
	return out
}

// Bound API use independently of the review queue. A refresh never starts
// another model job or creates a comment, review or check.
func (s *Service) refreshChecks(ctx context.Context) {
	defer close(s.checksDone)
	due := map[string]time.Time{}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-timer.C:
			targets := s.checkTargets()
			next := make(map[string]time.Time, len(targets))
			var selected *checkTarget
			for i, t := range targets {
				at := due[t.run.ID]
				next[t.run.ID] = at
				if !at.After(now) && (selected == nil || at.Before(due[selected.run.ID])) {
					selected = &targets[i]
				}
			}
			due = next
			if selected != nil {
				work, cancel := context.WithTimeout(ctx, 30*time.Second)
				delay := s.refreshCheck(work, *selected)
				cancel()
				due[selected.run.ID] = time.Now().Add(delay)
			}
			timer.Reset(5 * time.Second)
		}
	}
}

func (s *Service) currentCheck(t checkTarget) bool {
	for _, candidate := range s.checkTargets() {
		if candidate.run.ID == t.run.ID && candidate.app == t.app && candidate.project.PolicyRevision == t.project.PolicyRevision && candidate.run.CheckDecision == t.run.CheckDecision && candidate.run.GitHubReport == t.run.GitHubReport {
			return true
		}
	}
	return false
}

func (s *Service) refreshCheck(ctx context.Context, t checkTarget) time.Duration {
	p, r := t.project, t.run
	reader, err := t.app.InboxClientFor(ctx, p.Installation, p.Repo)
	if err != nil {
		return time.Minute
	}
	meta, err := reader.Repository(ctx, p.Repo)
	if err != nil || meta.ID != p.RepositoryID || meta.Installation != p.Installation || meta.Disabled || meta.Archived || meta.Private != p.Private {
		return time.Minute
	}
	same := func() bool {
		pr, e := reader.ReadPR(ctx, p.Repo, r.Number)
		return e == nil && pr.State == "open" && pr.Base.Repo.ID == p.RepositoryID && pr.Base.Ref == r.BaseRef && pr.Base.SHA == r.Base && pr.Head.SHA == r.Head && pr.NeedsApproval(meta) == r.Restricted
	}
	if !same() {
		return 15 * time.Minute
	}
	status, anchors, err := reader.ResolvedFindings(ctx, p.Repo, r.Number)
	if err != nil {
		return time.Minute
	}
	reason, summary, change := r.Reconsider(p.Repo, r.Number, status, anchors)
	if !change {
		return time.Minute
	}
	writer, err := t.app.ChecksClientFor(ctx, p.Installation, p.Repo)
	if err != nil || !same() {
		return time.Minute
	}
	d := *r.CheckDecision
	check, err := writer.CurrentCheck(ctx, p.Repo, r.Head, d.ID, *r.StartedAt, *r.FinishedAt, d.Reason)
	if err != nil || !s.currentCheck(t) || ctx.Err() != nil {
		return time.Minute
	}
	if check.Finish(ctx, reason, summary) != nil {
		return time.Minute
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	live := s.db.run(r.ID)
	if live != nil && live.CheckDecision == r.CheckDecision {
		d.ID, d.Reason, d.Refreshed = check.ID(), reason, true
		live.CheckDecision = &d
		live.GateConclusion = reason.Conclusion()
		live.DiscussionGate = &review.DiscussionGate{DiscussionStatus: status}
		s.persist()
	}
	return time.Minute
}
