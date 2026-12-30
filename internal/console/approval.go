package console

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

const (
	permitLifetime = 5 * time.Minute
	maxPermits     = 128
	maxAstraPasses = 1000
)

// A permit is scoped to the authenticated control plane. Neither the token
// nor the project and App snapshot is persisted in review history.
type permit struct {
	app      *github.App
	project  Project
	fileOnly bool
	number   int
	expires  time.Time
	approval webhook.Approval // an empty head denotes an in-flight preview
}

type revisionPreview struct {
	Size              *revisionSize `json:"size,omitempty"`
	DiscussionContext bool          `json:"discussionContext,omitempty"`
	MergedDiscussions bool          `json:"mergedDiscussions,omitempty"`
	EarlierCode       bool          `json:"earlierCode,omitempty"`
	// The dialog can predate the preview. Return the permit's settings
	// revision so it can detect a change to the displayed provider or budget.
	PolicyRevision string   `json:"policyRevision"`
	GitHubThreads  bool     `json:"githubThreads,omitempty"`
	FixturePaths   []string `json:"fixturePaths,omitempty"`
	GitHubReports  bool     `json:"githubReports,omitempty"`
	Number         int      `json:"number"`
	Passes         int      `json:"passes,omitempty"`
	Head           string   `json:"head"`
	Base           string   `json:"base"`
	BaseRef        string   `json:"baseRef"`
	Restricted     bool     `json:"restricted"`
	Private        bool     `json:"private"`
	Draft          bool     `json:"draft"`
	Allowed        bool     `json:"allowed"`
	Permit         string   `json:"permit"`
	SupplyRun      string   `json:"supplyRun,omitempty"`
	SupplyChecks   []string `json:"supplyChecks,omitempty"`
}

// GitHub's counts are an aid for the person deciding whether to run.
// They are never evidence of coverage, a pass limit or part of the permit.
// In particular, GitHub may count a rename differently from a Git inventory.
type revisionSize struct {
	Files     int  `json:"files"`
	Additions *int `json:"additions,omitempty"`
	Deletions *int `json:"deletions,omitempty"`
	Commits   *int `json:"commits,omitempty"`
}

func previewSize(pr *github.PullRequest) *revisionSize {
	valid := func(n *int) bool { return n != nil && *n >= 0 && int64(*n) <= 1<<53-1 }
	if !valid(pr.ChangedFiles) {
		return nil
	}
	s := &revisionSize{Files: *pr.ChangedFiles}
	if valid(pr.Commits) && *pr.Commits > 0 {
		s.Commits = pr.Commits
	}
	if s.Files > 0 && valid(pr.Additions) && valid(pr.Deletions) {
		s.Additions, s.Deletions = pr.Additions, pr.Deletions
	}
	return s
}

type approvalRequest struct {
	number       int
	passes       int
	permit       string
	supplyRun    string
	supplyChecks []string
}

// Reject repeated keys, aliases, nulls and missing numbers. Zero is an
// intentional map request, so it must never be inferred from an omission.
func (v *approvalRequest) UnmarshalJSON(data []byte) error {
	invalid := errors.New("invalid review request")
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	in := approvalRequest{number: -1}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return invalid
		}
		switch key {
		case "number":
			if in.number >= 0 || d.Decode(&in.number) != nil || in.number < 0 || in.number > 2147483647 {
				return invalid
			}
		case "passes":
			if in.passes != 0 || d.Decode(&in.passes) != nil || in.passes < 1 || in.passes > maxAstraPasses {
				return invalid
			}
		case "permit":
			if in.permit != "" || d.Decode(&in.permit) != nil || in.permit == "" || len(in.permit) > 128 {
				return invalid
			}
		case "supplyRun":
			if in.supplyRun != "" || d.Decode(&in.supplyRun) != nil || in.supplyRun == "" || len(in.supplyRun) > 128 {
				return invalid
			}
		case "supplyChecks":
			if in.supplyChecks != nil || d.Decode(&in.supplyChecks) != nil || len(in.supplyChecks) < 2 || len(in.supplyChecks) > 7 {
				return invalid
			}
			for _, check := range in.supplyChecks {
				if check == "" || len(check) > 32 {
					return invalid
				}
			}
		default:
			return invalid
		}
	}
	if _, err := d.Token(); err != nil || in.number < 0 {
		return invalid
	}
	*v = in
	return nil
}

func permitKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return string(sum[:])
}

// Map refreshes do not change the settings the operator agreed to. Capture
// every other project field, including newly added policy fields.
func approvalProject(p Project) Project {
	p.Map, p.MapAt = nil, nil
	return p
}

// Checked again at worker dispatch. Expiry applies to submission only.
func approvalCurrent(p Project, a permit, app *github.App, fileOnly bool) bool {
	return app != nil && app == a.app && p.Enabled && fileOnly == a.fileOnly &&
		(!a.approval.Restricted || fileOnly) && reflect.DeepEqual(approvalProject(p), a.project)
}

