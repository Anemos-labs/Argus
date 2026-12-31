package console

import (
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/adminauth"
	"github.com/anemos-labs/argus/internal/appconfig"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/mapcheck"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/review"
)

// Admin is never served on the webhook listener.
func (s *Service) Admin(token string) (http.Handler, error) {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", s.state)
	api.HandleFunc("GET /api/activity", s.activityFeed)
	api.HandleFunc("GET /api/operations", s.operations)
	api.HandleFunc("POST /api/rules/preview", previewRules)
	api.HandleFunc("POST /api/model/pause", s.pauseModel)
	api.HandleFunc("POST /api/model/resume", s.resumeModel)
	api.HandleFunc("POST /api/engine/refresh", s.refreshEngine)
	api.HandleFunc("POST /api/providers/chatgpt/start", s.startChatGPT)
	api.HandleFunc("GET /api/providers/chatgpt/open", s.openChatGPT)
	api.HandleFunc("POST /api/providers/chatgpt/confirm", s.confirmChatGPT)
	api.HandleFunc("POST /api/providers/chatgpt/cancel", s.cancelChatGPT)
	api.HandleFunc("POST /api/providers/heimdallm/save", s.saveHeimdallm)
	api.HandleFunc("POST /api/providers/{provider}/disconnect", s.disconnectProvider)
	api.HandleFunc("GET /api/licenses/sleipnir", s.sleipnirLicense)
	api.HandleFunc("GET /api/models/heimdallm", s.heimdallmModels)
	api.HandleFunc("POST /api/setup", s.setup)
	api.HandleFunc("POST /api/github/install", s.installGuide)
	api.HandleFunc("POST /api/discover", s.discover)
	api.HandleFunc("POST /api/projects", s.register)
	api.HandleFunc("POST /api/projects/{id}/settings", s.settings)
	api.HandleFunc("POST /api/projects/{id}/refresh", s.refreshProject)
	api.HandleFunc("POST /api/projects/{id}/remove", s.removeProject)
	api.HandleFunc("POST /api/projects/{id}/preview", s.preview)
	api.HandleFunc("POST /api/projects/{id}/run", s.start)
	api.HandleFunc("POST /api/runs/{id}/cancel", s.cancel)
	api.HandleFunc("POST /api/projects/{id}/runs/{run}/delete", s.deleteRun)
	api.HandleFunc("GET /api/projects/{id}/pull-status", s.pullStatus)
	api.HandleFunc("POST /api/runs/{id}/report/preview", s.previewReport)
	api.HandleFunc("POST /api/runs/{id}/report", s.postReport)
	api.HandleFunc("POST /api/runs/{id}/report/sync", s.syncDiscussions)
	api.HandleFunc("POST /api/runs/{id}/discussions/check", s.checkDiscussions)
	api.HandleFunc("GET /api/runs/{id}/comparison", s.compareRuns)
	api.HandleFunc("POST /api/projects/{id}/runs/{run}/feedback", s.findingFeedback)
	api.HandleFunc("GET /api/projects/{id}/map", s.neighborhood)
	api.HandleFunc("POST /api/projects/{id}/map/trace", s.traceMap)
	api.HandleFunc("POST /api/projects/{id}/map/scan", s.scanMap)
	api.HandleFunc("GET /api/projects/{id}/pulls", s.pullRequests)
	api.HandleFunc("POST /api/projects/{id}/memory", s.notes)
	api.HandleFunc("POST /api/projects/{id}/memory/{note}/{action}", s.notes)
	api.HandleFunc("POST /api/evaluations/{action}", s.evaluate)
	api.HandleFunc("GET /api/evaluations/history", s.evaluationHistory)
	api.HandleFunc("GET /api/evaluations/history/{id}", s.evaluationReport)
	api.HandleFunc("POST /api/evaluations/history", s.importEvaluation)
	static := http.NewServeMux()
	static.HandleFunc("GET /healthz", s.health)
	static.HandleFunc("GET /auth/callback", s.loginCallback)
	static.HandleFunc("GET /auth/received", s.loginReceipt)
	static.HandleFunc("GET /auth/chatgpt", loginHandoff)
	static.Handle("GET /", consoleFiles())
	return adminauth.New(token, api, static)
}

