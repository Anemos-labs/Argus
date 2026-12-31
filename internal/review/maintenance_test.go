package review

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Share only the synthetic signing fixture. Each case gets fresh grant
// state, storage and an in-process transport.
var maintenanceFixtureKey = sync.OnceValues(func() ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), nil
})

func maintenanceApp(t *testing.T) *github.App {
	t.Helper()
	p, err := maintenanceFixtureKey()
	if err != nil {
		t.Fatal(err)
	}
	app, err := github.NewApp(3, p, "https://synthetic.invalid")
	if err != nil {
		t.Fatal(err)
	}
	app.HTTP.Transport = reviewTransport{http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("unexpected transport call")
	})}
	return app
}

func maintenanceJob(head string) webhook.Job {
	return webhook.Job{ID: "fixture", Repo: pipelineRepo, Installation: 9, RepositoryID: 41, Head: head, Reason: "map_refresh"}
}

func TestMapMaintenanceRejectsInvalidClaimBeforeGrant(t *testing.T) {
	store, err := memory.Open(filepath.Join(t.TempDir(), "memory"))
	if err != nil {
		t.Fatal(err)
	}
	original := Runner{App: maintenanceApp(t), Cfg: Config{Timeout: time.Second}, Memory: store,
		MaintenanceBranch: "main", PolicyCurrent: func() bool { return true }}
	for name, change := range map[string]func(*Runner, *webhook.Job){
		"PR":           func(_ *Runner, j *webhook.Job) { j.Number = 7 },
		"comment":      func(_ *Runner, j *webhook.Job) { j.CommentID = 1 },
		"approval":     func(_ *Runner, j *webhook.Job) { j.Approval = &webhook.Approval{} },
		"manual":       func(_ *Runner, j *webhook.Job) { j.Reason = "manual" },
		"missing head": func(_ *Runner, j *webhook.Job) { j.Head = "" },
		"zero head":    func(_ *Runner, j *webhook.Job) { j.Head = strings.Repeat("0", 40) },
		"short head":   func(_ *Runner, j *webhook.Job) { j.Head = "aaaaaaa" },
		"invalid head": func(_ *Runner, j *webhook.Job) { j.Head = strings.Repeat("z", 40) },
		"unbound":      func(r *Runner, _ *webhook.Job) { r.MaintenanceBranch = "" },
		"no store":     func(r *Runner, _ *webhook.Job) { r.Memory = nil },
		"no policy":    func(r *Runner, _ *webhook.Job) { r.PolicyCurrent = nil },
		"revoked":      func(r *Runner, _ *webhook.Job) { r.PolicyCurrent = func() bool { return false } },
	} {
		t.Run(name, func(t *testing.T) {
			r, job := original, maintenanceJob(strings.Repeat("a", 40))
			change(&r, &job)
			out := r.Run(t.Context(), job)
			if out.Status != "skipped" || out.MemoryVerified || out.Map != nil || out.Workers != 0 {
				t.Fatal("invalid automatic refresh was authorized")
			}
		})
	}
}

// All Git data and the installation are synthetic. The in-process transport
// permits only a read-only grant, repository metadata and the pinned branch.
// localFetch confines Git to one temporary repository via file transport.
type maintenanceFixture struct {
	t                   *testing.T
	runner              Runner
	job                 webhook.Job
	scope               memory.Scope
	h                   pipelineHistory
	grants              *pipelineAPI
	dir                 string
	repositories, heads int
	enabled             bool
	change              func(string, int, map[string]any)
}