// Called under s.mu at catalog commits and before reservations. Also invalidate
// in-flight previews if a project is removed and added back with the same ID.
func (s *Service) pruneApprovals(next catalog) {
	now := time.Now()
	for key, a := range s.approvals {
		p := next.project(a.project.ID)
		if !s.cfg.Live || !now.Before(a.expires) || p == nil || !approvalCurrent(*p, a, s.app, s.cfg.Review.FileOnly) {
			delete(s.approvals, key)
		}
	}
}

// Runs are newest first. Choose the current classification before deciding
// whether it supports a checklist. A completed review with no categories
// retires old warnings, even when the project has no dependency manifest.
func (a permit) supplySource(db *catalog) *Run {
	var newer *Run
	for i := range db.Runs {
		r := &db.Runs[i]
		if r.ProjectID != a.project.ID || r.Repo != a.project.Repo || r.Number != a.number ||
			r.Restricted != a.approval.Restricted || r.Head != a.approval.Head ||
			r.Base != a.approval.Base || r.BaseRef != a.approval.BaseRef ||
			r.FinishedAt == nil || (r.Status != "completed" && r.Status != "partial") {
			continue
		}
		// A partial model pass can restrict what older evidence is still
		// applicable. It can never supply a checklist without a verified
		// inventory. Ignore attempts that observed no classification.
		verified := r.Status == "completed" || r.SupplyInventory
		if !verified && len(r.SupplyChain) == 0 && r.RemovedTestCount == 0 && r.ScriptOnlyCount == 0 && r.Dependencies == nil {
			continue
		}
		if newer != nil && (newer.RemovedTestCount != r.RemovedTestCount ||
			newer.ScriptOnlyCount != r.ScriptOnlyCount || !slices.Equal(newer.SupplyChain, r.SupplyChain)) {
			return nil
		}
		if !verified {
			newer = r
			continue
		}
		if len(r.SupplyChain) == 0 || r.ID == "" || len(r.ID) > 128 || strings.TrimSpace(r.ID) != r.ID ||
			r.SupplyReviewed != "" || len(r.SupplyChecks) > 0 {
			return nil
		}
		return r
	}
	return nil
}

// A checklist is optional as a whole. Validate both the answers the operator
// was offered and the retained evidence, including at worker dispatch.
func (a permit) acceptsSupply(db *catalog, id string, answers []string) bool {
	if id == "" {
		return len(answers) == 0
	}
	if id != a.approval.SupplyRun || !slices.Equal(answers, a.approval.SupplyChecks) {
		return false
	}
	run := a.supplySource(db)
	return run != nil && run.ID == id && policy.VerifiedSupply(run.SupplyChain, answers)
}

func (a permit) matchesJob(db *catalog, job webhook.Job) bool {
	v := job.Approval
	return v != nil && a.number == job.Number && reflect.DeepEqual(a.approval, *v) &&
		a.acceptsSupply(db, v.SupplyRun, v.SupplyChecks)
}