func response(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func reject(w http.ResponseWriter, code int, msg string) {
	response(w, code, map[string]string{"error": msg})
}
func ok(w http.ResponseWriter) { response(w, 200, map[string]bool{"ok": true}) }
func body[T any](w http.ResponseWriter, r *http.Request, value *T) bool {
	typ, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		reject(w, 415, "Send application/json.")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 96<<10))
	d.DisallowUnknownFields()
	var in *T
	if d.Decode(&in) != nil || in == nil || d.Decode(new(any)) != io.EOF {
		reject(w, 400, "Invalid request. Check the fields and try again.")
		return false
	}
	*value = *in
	return true
}

func (s *Service) sleipnirLicense(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Live {
		http.NotFound(w, r)
		return
	}
	const file = "/usr/local/share/licenses/sleipnir/LICENSE"
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 128<<10 {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(file)
	if err != nil || int64(len(data)) != st.Size() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Service) runtime() string {
	if !s.cfg.Live {
		return "offline"
	}
	if s.cfg.Review.FileOnly {
		return "file-only"
	}
	return "docker"
}

func (s *Service) state(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	db := s.db.clone()
	runs := s.runViews(db.Runs)
	waiting, active := s.q.Snapshot()
	system := map[string]any{"runtime": s.runtime(), "version": s.cfg.Version, "model": harness.Model, "effort": harness.Effort, "workers": s.cfg.Workers,
		"active": len(active), "waiting": len(waiting), "github": s.app != nil, "engine": s.engine, "engineStatus": s.engineStatus,
		"appName": s.appName, "bot": s.cfg.Review.Bot, "webhook": s.cfg.Live && s.hook != nil, "offline": !s.cfg.Live, "setupLocked": s.cfg.Credentials != nil, "heimdallm": s.heimdallm}
	evaluation := s.eval.snapshot()
	system["activityFeed"] = true
	system["repositoryScan"] = true
	system["discussionContext"] = true
	system["mergedDiscussions"] = true
	system["rulePreview"] = true
	system["runDeletion"] = true
	system["pullStatus"] = s.cfg.Live && s.app != nil && !s.closing
	system["discussionChecks"] = s.cfg.Live && s.app != nil && !s.closing
	system["fixturePaths"] = s.reportsAvailable()
	system["githubReports"] = s.reportsAvailable()
	system["githubThreads"] = s.reportsAvailable()
	system["modelPause"] = s.pauseStatus()
	system["webhookConfigured"] = s.hook != nil
	system["providerSetup"] = s.providerView(adminauth.Current(r), evaluation.running)
	watches := s.watchViews()
	s.mu.Unlock()
	available, running, status, summary := s.eval.status(evaluation)
	if db.ModelPause != "" && !running {
		status = "Live evaluations are paused across all organizations."
	}
	system["corpora"] = evaluation.corpora()
	system["planCorpora"] = evaluation.planCorpora()
	system["benchmark"], system["benchmarkRunning"], system["benchmarkStatus"] = available, running, status
	type view struct {
		AutomaticUsage *usageView      `json:"automaticUsage,omitempty"`
		MapCheck       *mapcheck.State `json:"mapCheck,omitempty"`
		Watch          *watchView      `json:"watchStatus,omitempty"`
		Project
		FeedbackSummary FeedbackSummary        `json:"feedbackSummary"`
		Memories        []memory.Entry         `json:"memories"`
		Health          memory.HealthSummary   `json:"memoryHealth"`
		Breakdown       memory.HealthBreakdown `json:"memoryBreakdown"`
	}
	ratings := feedbackTotals(db.Runs)
	linkEarlierFindings(runs)
	// clone deliberately shares the immutable finding slices. Make private
	// copies before removing the local comparison keys from the wire view.
	for i := range db.Runs {
		run := &db.Runs[i]
		if run.Number > 0 {
			runs[i].CheckComparison = run.CompareChecks()
		}
		run.Findings = slices.Clone(run.Findings)
		for j := range run.Findings {
			run.Findings[j].AnchorKey = ""
		}
	}
	projects := make([]view, 0, len(db.Projects))
	now := time.Now().UTC()
	for _, p := range db.Projects {
		entries, err := s.mem.List(p.scope())
		if err != nil {
			reject(w, 500, "Could not read stored memory.")
			return
		}
		if entries == nil {
			entries = []memory.Entry{}
		}
		var check *mapcheck.State
		if p.MapRefresh {
			value := db.MapChecks[p.ID]
			check = &value
		}
		projects = append(projects, view{Project: p, Watch: watches[p.ID], MapCheck: check, AutomaticUsage: db.usageView(p, now), FeedbackSummary: ratings[p.ID], Memories: entries,
			Health: memory.Health(entries, now), Breakdown: memory.ExplainHealth(entries, now)})
	}
	// Keep the observation time out of the body so unchanged state can
	// still revalidate using the same entity tag.
	w.Header().Set("X-Argus-Observed-At", now.Format(time.RFC3339Nano))
	snapshot(w, r, map[string]any{"system": system, "projects": projects, "runs": runs, "evaluations": summary})
}

// Live polling reads only the running jobs. Never clone history or visit
// the queue, project catalog, memory store or evaluation service here.
func (s *Service) activityFeed(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	runs := make(map[string]*liveActivity, len(s.activity))
	for i := range s.db.Runs {
		if len(runs) == len(s.activity) {
			break
		}
		run := &s.db.Runs[i]
		if live := s.liveForRun(run); live != nil {
			// The completed graph is immutable outside the map stage.
			// Clients already have it from the state snapshot for this stage.
			if live.Stage != "map" && live.Graph != nil && live.Graph.Phase == "complete" {
				live.Graph = nil
				live.ReuseGraph = true
			}
			runs[run.ID] = live
		}
	}
	s.mu.Unlock()
	snapshot(w, r, struct {
		Runs map[string]*liveActivity `json:"runs"`
	}{runs})
}

func (s *Service) operations(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	db := s.db.clone()
	s.mu.Unlock()
	cards, last := operationScorecards(db.Projects, db.Runs)
	snapshot(w, r, struct {
		Operations
		SampleAt *time.Time `json:"sampleAt"`
	}{cards, last})
}

func (s *Service) compareRuns(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	run := s.db.run(id)
	if run == nil || run.Number < 1 || s.db.project(run.ProjectID) == nil {
		s.mu.Unlock()
		reject(w, 404, "Pull request review not found.")
		return
	}
	// No I/O. Keep the bounded comparison and current scope consistent.
	result := CompareFindings(s.db.Runs, id)
	s.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	response(w, 200, result)
}

// The public list is never fetched when rendering status, switching
// projects or opening the model settings. Manual entry remains available.
func (s *Service) heimdallmModels(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	list, available := s.models, s.cfg.Live && s.heimdallm
	s.mu.Unlock()
	if !available || list == nil {
		reject(w, 409, "Configure Heimdallm on a live deployment first.")
		return
	}
	if r.URL.RawQuery != "" {
		reject(w, 400, "Filter the model catalogue locally.")
		return
	}
	catalog, err := list(r.Context())
	if err != nil {
		reject(w, 503, "The model catalogue is unavailable. Enter model IDs manually or try again later.")
		return
	}
	snapshot(w, r, catalog)
}

func (s *Service) setup(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Credentials != nil {
		reject(w, 409, "This deployment supplies GitHub credentials.")
		return
	}
	var request struct {
		AppID                 int64  `json:"appId"`
		PrivateKey            string `json:"privateKey"`
		WebhookSecret         string `json:"webhookSecret"`
		GenerateWebhookSecret bool   `json:"generateWebhookSecret"`
	}
	if !body(w, r, &request) {
		return
	}
	values := appconfig.Input{AppID: request.AppID, PrivateKey: request.PrivateKey, WebhookSecret: request.WebhookSecret, WebhookDisabled: request.GenerateWebhookSecret}
	if request.GenerateWebhookSecret {
		if values.WebhookSecret != "" {
			reject(w, 400, "Choose one webhook secret option.")
			return
		}
		// Outbound-only installations have no delivery endpoint. Keep a
		// unique unknown signing key until the operator enables deliveries.
		values.WebhookSecret = rand.Text() + rand.Text()
	}
	app, err := values.Validate(s.cfg.API)
	if err != nil {
		reject(w, 400, "Check the numeric app ID, RSA private key and webhook secret.")
		return
	}
	name := ""
	if s.cfg.Live {
		info, err := app.Info(r.Context())
		if err != nil {
			reject(w, 422, "GitHub could not verify this App. Check the key, ID and server connectivity.")
			return
		}
		name = info.Name
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app != nil && s.app.ID != app.ID && len(s.db.Projects) > 0 {
		reject(w, 409, "Use the existing App ID to rotate credentials for registered projects.")
		return
	}
	if waiting, running := s.q.Snapshot(); len(waiting)+len(running) > 0 {
		reject(w, 409, "Wait for work to finish before changing credentials.")
		return
	}
	if err := appconfig.Save(s.credentialsDir(), values); err != nil {
		reject(w, 500, "Could not save the GitHub App configuration.")
		return
	}
	s.configure(app, values, name)
	if len(s.db.Watches) > 0 {
		s.pauseWatches()
		s.persist()
	}
	s.wakeWatch()
	s.wakeMaintenance()
	ok(w)
}

func (s *Service) liveApp(w http.ResponseWriter) *github.App {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfg.Live || s.app == nil {
		reject(w, 409, "Connect a GitHub App on a live deployment first.")
		return nil
	}
	return s.app
}

func (s *Service) candidate(repo github.Repository) Project {
	c := s.cfg.Review
	return Project{ID: projectID(repo.Installation, repo.ID), PolicyRevision: rand.Text(), Installation: repo.Installation, RepositoryID: repo.ID, Repo: repo.FullName, Private: repo.Private, Branch: repo.DefaultBranch, Policy: Policy{Enabled: true, DiscussionContext: true, MergedDiscussions: true, Automatic: false, Depth: c.Depth, Team: c.Team, Budget: c.Budget, TimeoutMinutes: max(1, int(c.Timeout/time.Minute)), MemoryDays: 30, Gate: "off", Models: []string{}}}
}

// installGuide looks up the connected App on demand. Only the GitHub
// account owner can grant access. A lookup never enrolls a project.
func (s *Service) installGuide(w http.ResponseWriter, r *http.Request) {
	if !body(w, r, &struct{}{}) {
		return
	}
	app := s.liveApp(w)
	if app == nil {
		return
	}
	if app.API != "https://api.github.com" {
		reject(w, 409, "Use your GitHub server to install this App, then refresh repositories in Argus.")
		return
	}
	guide, err := app.InstallationGuide(r.Context())
	if err != nil {
		reject(w, 502, "GitHub could not verify the connected App. Check the connection and try again.")
		return
	}
	s.mu.Lock()
	changed := s.app != app || s.closing
	s.mu.Unlock()
	if changed {
		reject(w, 409, "The GitHub connection changed. Reopen Add organization.")
		return
	}
	response(w, 200, guide)
}

func (s *Service) discover(w http.ResponseWriter, r *http.Request) {
	if !body(w, r, &struct{}{}) {
		return
	}
	app := s.liveApp(w)
	if app == nil {
		return
	}
	repos, err := app.Discover(r.Context())
	if err != nil {
		reject(w, 502, "Could not load a complete installation inventory. Check App access and retry.")
		return
	}
	projects := make([]Project, 0, len(repos))
	for _, repo := range repos {
		if !repo.Disabled && !repo.Archived {
			projects = append(projects, s.candidate(repo))
		}
	}
	response(w, 200, map[string]any{"projects": projects})
}

func (s *Service) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Installation int64  `json:"installation"`
		Repo         string `json:"repo"`
	}
	if !body(w, r, &req) {
		return
	}
	owner, _, _ := strings.Cut(req.Repo, "/")
	if req.Installation < 1 || !github.ValidRepo(req.Repo) || strings.Contains(owner, ".") {
		reject(w, 400, "Invalid repository or installation.")
		return
	}
	s.saveRegistration(w, r, req.Installation, req.Repo, nil)
}

