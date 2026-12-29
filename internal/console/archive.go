package console

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/reviewer/internal/codemap"
	"github.com/anemos-labs/reviewer/internal/github"
	"github.com/anemos-labs/reviewer/internal/webhook"
)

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
	var req struct {
		Repo    string `json:"repo"`
		Confirm bool   `json:"confirm"`
	}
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
	next.Runs = slices.DeleteFunc(next.Runs, func(run Run) bool { return run.ProjectID == p.ID })
	next.Projects = slices.DeleteFunc(next.Projects, func(project Project) bool { return project.ID == p.ID })
	if !s.commit(next) {
		reject(w, 500, "Project paused. Check local catalog storage and retry removal.")
		return
	}
	ok(w)
}
