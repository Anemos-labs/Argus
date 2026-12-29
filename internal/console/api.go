package console

import (
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/adminauth"
	"github.com/anemos-labs/argus/internal/appconfig"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/webhook"
)

//go:embed web
var assets embed.FS

// Admin is never served on the webhook listener.
func (s *Service) Admin(token string) (http.Handler, error) {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", s.state)
	api.HandleFunc("GET /api/licenses/sleipnir", s.sleipnirLicense)
	api.HandleFunc("GET /api/models/heimdallm", s.heimdallmModels)
	api.HandleFunc("POST /api/setup", s.setup)
	api.HandleFunc("POST /api/discover", s.discover)
	api.HandleFunc("POST /api/projects", s.register)
	api.HandleFunc("POST /api/projects/{id}/settings", s.settings)
	api.HandleFunc("POST /api/projects/{id}/remove", s.removeProject)
	api.HandleFunc("POST /api/projects/{id}/run", s.start)
	api.HandleFunc("POST /api/runs/{id}/cancel", s.cancel)
	api.HandleFunc("POST /api/projects/{id}/runs/{run}/feedback", s.findingFeedback)
	api.HandleFunc("GET /api/projects/{id}/map", s.neighborhood)
	api.HandleFunc("GET /api/projects/{id}/pulls", s.pullRequests)
	api.HandleFunc("POST /api/projects/{id}/memory", s.notes)
	api.HandleFunc("POST /api/projects/{id}/memory/{note}/{action}", s.notes)
	api.HandleFunc("POST /api/evaluations/{action}", s.evaluate)
	api.HandleFunc("GET /api/evaluations/history", s.evaluationHistory)
	api.HandleFunc("GET /api/evaluations/history/{id}", s.evaluationReport)
	api.HandleFunc("POST /api/evaluations/history", s.importEvaluation)
	root, _ := fs.Sub(assets, "web")
	static := http.NewServeMux()
	static.HandleFunc("GET /healthz", s.health)
	files := http.FileServerFS(root)
	static.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		// A stale JS module must revalidate on deployment. All UI routes use a
		// hash fragment, so the server only has to expose explicit static files.
		if r.URL.Path != "/" && strings.Contains(strings.TrimPrefix(r.URL.Path, "/"), "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		files.ServeHTTP(w, r)
	})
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
	waiting, active := s.q.Snapshot()
	system := map[string]any{"runtime": s.runtime(), "version": s.cfg.Version, "model": harness.Model, "effort": harness.Effort, "workers": s.cfg.Workers,
		"active": len(active), "waiting": len(waiting), "github": s.app != nil, "engine": s.engine, "engineStatus": s.engineStatus,
		"appName": s.appName, "bot": s.cfg.Review.Bot, "webhook": s.cfg.Live && s.hook != nil, "offline": !s.cfg.Live, "setupLocked": s.cfg.Credentials != nil, "heimdallm": s.heimdallm}
	s.mu.Unlock()
	available, running, status, summary := s.eval.Status()
	system["benchmark"], system["benchmarkRunning"], system["benchmarkStatus"] = available, running, status
	type view struct {
		Project
		FeedbackSummary FeedbackSummary      `json:"feedbackSummary"`
		Memories        []memory.Entry       `json:"memories"`
		Health          memory.HealthSummary `json:"memoryHealth"`
	}
	ratings := feedbackTotals(db.Runs)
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
		projects = append(projects, view{Project: p, FeedbackSummary: ratings[p.ID], Memories: entries, Health: memory.Health(entries, now)})
	}
	snapshot(w, r, map[string]any{"system": system, "projects": projects, "runs": db.Runs, "evaluations": summary})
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
	var values appconfig.Input
	if !body(w, r, &values) {
		return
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
	s.configure(app, values.WebhookSecret, name)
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
	return Project{ID: projectID(repo.Installation, repo.ID), Installation: repo.Installation, RepositoryID: repo.ID, Repo: repo.FullName, Private: repo.Private, Branch: repo.DefaultBranch, Policy: Policy{Enabled: true, Automatic: false, Depth: c.Depth, Team: c.Team, Budget: c.Budget, TimeoutMinutes: max(1, int(c.Timeout/time.Minute)), MemoryDays: 30, Gate: "off", Models: []string{}}}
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
	app := s.liveApp(w)
	if app == nil {
		return
	}
	s.mu.Lock()
	var priorID string
	for _, p := range s.db.Projects {
		if p.Installation == req.Installation && strings.EqualFold(p.Repo, req.Repo) {
			priorID = p.ID
			break
		}
	}
	s.mu.Unlock()
	// Resolve the identity again from GitHub instead of trusting the browser's
	// inventory, which might be stale, forged or from a different installation.
	gh, err := app.ReadOnlyClientFor(r.Context(), req.Installation, req.Repo)
	if err != nil {
		reject(w, 403, "The installation cannot read this project.")
		return
	}
	repo, err := gh.Repository(r.Context(), req.Repo)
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
	if existing := next.project(p.ID); existing != nil {
		if !strings.EqualFold(existing.Repo, p.Repo) {
			reject(w, 409, "The repository has been renamed. Verify its identity before re-registering.")
			return
		}
		if existing.Branch != p.Branch {
			existing.Map, existing.MapAt = nil, nil
		}
		existing.Branch, existing.Private = p.Branch, p.Private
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

func (s *Service) settings(w http.ResponseWriter, r *http.Request) {
	var cfg Policy
	if !body(w, r, &cfg) {
		return
	}
	if cfg.Gate == "" {
		cfg.Gate = "off"
	}
	if !cfg.valid() {
		reject(w, 400, "Check the review limits, model IDs, file rules and gate.")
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
	if cfg.Enabled && len(cfg.Models) > 0 && !s.heimdallm {
		reject(w, 409, "Configure Heimdallm on this deployment first.")
		return
	}
	p.Policy = cfg
	if !s.commit(next) {
		reject(w, 500, "Could not save settings.")
		return
	}
	if !p.Enabled {
		for _, run := range s.db.Runs {
			if run.ProjectID == p.ID && run.FinishedAt == nil {
				s.stop(run.ID)
			}
		}
		s.persist()
	}
	ok(w)
}

func (s *Service) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Number *int `json:"number"`
	}
	if !body(w, r, &req) {
		return
	}
	if req.Number == nil || *req.Number < 0 || *req.Number > 2147483647 {
		reject(w, 400, "Choose a positive PR number or zero for a map.")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.db.project(r.PathValue("id"))
	if p == nil {
		reject(w, 404, "Project not found.")
		return
	}
	job := webhook.Job{Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Number: *req.Number, Reason: "manual"}
	if !s.enqueue(*p, job) {
		reject(w, 409, "Check project status, worker availability and queue capacity.")
		return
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

// pullRequests runs on explicit demand only. The response is a transient
// picker. Never use an inbox row as evidence about the revision to review.
func (s *Service) pullRequests(w http.ResponseWriter, r *http.Request) {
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
		reject(w, 502, "Could not get read access to pull requests for this project.")
		return
	}
	list, err := client.OpenPullRequests(r.Context(), project.Repo, project.RepositoryID)
	if err != nil {
		reject(w, 502, "GitHub could not verify this pull request list. Refresh the project and retry.")
		return
	}
	s.mu.Lock()
	p = s.db.project(project.ID)
	current := app == s.app && p != nil && p.Enabled && p.scope() == project.scope()
	s.mu.Unlock()
	if !current {
		reject(w, 409, "Project access changed. Refresh the project list.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response(w, 200, list)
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
	if action == "" {
		if value.TTLDays == 0 {
			value.TTLDays = p.MemoryDays
		}
		_, err = s.mem.Add(p.scope(), value)
	} else {
		switch action {
		case "revoke":
			err = s.mem.Revoke(p.scope(), r.PathValue("note"))
		case "reconfirm":
			_, err = s.mem.Reconfirm(p.scope(), r.PathValue("note"))
		default:
			reject(w, 404, "Unknown action.")
			return
		}
	}
	switch {
	case err == nil:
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
	case "run":
		var req struct {
			Configs string `json:"configs"`
			Split   string `json:"split"`
			Limit   *int   `json:"limit"`
		}
		if !body(w, r, &req) {
			return
		}
		if req.Limit == nil {
			reject(w, 400, "Choose a number of cases.")
			return
		}
		if err := s.eval.Start(req.Configs, req.Split, *req.Limit); err != nil {
			if errors.Is(err, ErrEvaluationOptions) {
				reject(w, 400, err.Error())
			} else {
				reject(w, 409, "Evaluations are unavailable or already running.")
			}
			return
		}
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