type metadataRefresh struct {
	PolicyRevision string `json:"policyRevision"`
	Branch         string `json:"branch"`
	Private        *bool  `json:"private"`
}

func (s *Service) refreshProject(w http.ResponseWriter, r *http.Request) {
	var req metadataRefresh
	if !body(w, r, &req) {
		return
	}
	if req.PolicyRevision == "" || req.Branch == "" || req.Private == nil {
		reject(w, 400, "Confirm the branch and visibility before refreshing.")
		return
	}
	s.mu.Lock()
	p := s.db.project(r.PathValue("id"))
	if p == nil || p.PolicyRevision != req.PolicyRevision {
		s.mu.Unlock()
		reject(w, 409, "The project changed. Refresh the dashboard and try again.")
		return
	}
	installation, repo := p.Installation, p.Repo
	s.mu.Unlock()
	s.saveRegistration(w, r, installation, repo, &req)
}

func (s *Service) saveRegistration(w http.ResponseWriter, r *http.Request, installation int64, name string, confirmed *metadataRefresh) {
	app := s.liveApp(w)
	if app == nil {
		return
	}
	s.mu.Lock()
	var priorID string
	for _, p := range s.db.Projects {
		if p.Installation == installation && strings.EqualFold(p.Repo, name) {
			priorID = p.ID
			break
		}
	}
	s.mu.Unlock()
	// Resolve the identity again from GitHub instead of trusting the browser's
	// inventory, which might be stale, forged or from a different installation.
	gh, err := app.ReadOnlyClientFor(r.Context(), installation, name)
	if err != nil {
		reject(w, 403, "The installation cannot read this project.")
		return
	}
	repo, err := gh.Repository(r.Context(), name)
	if err != nil || repo.Archived || repo.Disabled {
		reject(w, 422, "This repository is unavailable or archived.")
		return
	}
	p := s.candidate(*repo)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app != app {
		reject(w, 409, "The App changed. Refresh the project list.")
		return
	}
	next := s.db.clone()
	if priorID != "" && (priorID != p.ID || next.project(priorID) == nil) {
		reject(w, 409, "This project was removed or replaced. Refresh the inventory.")
		return
	}
	if confirmed != nil {
		project := next.project(r.PathValue("id"))
		if project == nil || project.ID != p.ID || project.PolicyRevision != confirmed.PolicyRevision || *confirmed.Private != p.Private || confirmed.Branch != p.Branch {
			reject(w, 409, "Project settings or GitHub metadata changed. Check the latest values and confirm again.")
			return
		}
		for _, run := range next.Runs {
			if run.ProjectID == p.ID && run.FinishedAt == nil {
				reject(w, 409, "Wait for current project work to finish before refreshing.")
				return
			}
		}
	}
	if existing := next.project(p.ID); existing != nil {
		if !strings.EqualFold(existing.Repo, p.Repo) {
			reject(w, 409, "The repository has been renamed. Verify its identity before re-registering.")
			return
		}
		if existing.Branch != p.Branch {
			existing.Map, existing.MapAt = nil, nil
		}
		if existing.Private != p.Private {
			existing.GitHubReports = false
			existing.EarlierCode = false
			existing.DiscussionContext = false
			existing.MergedDiscussions = false
		}
		existing.Branch, existing.Private = p.Branch, p.Private
		if !p.Private {
			// Returning to private visibility must never revive an earlier
			// opt-in, including signed automatic reviews without polling.
			existing.Polling, existing.Automatic = false, false
			existing.AllowCommands, existing.MapRefresh = false, false
			delete(next.MapChecks, existing.ID)
		}
	} else {
		if len(next.Projects) >= maxProjects {
			reject(w, 409, "The project limit has been reached.")
			return
		}
		next.Projects = append(next.Projects, p)
	}
	if !s.commit(next) {
		reject(w, 500, "Could not save the project.")
		return
	}
	ok(w)
}

