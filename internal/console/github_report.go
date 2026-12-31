package console

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"time"

	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

// A saved report has its own one-use authorization. It can never start a
// worker or enable future publication. The browser cannot supply Markdown.
type reportPermit struct {
	permit
	runID, mode, digest string
}

type reportPreview struct {
	Threads    []review.ThreadDraft `json:"threads,omitempty"`
	ReviewBody string               `json:"reviewBody,omitempty"`
	Head       string               `json:"head"`
	Base       string               `json:"base"`
	Repo       string               `json:"repo"`
	Number     int                  `json:"number"`
	Mode       string               `json:"mode"`
	Body       string               `json:"body"`
	Shown      int                  `json:"shown"`
	Withheld   int                  `json:"withheld"`
	Permit     string               `json:"permit"`
}

// All service state checks are made under s.mu. Network calls use a snapshot.
func (s *Service) reportsAvailable() bool {
	return s.cfg.Live && s.cfg.Review.FileOnly && s.app != nil && !s.closing
}

// Preview and delivery both bind the comparison to currently retained history.
// The one-use authorization covers the resulting Markdown.
func (s *Service) publicationOutcome(r *Run) review.Outcome {
	return r.Outcome.WithLocationChanges(reportLocations(s.db.Runs, r, r.Outcome))
}

func (s *Service) savedReport(id, mode string) (reportPermit, reportPreview, bool) {
	r := s.db.run(id)
	if !s.reportsAvailable() || r == nil || r.Reason != "manual" || !r.Restricted || r.FinishedAt == nil ||
		r.BaseRef == "" || !r.Coverage.HasReviewedFiles() {
		return reportPermit{}, reportPreview{}, false
	}
	p := s.db.project(r.ProjectID)
	if p == nil || !p.Enabled || p.Repo != r.Repo {
		return reportPermit{}, reportPreview{}, false
	}
	// Do not allow a saved older run to overwrite a newer publication
	// or race the next review of this same PR.
	for i := range s.db.Runs {
		newer := &s.db.Runs[i]
		if newer.ID == id {
			break
		}
		if newer.ProjectID == p.ID && newer.Number == r.Number && (newer.FinishedAt == nil ||
			newer.GitHubReport != nil && (newer.GitHubReport.URL != "" || len(newer.GitHubReport.Threads) > 0)) {
			return reportPermit{}, reportPreview{}, false
		}
	}
	outcome := s.publicationOutcome(r)
	out := reportPreview{Head: r.Head, Base: r.Base, Repo: r.Repo, Number: r.Number, Mode: mode}
	if mode == "threads" {
		plan, err := review.GitHubThreadPlan(r.Repo, r.Number, outcome)
		if err != nil {
			return reportPermit{}, reportPreview{}, false
		}
		out.Body, out.Shown, out.Withheld = plan.Body, plan.Shown, plan.Withheld
		out.Threads, out.ReviewBody = plan.Threads, plan.ReviewBody
	} else {
		var err error
		out.Body, out.Shown, out.Withheld, err = review.GitHubReportBody(r.Repo, r.Number, outcome, mode)
		if err != nil {
			return reportPermit{}, reportPreview{}, false
		}
	}
	// Bind every inline draft, its original index and the review introduction
	// in addition to the summary. GitHub assigns the discussion IDs later.
	encoded, err := json.Marshal(out)
	if err != nil {
		return reportPermit{}, reportPreview{}, false
	}
	a := reportPermit{permit: permit{app: s.app, project: approvalProject(*p), number: r.Number, fileOnly: true,
		expires: time.Now().Add(permitLifetime), approval: webhook.Approval{Head: r.Head, Base: r.Base, BaseRef: r.BaseRef, Restricted: true}},
		runID: id, mode: mode, digest: permitKey(string(encoded))}
	return a, out, true
}

func (a reportPermit) matches(b reportPermit) bool {
	return a.runID == b.runID && a.mode == b.mode && a.digest == b.digest && a.number == b.number &&
		a.approval.BaseRef == b.approval.BaseRef && time.Now().Before(a.expires) &&
		approvalCurrent(b.project, a.permit, b.app, b.fileOnly)
}

func (a reportPermit) currentRevision(ctx context.Context) bool {
	p := a.project
	client, err := a.app.InboxClientFor(ctx, p.Installation, p.Repo)
	if err != nil {
		return false
	}
	meta, err := client.Repository(ctx, p.Repo)
	if err != nil || meta.Installation != p.Installation || meta.ID != p.RepositoryID || meta.Private != p.Private || meta.Disabled || meta.Archived {
		return false
	}
	pr, err := client.ReadPR(ctx, p.Repo, a.number)
	return err == nil && pr.State == "open" && pr.Base.Repo.ID == p.RepositoryID && pr.NeedsApproval(meta) &&
		pr.Base.Ref == a.approval.BaseRef && pr.Base.SHA == a.approval.Base && pr.Head.SHA == a.approval.Head
}

const reportChanged = "Project access, saved results or the GitHub revision changed. Preview the current review again."

