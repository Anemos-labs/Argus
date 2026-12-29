package console

import (
	"context"
	"crypto/rand"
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
	Head     string `json:"head"`
	Base     string `json:"base"`
	Repo     string `json:"repo"`
	Number   int    `json:"number"`
	Mode     string `json:"mode"`
	Body     string `json:"body"`
	Shown    int    `json:"shown"`
	Withheld int    `json:"withheld"`
	Permit   string `json:"permit"`
}

// All service state checks are made under s.mu. Network calls use a snapshot.
func (s *Service) reportsAvailable() bool {
	return s.cfg.Live && s.cfg.Review.FileOnly && s.app != nil && !s.closing
}

func (s *Service) savedReport(id, mode string) (reportPermit, reportPreview, bool) {
	r := s.db.run(id)
	if !s.reportsAvailable() || r == nil || r.Reason != "manual" || !r.Restricted || r.FinishedAt == nil ||
		r.BaseRef == "" || r.Coverage == nil || r.Coverage.Verified < 1 {
		return reportPermit{}, reportPreview{}, false
	}
	p := s.db.project(r.ProjectID)
	if p == nil || !p.Enabled || p.Repo != r.Repo {
		return reportPermit{}, reportPreview{}, false
	}
	body, shown, withheld, err := review.GitHubReportBody(r.Repo, r.Number, r.Outcome, mode)
	if err != nil {
		return reportPermit{}, reportPreview{}, false
	}
	a := reportPermit{permit: permit{app: s.app, project: approvalProject(*p), number: r.Number, fileOnly: true,
		expires: time.Now().Add(permitLifetime), approval: webhook.Approval{Head: r.Head, Base: r.Base, BaseRef: r.BaseRef, Restricted: true}},
		runID: id, mode: mode, digest: permitKey(body)}
	out := reportPreview{Head: r.Head, Base: r.Base, Repo: r.Repo, Number: r.Number, Mode: mode, Body: body, Shown: shown, Withheld: withheld}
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
	if req.Mode != "findings" && req.Mode != "summary" {
		reject(w, 400, "Select findings or summary.")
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
	if req.Permit == "" || len(req.Permit) > 128 || (req.Mode != "findings" && req.Mode != "summary") {
		reject(w, 400, "Confirm a preview before publishing.")
		return
	}
	key := permitKey(req.Permit)
	s.mu.Lock()
	a, found := s.reportPermits[key]
	delete(s.reportPermits, key)
	b, out, ok := s.savedReport(r.PathValue("id"), req.Mode)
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
	s.mu.Unlock()
	if !ok || !a.matches(current) || r.Context().Err() != nil {
		reject(w, 409, reportChanged)
		return
	}
	url, err := review.PublishGitHubReport(r.Context(), client, out.Repo, out.Number, out.Body)
	receipt := review.GitHubReport{Mode: a.mode, URL: url, Shown: out.Shown, Withheld: out.Withheld}
	if err != nil {
		receipt = review.GitHubReport{Mode: a.mode, Failed: true}
	}
	s.mu.Lock()
	next := s.db.clone()
	saved := next.run(a.runID)
	if saved != nil {
		saved.RecordGitHubReport(receipt)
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