type settingsRequest struct {
	Policy
	PolicyRevision string `json:"policyRevision"`
}

func (s *Service) settings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if !body(w, r, &req) {
		return
	}
	cfg := req.Policy
	if cfg.Gate == "" {
		cfg.Gate = "off"
	}
	if !review.ValidFixturePaths(cfg.FixturePaths) {
		reject(w, 400, "Use up to 16 synthetic fixture directories ending in /** with a literal first directory.")
		return
	}
	if !cfg.valid() {
		reject(w, 400, "Check review limits, model IDs, path rules and the gate. Independent panels require Astra at standard depth.")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.db.clone()
	p := next.project(r.PathValue("id"))
	if p == nil {
		reject(w, 404, "Project not found.")
		return
	}
	if req.PolicyRevision == "" || req.PolicyRevision != p.PolicyRevision {
		reject(w, 409, "Project settings changed. Refresh and check the latest settings before saving.")
		return
	}
	if !p.Private && (cfg.Automatic || cfg.AllowCommands || cfg.MapRefresh) {
		reject(w, 409, "Automatic reviews, commands and daily map checks require a private project.")
		return
	}
	if cfg.FixturePaths == nil {
		cfg.FixturePaths = p.FixturePaths
	} else if len(cfg.FixturePaths) > 0 && !s.reportsAvailable() && !slices.Equal(cfg.FixturePaths, p.FixturePaths) {
		reject(w, 409, "Fixture exclusions require a connected project with file-only workers.")
		return
	}
	if len(cfg.FixturePaths) == 0 {
		cfg.FixturePaths = nil
	}
	if cfg.GitHubReports && !s.reportsAvailable() {
		reject(w, 409, "GitHub reports require a connected project with file-only workers.")
		return
	}
	if cfg.Polling && (!s.cfg.Live || !s.cfg.Review.FileOnly || s.watcher == nil || s.app == nil) {
		reject(w, 409, "Outbound review checks require a connected private project with file-only workers.")
		return
	}
	if cfg.MapRefresh && (!s.cfg.Live || s.app == nil) {
		reject(w, 409, "Daily map checks require a live GitHub connection.")
		return
	}
	if cfg.Enabled && len(cfg.Models) > 0 && !s.heimdallm {
		reject(w, 409, "Connect Heimdallm in Settings first.")
		return
	}
	if !cfg.MapRefresh {
		delete(next.MapChecks, p.ID)
	}
	p.Policy = cfg
	if !s.commit(next) {
		reject(w, 500, "Could not save settings.")
		return
	}
	stopped := false
	for _, run := range s.db.Runs {
		if run.ProjectID == p.ID && run.FinishedAt == nil && (!p.Enabled || remotePR(run.Number, run.Reason) && !p.allowsRemote(run.Reason)) {
			stopped = s.stop(run.ID) || stopped
		}
	}
	if stopped {
		s.persist()
	}
	ok(w)
}