func (s *Service) previewReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Mode string `json:"mode"`
	}
	if !body(w, r, &req) {
		return
	}
	if req.Mode == "" {
		req.Mode = "findings"
	}
	if req.Mode != "threads" && req.Mode != "findings" && req.Mode != "summary" {
		reject(w, 400, "Choose a GitHub report format.")
		return
	}
	s.mu.Lock()
	a, out, ok := s.savedReport(r.PathValue("id"), req.Mode)
	s.mu.Unlock()
	if !ok || !a.currentRevision(r.Context()) {
		reject(w, 409, reportChanged)
		return
	}

	s.mu.Lock()
	now := time.Now()
	for key, prior := range s.reportPermits {
		if !now.Before(prior.expires) {
			delete(s.reportPermits, key)
		}
	}
	current, _, ok := s.savedReport(a.runID, a.mode)
	if !ok || !a.matches(current) || r.Context().Err() != nil {
		s.mu.Unlock()
		reject(w, 409, reportChanged)
		return
	}
	if len(s.reportPermits) >= maxPermits {
		s.mu.Unlock()
		reject(w, 429, "Too many active previews. Wait a few minutes and try again.")
		return
	}
	if s.reportPermits == nil {
		s.reportPermits = make(map[string]reportPermit)
	}
	out.Permit = rand.Text()
	s.reportPermits[permitKey(out.Permit)] = a
	s.mu.Unlock()
	response(w, 200, out)
}

func (s *Service) postReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Mode   string `json:"mode"`
		Permit string `json:"permit"`
	}
	if !body(w, r, &req) {
		return
	}
	if req.Permit == "" || len(req.Permit) > 128 || (req.Mode != "threads" && req.Mode != "findings" && req.Mode != "summary") {
		reject(w, 400, "Confirm a preview before publishing.")
		return
	}
	key := permitKey(req.Permit)
	s.mu.Lock()
	a, found := s.reportPermits[key]
	delete(s.reportPermits, key)
	b, out, ok := s.savedReport(r.PathValue("id"), req.Mode)
	if found && ok && a.matches(b) {
		// A report cannot be erased locally while GitHub is accepting it.
		if s.postingReports == nil {
			s.postingReports = make(map[string]int)
		}
		s.postingReports[a.runID]++
		defer func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.postingReports[a.runID]--
			if s.postingReports[a.runID] == 0 {
				delete(s.postingReports, a.runID)
			}
		}()
	}
	s.mu.Unlock()
	if !found || !ok || !a.matches(b) || !a.currentRevision(r.Context()) {
		reject(w, 409, reportChanged)
		return
	}
	client, err := a.app.ClientFor(r.Context(), a.project.Installation, a.project.Repo)
	if err != nil {
		reject(w, 502, "Could not obtain GitHub App access to post this report.")
		return
	}
	s.mu.Lock()
	current, _, ok := s.savedReport(a.runID, a.mode)
	var outcome review.Outcome
	if ok {
		outcome = s.publicationOutcome(s.db.run(a.runID))
	}
	s.mu.Unlock()
	if !ok || !a.matches(current) || r.Context().Err() != nil {
		reject(w, 409, reportChanged)
		return
	}
	var receipt review.GitHubReport
	if a.mode == "threads" {
		stillCurrent := func() bool {
			if !a.currentRevision(r.Context()) {
				return false
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			latest, _, ok := s.savedReport(a.runID, a.mode)
			return ok && a.matches(latest)
		}
		receipt, err = review.PublishGitHubThreads(r.Context(), client, out.Repo, out.Number, outcome, stillCurrent)
	} else {
		var url string
		url, err = review.PublishGitHubReport(r.Context(), client, out.Repo, out.Number, out.Body)
		receipt = review.GitHubReport{Mode: a.mode, URL: url, Shown: out.Shown, Withheld: out.Withheld, Failed: err != nil}
	}
	s.mu.Lock()
	next := s.db.clone()
	saved := next.run(a.runID)
	if saved != nil {
		prior := saved.GitHubReport
		if a.mode == "threads" {
			reuseDiscussionSync(&receipt, prior)
		}
		saved.RecordGitHubReport(receipt)
		// A summary-only change or failed retry cannot delete real discussions.
		if prior != nil && len(prior.Threads) > 0 && receipt.SyncedAt == nil && (a.mode != "threads" || receipt.Failed || receipt.ThreadFailure) {
			retainDiscussions(saved.GitHubReport, prior)
		}
		for k, prior := range s.reportPermits {
			if prior.project.ID == a.project.ID && prior.number == a.number {
				delete(s.reportPermits, k)
			}
		}
	}
	stored := saved != nil && s.commit(next)
	s.mu.Unlock()
	if !stored {
		reject(w, 500, "Could not save delivery status. Check the PR before retrying.")
		return
	}
	if err != nil {
		reject(w, 502, "GitHub delivery could not be confirmed. Check the PR before retrying.")
		return
	}
	response(w, 200, receipt)
}

// Reconciliation only confirms links. A sync observes replies and status.
// Preserve the old timestamp only when every original finding still links
// to exactly the same discussion. Display order can change independently.
func reuseDiscussionSync(next, prior *review.GitHubReport) {
	if prior == nil || prior.SyncedAt == nil || len(next.Threads) == 0 || len(next.Threads) != len(prior.Threads) {
		return
	}
	byIndex := make(map[int]review.GitHubThread, len(prior.Threads))
	for _, thread := range prior.Threads {
		byIndex[thread.Index] = thread
	}
	matched := make([]review.GitHubThread, len(next.Threads))
	for i, thread := range next.Threads {
		old, ok := byIndex[thread.Index]
		if !ok || thread.URL == "" || old.URL != thread.URL {
			return
		}
		matched[i] = old
		delete(byIndex, thread.Index)
	}
	stamp := *prior.SyncedAt
	next.Threads, next.SyncedAt = matched, &stamp
}
