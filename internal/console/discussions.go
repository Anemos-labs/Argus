package console

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

// checkDiscussions is an on-demand, PR-wide read. It neither records a sync
// for one report nor publishes a new check. The caller supplies only a run ID.
func (s *Service) checkDiscussions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		reject(w, 400, "Select a saved review to check its discussions.")
		return
	}
	if !body(w, r, &struct{}{}) {
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	run := s.db.run(id)
	if !s.cfg.Live || s.closing || s.app == nil || run == nil || run.FinishedAt == nil ||
		(run.Status != "completed" && run.Status != "partial") || run.Number < 1 || run.DiscussionGate == nil {
		s.mu.Unlock()
		reject(w, 409, "Open a finished review with a recorded discussion check.")
		return
	}
	project := s.db.project(run.ProjectID)
	if project == nil || !project.Enabled || project.Repo != run.Repo {
		s.mu.Unlock()
		reject(w, 409, reportChanged)
		return
	}
	p, app, number, gate, report := *project, s.app, run.Number, run.DiscussionGate, run.GitHubReport
	expected := max(gate.Total, run.Posted)
	if report != nil {
		expected = max(expected, report.Shown)
	}
	s.mu.Unlock()

	const unavailable = "Could not verify all Argus discussions. Check the PR on GitHub."
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	client, err := app.InboxClientFor(ctx, p.Installation, p.Repo)
	if err != nil {
		reject(w, 502, unavailable)
		return
	}
	meta, err := client.Repository(ctx, p.Repo)
	if err != nil || meta.ID != p.RepositoryID || meta.Installation != p.Installation || meta.Private != p.Private || meta.Disabled {
		reject(w, 409, reportChanged)
		return
	}
	result, err := client.ReviewChecklist(ctx, p.Repo, number)
	if err != nil || result.Total < expected {
		reject(w, 502, unavailable)
		return
	}
	s.mu.Lock()
	latest, active := s.db.run(id), s.db.project(p.ID)
	current := s.cfg.Live && !s.closing && s.app == app && latest != nil && latest.DiscussionGate == gate && latest.GitHubReport == report &&
		latest.ProjectID == p.ID && latest.Number == number && latest.Repo == p.Repo && active != nil && active.Enabled &&
		active.scope() == p.scope() && active.Private == p.Private && active.PolicyRevision == p.PolicyRevision
	s.mu.Unlock()
	if !current || ctx.Err() != nil {
		reject(w, 409, reportChanged)
		return
	}
	response(w, 200, result)
}

// A mode change only updates the conversation comment. Keep the previously
// confirmed roots available for replies and metadata sync after a retry.
func retainDiscussions(next, prior *review.GitHubReport) {
	if len(next.Threads) == 0 {
		next.Threads = slices.Clone(prior.Threads)
		next.SyncedAt = prior.SyncedAt
		return
	}
	have := make(map[int]bool)
	for _, t := range next.Threads {
		have[t.Index] = true
	}
	for _, t := range prior.Threads {
		if !have[t.Index] {
			next.Threads = append(next.Threads, t)
		}
	}
	// Do not give a mixture of old and new observations a single timestamp.
	next.SyncedAt = nil
}

// Discussions on earlier revisions may still be open. A sync checks the
// repository identity, not equality with the current head. Never infer
// resolution from a missing thread or fetch the text of anyone's replies.
func (s *Service) syncDiscussions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !body(w, r, &struct{}{}) {
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	run := s.db.run(id)
	if !s.reportsAvailable() || run == nil || !run.Restricted || run.Reason != "manual" || run.FinishedAt == nil || run.Number < 1 || run.GitHubReport == nil || len(run.GitHubReport.Threads) == 0 {
		s.mu.Unlock()
		reject(w, 409, "No published discussions are available for this review.")
		return
	}
	project := s.db.project(run.ProjectID)
	if project == nil || !project.Enabled || project.Repo != run.Repo {
		s.mu.Unlock()
		reject(w, 409, reportChanged)
		return
	}
	p, app, number, prior, n := *project, s.app, run.Number, run.GitHubReport, len(run.Findings)
	s.mu.Unlock()

	const unavailable = "Could not verify every discussion. The last successful sync is unchanged."
	client, err := app.InboxClientFor(r.Context(), p.Installation, p.Repo)
	if err != nil {
		reject(w, 502, unavailable)
		return
	}
	meta, err := client.Repository(r.Context(), p.Repo)
	if err != nil || meta.ID != p.RepositoryID || meta.Installation != p.Installation || meta.Private != p.Private || meta.Disabled {
		reject(w, 409, reportChanged)
		return
	}
	states, err := client.ReviewThreadStates(r.Context(), p.Repo, number)
	if err != nil {
		reject(w, 502, unavailable)
		return
	}
	prefix := fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r", p.Repo, number)
	threads := slices.Clone(prior.Threads)
	seen := make(map[int]bool)
	for i, t := range threads {
		raw, ok := strings.CutPrefix(t.URL, prefix)
		root, err := strconv.ParseInt(raw, 10, 64)
		state, found := states[root]
		if !ok || err != nil || root < 1 || strconv.FormatInt(root, 10) != raw || !found || t.Index < 0 || t.Index >= n || seen[t.Index] {
			reject(w, 502, unavailable)
			return
		}
		delete(states, root)
		seen[t.Index] = true
		threads[i].Resolved, threads[i].Outdated, threads[i].Replies = state.Resolved, state.Outdated, state.Replies
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	latest := s.db.run(id)
	active := s.db.project(p.ID)
	if !s.reportsAvailable() || app != s.app || latest == nil || latest.GitHubReport != prior || active == nil || active.PolicyRevision != p.PolicyRevision || r.Context().Err() != nil {
		reject(w, 409, "Report changed. Refresh the review and sync again.")
		return
	}
	stamp := time.Now().UTC()
	receipt := *prior
	receipt.Threads, receipt.SyncedAt = threads, &stamp
	next := s.db.clone()
	next.run(id).GitHubReport = &receipt
	if !s.commit(next) {
		reject(w, 500, "Could not save discussion status.")
		return
	}
	ok(w)
}