func (s *Service) cancel(w http.ResponseWriter, r *http.Request) {
	if !body(w, r, &struct{}{}) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stop(r.PathValue("id")) {
		reject(w, 409, "This job is no longer active.")
		return
	}
	s.persist()
	ok(w)
}
func (s *Service) getProject(w http.ResponseWriter, r *http.Request) (Project, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.db.project(r.PathValue("id")); p != nil {
		return *p, true
	}
	reject(w, 404, "Project not found.")
	return Project{}, false
}

// The GitHub client already enforces shared cooldowns. Pass only the delay
// through to the console so it can stop a batch before requesting more grants.
func inboxUnavailable(w http.ResponseWriter, err error, fallback string) {
	var api *github.Error
	if errors.As(err, &api) && api.RetryAfter > 0 {
		seconds := 1 + (api.RetryAfter-1)/time.Second
		w.Header().Set("Retry-After", fmt.Sprintf("%d", seconds))
		reject(w, http.StatusTooManyRequests, "GitHub requested a pause. Try again later.")
		return
	}
	reject(w, http.StatusBadGateway, fallback)
}

// pullRequests runs on explicit demand only. The response is a transient
// picker. Never use an inbox row as evidence about the revision to review.
func (s *Service) pullRequests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.mu.Lock()
	p := s.db.project(r.PathValue("id"))
	if p == nil {
		s.mu.Unlock()
		reject(w, 404, "Project not found.")
		return
	}
	project, app := *p, s.app
	s.mu.Unlock()
	if !s.cfg.Live || app == nil || !project.Enabled {
		reject(w, 409, "Enable this project on a connected deployment first.")
		return
	}
	client, err := app.InboxClientFor(r.Context(), project.Installation, project.Repo)
	if err != nil {
		inboxUnavailable(w, err, "Could not get read access to pull requests for this project.")
		return
	}
	list, err := client.OpenPullRequests(r.Context(), project.Repo, project.RepositoryID)
	if err != nil {
		inboxUnavailable(w, err, "GitHub could not verify this pull request list. Refresh the project and retry.")
		return
	}
	s.mu.Lock()
	p = s.db.project(project.ID)
	current := app == s.app && p != nil && p.Enabled && p.scope() == project.scope() &&
		p.PolicyRevision == project.PolicyRevision && p.Private == project.Private
	var view pullList
	if current {
		view = s.db.listedPulls(*p, list, time.Now())
	}
	s.mu.Unlock()
	if !current {
		reject(w, 409, "Project access changed. Refresh the project list.")
		return
	}
	response(w, 200, view)
}