func (f *maintenanceFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost && r.URL.Path == "/app/installations/9/access_tokens" {
		f.grants.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+pipelineToken+"contents" {
		f.t.Fatal("map attempted a write or used a broader grant")
	}
	var data map[string]any
	var phase int
	var kind string
	switch r.URL.Path {
	case "/repos/" + pipelineRepo:
		f.repositories++
		phase, kind = f.repositories, "repo"
		data = map[string]any{"id": 41, "full_name": pipelineRepo, "default_branch": "main", "private": true, "visibility": "private", "fork": false, "archived": false, "disabled": false}
	case "/repos/" + pipelineRepo + "/branches/main":
		f.heads++
		phase, kind = f.heads, "branch"
		data = map[string]any{"name": "main", "commit": map[string]string{"sha": f.h.main}}
	default:
		f.t.Fatal("unexpected request during map maintenance")
	}
	if f.change != nil {
		f.change(kind, phase, data)
	}
	if err := json.NewEncoder(w).Encode(data); err != nil {
		f.t.Fatal(err)
	}
}

func maintenanceHistory(t *testing.T, limited bool) pipelineHistory {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	before := replaySnapshot{"quota.py": "COUNT = 2\n", "label.py": "COUNT = 3\n"}
	after := replaySnapshot{"quota.py": before["quota.py"], "label.py": "COUNT = 4\n"}
	if limited {
		after["huge.py"] = strings.Repeat("# synthetic line\n", 25000)
	}
	dir, base, head := replayHistory(t, before, after)
	return pipelineHistory{git: git, origin: dir, fork: base, main: head}
}

func newMaintenanceFixture(t *testing.T, h pipelineHistory) *maintenanceFixture {
	t.Helper()
	f := &maintenanceFixture{t: t, h: h, enabled: true, dir: t.TempDir(), grants: &pipelineAPI{t: t, h: h}, job: maintenanceJob(h.main)}
	h.localFetch(t, f.dir)
	f.scope = memory.Scope{Installation: 9, RepositoryID: 41, Repo: pipelineRepo}
	store, err := memory.Open(filepath.Join(f.dir, "memory"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"quota.py", "label.py"} {
		if _, err := store.Add(f.scope, memory.Input{Text: pipelineNote, Paths: []string{p}}); err != nil {
			t.Fatal(err)
		}
	}
	if old, err := store.ValidateFor(t.Context(), f.scope, h.origin, h.fork, nil); err != nil || old.Active != 2 {
		t.Fatal("failed to establish original evidence")
	}
	f.runner = Runner{App: maintenanceApp(t), Memory: store, MaintenanceBranch: "main",
		PolicyCurrent: func() bool { return f.enabled },
		Cfg: Config{Timeout: time.Minute, Gate: "all", Work: t.TempDir(), CacheDir: filepath.Join(f.dir, "cache"),
			Sleipnir: filepath.Join(f.dir, "no-provider")}}
	f.runner.App.HTTP.Transport = reviewTransport{f}
	f.runner.Progress = func(out Outcome) {
		if out.MemoryVerified || out.Memory.Context != "" || out.Map != nil || out.Workers != 0 {
			t.Error("progress published unverified evidence")
		}
	}
	return f
}

func (f *maintenanceFixture) run(ctx context.Context, fetch bool) Outcome {
	f.t.Helper()
	out := f.runner.Run(ctx, f.job)
	if !slices.Equal(f.grants.scopes, []string{"contents"}) || out.Workers != 0 || out.Posted != 0 || len(out.Teams)+len(out.Findings) != 0 ||
		out.GateConclusion != "" || out.InputTokens+out.OutputTokens != 0 || out.CostUSD != 0 || out.Memory.Context != "" {
		f.t.Fatal("map acquired unexpected scopes or live review state")
	}
	if entries, err := os.ReadDir(f.runner.Cfg.Work); err != nil || len(entries) != 0 {
		f.t.Fatal("maintenance checkout survived the job")
	}
	b, err := os.ReadFile(filepath.Join(f.dir, "fetches"))
	if fetch && (err != nil || string(b) != "checked\n") || !fetch && !os.IsNotExist(err) {
		f.t.Fatal("unexpected fetch count")
	}
	return out
}

func TestMapMaintenanceValidation(t *testing.T) {
	for _, tc := range []struct {
		name, reason, status string
		partial              bool
	}{
		{"verified", "map_refresh", "completed", false},
		{"limited map", "map_refresh", "partial", true},
		{"manual", "manual", "completed", false},
		{"push", "push", "completed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMaintenanceFixture(t, maintenanceHistory(t, tc.partial))
			f.job.Reason = tc.reason
			metadata, heads := 3, 3
			if tc.reason != "map_refresh" {
				f.runner.MaintenanceBranch, f.runner.PolicyCurrent = "", nil
				f.job.Head = f.h.fork
				metadata, heads = 1, 2
			}
			out := f.run(t.Context(), true)
			if f.repositories != metadata || f.heads != heads || out.Status != tc.status || !out.MemoryVerified ||
				out.Head != f.h.main || out.Base != f.h.main || out.Map == nil || out.Map.Base != f.h.main || out.Map.Head != "" ||
				out.Map.Partial != tc.partial || out.Memory.Active != 1 || out.Memory.Stale != 1 {
				t.Fatalf("wrong validation result (%s, metadata=%d, branches=%d)", out.Status, f.repositories, f.heads)
			}
			if tc.reason == "map_refresh" && out.BaseRef != "main" {
				t.Fatal("lost the approved default branch")
			}
			b, err := json.Marshal(out)
			if err != nil || !strings.Contains(string(b), `"memoryVerified":true`) || strings.Contains(string(b), pipelineNote) {
				t.Fatal("missing verification flag or private note leaked")
			}
		})
	}
}

func TestMapMaintenanceRechecksLiveClaim(t *testing.T) {
	h := maintenanceHistory(t, false)
	for _, tc := range []struct {
		phase        int
		kind, change string
	}{
		{1, "branch", "moved"},
		{1, "repo", "public"},
		{1, "repo", "wrong ID"},
		{1, "repo", "other name"},
		{1, "repo", "other branch"},
		{1, "branch", "disabled"},
		{2, "branch", "moved"},
		{2, "repo", "fork"},
		{2, "repo", "archived"},
		{2, "branch", "disabled"},
		{3, "branch", "moved"},
		{3, "repo", "public"},
		{3, "repo", "other branch"},
		{3, "repo", "wrong ID"},
		{3, "branch", "disabled"},
		{3, "branch", "canceled"},
	} {
		stage := []string{"", "before checkout", "after checkout", "before memory"}[tc.phase]
		t.Run(stage+"/"+tc.change, func(t *testing.T) {
			f := newMaintenanceFixture(t, h)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			changed := false
			f.change = func(kind string, phase int, data map[string]any) {
				if tc.kind != kind || tc.phase != phase {
					return
				}
				changed = true
				switch tc.change {
				case "moved":
					data["commit"] = map[string]string{"sha": h.fork}
				case "public":
					data["private"], data["visibility"] = false, "public"
				case "wrong ID":
					data["id"] = 42
				case "other name":
					data["full_name"] = "fixture/other"
				case "other branch":
					data["default_branch"] = "trunk"
				case "fork":
					data["fork"] = true
				case "archived":
					data["archived"] = true
				case "disabled":
					f.enabled = false
				case "canceled":
					cancel()
				}
			}
			out := f.run(ctx, tc.phase != 1)
			status := "skipped"
			if tc.change == "canceled" {
				status = "canceled"
			}
			if !changed || f.repositories != tc.phase || out.Status != status || out.MemoryVerified || out.Map != nil || out.Memory != (memory.Result{}) {
				t.Fatal("superseded maintenance published a result or continued processing")
			}
			if tc.phase < 3 {
				if _, err := os.Stat(f.runner.Cfg.CacheDir); !os.IsNotExist(err) {
					t.Fatal("stale checkout reached the map cache")
				}
			}
			entries, err := f.runner.Memory.List(f.scope)
			if err != nil || len(entries) != 2 {
				t.Fatal("lost original memories")
			}
			for _, note := range entries {
				if note.Status != memory.Active || note.BaseSHA != h.fork {
					t.Fatal("stale map updated trusted evidence")
				}
			}
		})
	}
}

func TestMapMaintenanceWithholdsUnverifiedResults(t *testing.T) {
	h := maintenanceHistory(t, false)
	t.Run("store unavailable", func(t *testing.T) {
		f := newMaintenanceFixture(t, h)
		if err := os.Rename(filepath.Join(f.dir, "memory"), filepath.Join(f.dir, "offline")); err != nil {
			t.Fatal(err)
		}
		out := f.run(t.Context(), true)
		if out.Status != "failed" || out.MemoryVerified || out.Map != nil {
			t.Fatal("storage failure claimed memory validation")
		}
	})
	t.Run("authorization changed after validation", func(t *testing.T) {
		f := newMaintenanceFixture(t, h)
		final := false
		f.runner.PolicyCurrent = func() bool {
			if f.heads < 3 {
				return true
			}
			// Policy checks run outside the memory store lock. Revoke the
			// opt-in once validation has committed its evidence, before the
			// runner can present that job as a successful refresh.
			notes, err := f.runner.Memory.List(f.scope)
			if err != nil {
				t.Fatal("could not inspect synthetic scope")
			}
			final = slices.ContainsFunc(notes, func(e memory.Entry) bool { return e.Status == memory.Stale })
			return !final
		}
		out := f.run(t.Context(), true)
		if !final || out.Status != "skipped" || out.MemoryVerified || out.Map != nil || out.Memory != (memory.Result{}) {
			t.Fatal("revoked maintenance published a successful refresh")
		}
	})
}