func (s *Service) preview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req approvalRequest
	if !body(w, r, &req) {
		return
	}
	if req.number == 0 || req.permit != "" || req.supplyRun != "" || req.supplyChecks != nil {
		reject(w, 400, "Choose a positive pull request number.")
		return
	}
	s.mu.Lock()
	p := s.db.project(r.PathValue("id"))
	if p == nil {
		s.mu.Unlock()
		reject(w, 404, "Project not found.")
		return
	}
	if req.passes != 0 && len(p.Models) != 0 {
		s.mu.Unlock()
		reject(w, 400, "Only Astra accepts a manual pass limit.")
		return
	}
	if s.db.ModelPause != "" {
		s.mu.Unlock()
		reject(w, 409, "Model work is paused for all organizations.")
		return
	}
	if !s.cfg.Live || s.app == nil || !p.Enabled {
		s.mu.Unlock()
		reject(w, 409, "Enable this project on a connected deployment first.")
		return
	}
	s.pruneApprovals(s.db)
	if len(s.approvals) >= maxPermits {
		s.mu.Unlock()
		reject(w, 429, "Too many active previews. Wait a few minutes and try again.")
		return
	}
	a := permit{app: s.app, project: approvalProject(*p), fileOnly: s.cfg.Review.FileOnly,
		number: req.number, expires: time.Now().Add(permitLifetime)}
	a.project.FixturePaths = slices.Clone(p.FixturePaths)
	a.project.Models = slices.Clone(p.Models)
	a.project.Rules = slices.Clone(p.Rules)
	token := rand.Text()
	key := permitKey(token)
	if s.approvals == nil {
		s.approvals = make(map[string]permit)
	}
	s.approvals[key] = a
	s.mu.Unlock()

	// The reservation bounds simultaneous requests and records revocation
	// across remote calls. A failed or blocked preview leaves no permit.
	issued := false
	defer func() {
		if !issued {
			s.mu.Lock()
			delete(s.approvals, key)
			s.mu.Unlock()
		}
	}()
	project := a.project
	client, err := a.app.InboxClientFor(r.Context(), project.Installation, project.Repo)
	if err != nil {
		reject(w, 502, "Could not get read access for this project.")
		return
	}
	meta, err := client.Repository(r.Context(), project.Repo)
	if err != nil || meta.Installation != project.Installation || meta.ID != project.RepositoryID || meta.Disabled || meta.Archived {
		reject(w, 502, "Could not verify the GitHub repository. Refresh the project and retry.")
		return
	}
	// ReadPR checks the number, owner/name, both commit IDs and base ref.
	pr, err := client.ReadPR(r.Context(), project.Repo, req.number)
	if err != nil || pr.Base.Repo.ID != project.RepositoryID {
		reject(w, 502, "Could not verify this pull request for the selected project.")
		return
	}
	if pr.State != "open" {
		reject(w, 409, "This pull request is closed.")
		return
	}
	restricted := pr.NeedsApproval(meta)
	if project.DiscussionContext && meta.Private != project.Private {
		reject(w, 409, "Repository visibility changed. Refresh the project before sharing discussion context.")
		return
	}
	if restricted && project.GitHubReports && meta.Private != project.Private {
		reject(w, 409, "Repository visibility changed. Refresh this project before authorizing publication.")
		return
	}
	out := revisionPreview{Size: previewSize(pr), PolicyRevision: project.PolicyRevision, EarlierCode: project.EarlierCode,
		DiscussionContext: project.DiscussionContext, MergedDiscussions: project.MergedDiscussions,
		Number: req.number, Passes: req.passes,
		Head: pr.Head.SHA, Base: pr.Base.SHA, BaseRef: pr.Base.Ref,
		Restricted: restricted, GitHubReports: restricted && project.GitHubReports, GitHubThreads: restricted && project.GitHubReports, Private: meta.Private, Draft: pr.Draft, Allowed: !restricted || a.fileOnly}
	if restricted && a.fileOnly {
		out.FixturePaths = slices.Clone(project.FixturePaths)
	}
	s.mu.Lock()
	s.pruneApprovals(s.db)
	_, current := s.approvals[key]
	if !current || r.Context().Err() != nil {
		s.mu.Unlock()
		reject(w, 409, "Project access changed. Preview this pull request again.")
		return
	}
	out.Allowed = out.Allowed && s.canStart(project, req.number)
	if out.Allowed {
		a.approval = webhook.Approval{Head: out.Head, Base: out.Base, BaseRef: out.BaseRef, Restricted: restricted, Passes: out.Passes}
		if run := a.supplySource(&s.db); run != nil {
			if checks := policy.SupplyChecklist(run.SupplyChain); len(checks) != 0 {
				out.SupplyRun, out.SupplyChecks = run.ID, checks
				a.approval.SupplyRun, a.approval.SupplyChecks = run.ID, slices.Clone(checks)
			}
		}
		a.expires = time.Now().Add(permitLifetime)
		s.approvals[key] = a
		out.Permit, issued = token, true
	}
	s.mu.Unlock()
	response(w, 200, out)
}

func (s *Service) start(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req approvalRequest
	if !body(w, r, &req) {
		return
	}
	if req.passes != 0 {
		reject(w, 400, "Choose the Astra pass limit when previewing the pull request.")
		return
	}
	if req.number == 0 && (req.permit != "" || req.supplyRun != "" || req.supplyChecks != nil) || req.number > 0 && req.permit == "" {
		reject(w, 400, "Preview a pull request before review, or send only zero for a map.")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var a permit
	if req.number > 0 {
		// Consume before validating or queuing. Concurrent retries and failed
		// admissions always require fresh operator confirmation.
		key := permitKey(req.permit)
		a = s.approvals[key]
		delete(s.approvals, key)
	}
	p := s.db.project(r.PathValue("id"))
	if p == nil {
		reject(w, 404, "Project not found.")
		return
	}
	job := webhook.Job{Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Number: req.number, Reason: "manual"}
	if req.number > 0 {
		if a.number != req.number || a.approval.Head == "" || !time.Now().Before(a.expires) ||
			!approvalCurrent(*p, a, s.app, s.cfg.Review.FileOnly) || r.Context().Err() != nil ||
			!a.acceptsSupply(&s.db, req.supplyRun, req.supplyChecks) {
			reject(w, 409, "This approval is no longer valid. Preview the pull request again.")
			return
		}
		if req.supplyRun == "" {
			a.approval.SupplyRun, a.approval.SupplyChecks = "", nil
		}
		approval := a.approval
		approval.SupplyChecks = slices.Clone(a.approval.SupplyChecks)
		job.Approval, job.Head = &approval, approval.Head
	}
	if !s.enqueue(*p, job) {
		reject(w, 409, "Check project status, worker availability and queue capacity.")
		return
	}
	if job.Approval != nil {
		s.approvedJobs[job.Approval] = a
	}
	ok(w)
}