func (s *Service) neighborhood(w http.ResponseWriter, r *http.Request) {
	p, exists := s.getProject(w, r)
	if !exists {
		return
	}
	if p.Map == nil {
		reject(w, 409, "Build a default branch map first.")
		return
	}
	result, err := codemap.Lookup(r.Context(), codemap.Request{CacheDir: s.cfg.Review.CacheDir, Installation: p.Installation, Repo: p.Repo, RepositoryID: p.RepositoryID, Base: p.Map.Base}, r.URL.Query().Get("q"))
	if errors.Is(err, codemap.ErrInvalidQuery) {
		reject(w, 400, "Enter a path or a search term.")
		return
	}
	if err != nil {
		reject(w, 409, "The index has changed. Refresh the map.")
		return
	}
	response(w, 200, result)
}

func (s *Service) notes(w http.ResponseWriter, r *http.Request) {
	var err error
	action := r.PathValue("action")
	var value memory.Input
	if action == "" {
		if !body(w, r, &value) {
			return
		}
	} else if !body(w, r, &struct{}{}) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.db.project(r.PathValue("id"))
	if p == nil {
		reject(w, 404, "Project not found.")
		return
	}
	var changed memory.Entry
	if action == "" {
		if value.TTLDays == 0 {
			value.TTLDays = p.MemoryDays
		}
		changed, err = s.mem.Add(p.scope(), value)
	} else {
		switch action {
		case "revoke":
			err = s.mem.Revoke(p.scope(), r.PathValue("note"))
		case "reconfirm":
			changed, err = s.mem.Reconfirm(p.scope(), r.PathValue("note"))
		default:
			reject(w, 404, "Unknown action.")
			return
		}
	}
	switch {
	case err == nil:
		if changed.ID != "" && !changed.Org {
			s.noteChanged(*p)
		}
		ok(w)
	case errors.Is(err, memory.ErrInvalid):
		reject(w, 400, err.Error())
	case errors.Is(err, memory.ErrNotFound):
		reject(w, 404, "Memory not found in this project.")
	case errors.Is(err, memory.ErrLimit):
		reject(w, 409, "The memory limit has been reached.")
	default:
		reject(w, 500, "Could not save memory.")
	}
}

func (s *Service) evaluate(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("action") {
	case "preview", "run":
		s.eval.batchRequest(w, r)
		return
	case "cancel":
		if !body(w, r, &struct{}{}) {
			return
		}
		if !s.eval.Cancel() {
			reject(w, 409, "No active evaluation.")
			return
		}
	default:
		reject(w, 404, "Unknown action.")
		return
	}
	ok(w)
}

// snapshot supports conditional polling without placing sensitive state in the
// browser HTTP cache. Recompute on every request so expiration and external
// benchmark progress are reflected even when no review ran.
func snapshot(w http.ResponseWriter, r *http.Request, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		reject(w, 500, "Could not prepare a dashboard snapshot.")
		return
	}
	tag := fmt.Sprintf("W/\"%x\"", sha256.Sum256(data))
	w.Header().Set("ETag", tag)
	w.Header().Set("Vary", "Accept-Encoding")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if len(data) >= 4096 {
		for _, enc := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
			if strings.TrimSpace(enc) == "gzip" {
				w.Header().Set("Content-Encoding", "gzip")
				g, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
				_, _ = g.Write(data)
				_ = g.Close()
				return
			}
		}
	}
	_, _ = w.Write(data)
}
