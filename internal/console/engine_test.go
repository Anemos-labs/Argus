package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

const refreshPath = "/api/engine/refresh"
const privateProbeMarker = "private-marker"

func engineConfig(t *testing.T) Config {
	t.Helper()
	root := t.TempDir()
	login := filepath.Join(root, "login")
	if err := os.Mkdir(login, 0o700); err != nil {
		t.Fatal(err)
	}
	corpus := filepath.Join(root, "fixtures")
	writeEvaluationPair(t, corpus, "dev", "")
	return Config{Live: true, Workers: 1, State: filepath.Join(root, "state"), Corpus: corpus, Review: review.Config{
		Work: filepath.Join(root, "work"), Sleipnir: harness.FileOnlyBinary, FileOnly: true,
		ChatGPTFile: filepath.Join(login, "chatgpt.json"), HeimdallmKey: filepath.Join(root, "synthetic-key"),
	}}
}

func syntheticProbes() engineChecks {
	return engineChecks{
		isolation: func(context.Context) error { return nil },
		preflight: func(_ context.Context, path string) (harness.Capabilities, error) {
			return harness.Capabilities{Version: harness.Version, Binary: path}, nil
		},
	}
}

func engineConsole(t *testing.T, c Config, checks engineChecks) *githubConsole {
	t.Helper()
	s, err := openWithChecks(t.Context(), c, checks)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	const token = "synthetic-provider-refresh-only-credential"
	h, err := s.Admin(token)
	if err != nil {
		t.Fatal(err)
	}
	f := &githubConsole{t: t, s: s, cfg: c, api: h, secret: privateProbeMarker}
	f.call("/api/login", map[string]string{"token": token}, 200)
	return f
}

func writeSyntheticAccess(t *testing.T, c Config) {
	t.Helper()
	for path, mode := range map[string]os.FileMode{c.Review.ChatGPTFile: 0o600, c.Review.HeimdallmKey: 0o400} {
		if path == "" {
			continue
		}
		if err := os.WriteFile(path, []byte(privateProbeMarker), mode); err != nil {
			t.Fatal(err)
		}
	}
}

type providerDashboard struct {
	System struct {
		Engine           bool
		EngineStatus     string
		Heimdallm        bool
		Benchmark        bool
		BenchmarkRunning bool
		Corpora          []string
	}
	Evaluations *bench.Summary
}

func providerState(t *testing.T, f *githubConsole, astra, heimdallm bool) providerDashboard {
	t.Helper()
	var state providerDashboard
	raw := f.call("/api/state", nil, 200)
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	s := state.System
	if s.Engine != astra || s.Heimdallm != heimdallm || s.Benchmark != astra || (len(s.Corpora) > 0) != astra ||
		s.EngineStatus == "" || bytes.Contains(raw, []byte(filepath.Dir(f.cfg.State))) {
		t.Fatal("provider state disagrees with benchmark readiness or exposed a private path")
	}
	return state
}

func TestEngineRefreshAuthentication(t *testing.T) {
	c := engineConfig(t)
	checks := syntheticProbes()
	probes := 0
	checks.isolation = func(context.Context) error { probes++; return nil }
	f := engineConsole(t, c, checks)
	session := f.cookie
	f.cookie = nil
	f.call(refreshPath, struct{}{}, 401)
	f.cookie = session
	f.call(refreshPath, nil, 405)
	denied := httptest.NewRecorder()
	f.s.Webhook().ServeHTTP(denied, httptest.NewRequest("POST", refreshPath, nil))
	if denied.Code != 404 {
		t.Fatal("refresh exposed on webhook listener")
	}
	for _, raw := range []string{"", "null", "[]", "1", "{}{}", `{"binary":"private-marker"}`, `{"token":"private-marker"}`, `{"fileOnly":false}`} {
		w := approvalPost(f, refreshPath, raw)
		if w.Code != 400 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), privateProbeMarker) {
			t.Fatal("accepted or echoed unrecognized refresh parameters")
		}
	}
	req := historyRequest("POST", refreshPath, []byte("{}"), session)
	req.Host = "localhost:3700"
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Del("X-Argus")
	historyCheck(t, f.api, req, 403)
	req = historyRequest("POST", refreshPath, []byte("{}"), session)
	req.Host = "localhost:3700"
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Set("Content-Type", "text/plain")
	historyCheck(t, f.api, req, 415)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if code := archivePost(canceled, f, refreshPath, "{}"); code != 408 {
		t.Fatal("an abandoned request initiated provider checks")
	}
	if probes != 1 {
		t.Fatal("invalid request ran local checks")
	}
	if got := f.call(refreshPath, struct{}{}, 200); string(bytes.TrimSpace(got)) != `{"ok":true}` || probes != 2 {
		t.Fatal("missing login failed the local runtime check")
	}
	c = engineConfig(t)
	c.Live = false
	offline := engineConsole(t, c, checks)
	offline.call(refreshPath, struct{}{}, 409)
	if probes != 2 {
		t.Fatal("offline service launched a probe")
	}
}

func TestEngineRefreshLoginRotationAndHistory(t *testing.T) {
	c := engineConfig(t)
	f := engineConsole(t, c, syntheticProbes())
	e := f.s.eval
	initial := savePreview(t, e.dir, e.defaults)
	start := providerState(t, f, false, false)
	if !strings.Contains(start.System.EngineStatus, "isolation verified") || !strings.Contains(start.System.EngineStatus, "login") {
		t.Fatal("a missing login was presented as an isolation failure")
	}
	writeSyntheticAccess(t, c)
	login := filepath.Dir(c.Review.ChatGPTFile)
	if err := os.Mkdir(filepath.Join(login, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(login, ".chatgpt-rotate.tmp"), []byte(privateProbeMarker), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(login, "config.json")
	if err := os.WriteFile(config, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	providerState(t, f, true, true)

	if err := os.Chmod(c.Review.HeimdallmKey, 0o644); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	providerState(t, f, true, false)
	if err := os.Chmod(c.Review.HeimdallmKey, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"setting":"private-marker"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	state := providerState(t, f, false, true)
	if state.Evaluations == nil || state.Evaluations.PlanID != initial.PlanID || f.s.eval != e {
		t.Fatal("readiness refresh lost saved benchmark history")
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(c.Review.ChatGPTFile, 0o644); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	providerState(t, f, false, true)
	if err := os.Chmod(c.Review.ChatGPTFile, 0o600); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	providerState(t, f, true, true)
}

func TestEngineRefreshPinnedExecutable(t *testing.T) {
	c := engineConfig(t)
	c.Review.FileOnly = false
	c.Review.Sleipnir = "synthetic"
	writeSyntheticAccess(t, c)
	checks := syntheticProbes()
	pinned := filepath.Join(t.TempDir(), "pinned")
	calls := 0
	mode := ""
	checks.isolation = func(context.Context) error { t.Fatal("unexpected file-only check"); return nil }
	checks.preflight = func(_ context.Context, path string) (harness.Capabilities, error) {
		calls++
		if calls == 1 && path != "synthetic" || calls > 1 && path != pinned {
			t.Fatal("refresh attempted dynamic executable selection")
		}
		cap := harness.Capabilities{Binary: pinned, Version: harness.Version}
		switch mode {
		case "version":
			cap.Version = "v0.0.0"
		case "path":
			cap.Binary = filepath.Join(pinned, "other")
		case "probe":
			return cap, errors.New(privateProbeMarker)
		}
		return cap, nil
	}
	f := engineConsole(t, c, checks)
	providerState(t, f, true, true)
	if f.s.cfg.Review.Sleipnir != pinned || f.s.eval.defaults.Binary != pinned {
		t.Fatal("startup path not pinned")
	}
	for _, failure := range []string{"version", "path", "probe"} {
		mode = failure
		f.call(refreshPath, struct{}{}, 503)
		providerState(t, f, false, false)
		mode = ""
		f.call(refreshPath, struct{}{}, 200)
		providerState(t, f, true, true)
	}

	c = engineConfig(t)
	c.Review.FileOnly = false
	c.Review.Sleipnir = "missing-at-startup"
	calls = 0
	checks.preflight = func(context.Context, string) (harness.Capabilities, error) {
		calls++
		return harness.Capabilities{}, errors.New(privateProbeMarker)
	}
	missing := engineConsole(t, c, checks)
	missing.call(refreshPath, struct{}{}, 503)
	if state := providerState(t, missing, false, false); calls != 1 || !strings.Contains(state.System.EngineStatus, "restart") {
		t.Fatal("an unresolved startup name was probed again or lacked recovery guidance")
	}
}

func TestEngineRefreshFileOnlyFailClosed(t *testing.T) {
	c := engineConfig(t)
	writeSyntheticAccess(t, c)
	probes := 0
	isolated := true
	checks := syntheticProbes()
	checks.isolation = func(context.Context) error {
		if !isolated {
			return errors.New(privateProbeMarker)
		}
		return nil
	}
	checks.preflight = func(_ context.Context, path string) (harness.Capabilities, error) {
		probes++
		return harness.Capabilities{Binary: path, Version: harness.Version}, nil
	}
	f := engineConsole(t, c, checks)
	providerState(t, f, true, true)
	isolated = false
	f.call(refreshPath, struct{}{}, 503)
	if state := providerState(t, f, false, false); !strings.Contains(state.System.EngineStatus, "isolation checks failed") || probes != 1 {
		t.Fatal("failed isolation reached unconfined preflight or left a provider enabled")
	}
	isolated = true
	f.call(refreshPath, struct{}{}, 200)
	providerState(t, f, true, true)
	c = engineConfig(t)
	c.Review.Sleipnir = "untrusted"
	if svc, err := openWithChecks(t.Context(), c, checks); err == nil || svc != nil {
		t.Fatal("startup accepted a file-only executable override")
	}
}

func TestEngineRefreshIsolationFromConcurrentRequests(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		c := engineConfig(t)
		writeSyntheticAccess(t, c)
		entered, release := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		checks := syntheticProbes()
		var probes atomic.Int32
		checks.isolation = func(ctx context.Context) error {
			if probes.Add(1) == 1 {
				return nil
			}
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		f := engineConsole(t, c, checks)
		t.Cleanup(unblock)
		request, disconnect := context.WithCancel(t.Context())
		t.Cleanup(disconnect)
		done := make(chan int, 1)
		go func() { done <- archivePost(request, f, refreshPath, "{}") }()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("refresh did not enter isolation check")
		}
		// An accepted check finishes even if the user closes the tab.
		disconnect()
		f.call(refreshPath, struct{}{}, 409)
		if probes.Load() != 2 {
			t.Fatal("simultaneous refresh ran multiple probes")
		}
		if err := os.Remove(c.Review.ChatGPTFile); err != nil {
			t.Fatal(err)
		}
		providerState(t, f, true, true)
		if shutdown {
			f.s.Close()
			if <-done != 503 {
				t.Fatal("interrupted refresh returned success")
			}
			f.call(refreshPath, struct{}{}, 409)
			providerState(t, f, false, false)
			if f.s.eval.Start("A", "dev", 2) != ErrEvaluationDisabled {
				t.Fatal("shutdown enabled evaluation")
			}
		} else {
			unblock()
			if <-done != 200 {
				t.Fatal("refresh failed")
			}
			providerState(t, f, false, true)
		}
	}
}

func TestEngineRefreshAtomicDashboard(t *testing.T) {
	c := engineConfig(t)
	writeSyntheticAccess(t, c)
	checks := syntheticProbes()
	var offline atomic.Bool
	checks.isolation = func(context.Context) error {
		if offline.Load() {
			return errors.New(privateProbeMarker)
		}
		return nil
	}
	f := engineConsole(t, c, checks)
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 40 {
				req := httptest.NewRequest("GET", "http://localhost:3700/api/state", nil)
				req.AddCookie(f.cookie)
				req.Header.Set("X-Argus", "1")
				w := httptest.NewRecorder()
				f.api.ServeHTTP(w, req)
				var v providerDashboard
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.System.Engine != v.System.Heimdallm ||
					v.System.Benchmark != v.System.Engine || (len(v.System.Corpora) > 0) != v.System.Engine {
					t.Error("state contained a partial readiness update")
					return
				}
			}
		})
	}
	for range 20 {
		offline.Store(true)
		f.call(refreshPath, struct{}{}, 503)
		offline.Store(false)
		f.call(refreshPath, struct{}{}, 200)
	}
	group.Wait()
}

func TestEngineRefreshEvaluationCancellation(t *testing.T) {
	c := engineConfig(t)
	writeSyntheticAccess(t, c)
	f := engineConsole(t, c, syntheticProbes())
	e := f.s.eval
	initial := savePreview(t, e.dir, e.defaults)
	started := make(chan context.Context, 1)
	e.run = func(ctx context.Context, _ bench.Options) (bench.Summary, error) {
		started <- ctx
		<-ctx.Done()
		return bench.Summary{}, ctx.Err()
	}
	if err := e.Start("A", "dev", 2); err != nil {
		t.Fatal(err)
	}
	var active context.Context
	select {
	case active = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("benchmark did not start")
	}
	if err := os.Remove(c.Review.HeimdallmKey); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	if active.Err() != nil || !providerState(t, f, true, false).System.BenchmarkRunning {
		t.Fatal("unrelated key loss canceled the Astra benchmark")
	}
	if err := os.Remove(c.Review.ChatGPTFile); err != nil {
		t.Fatal(err)
	}
	f.call(refreshPath, struct{}{}, 200)
	evaluationDone(t, e)
	v := providerState(t, f, false, false)
	if active.Err() == nil || v.System.BenchmarkRunning || v.Evaluations == nil || v.Evaluations.PlanID != initial.PlanID || e.Start("A", "dev", 2) != ErrEvaluationDisabled {
		t.Fatal("a revoked evaluator remained runnable or lost history")
	}
}

func TestEngineRefreshCancelsOnlyAffectedReviews(t *testing.T) {
	for _, lost := range []string{"astra", "heimdallm"} {
		t.Run(lost, func(t *testing.T) {
			f := newGitHubConsole(t)
			c := engineConfig(t)
			writeSyntheticAccess(t, c)
			f.s.mu.Lock()
			f.s.checks = syntheticProbes()
			f.s.cfg.Review.ChatGPTFile = c.Review.ChatGPTFile
			f.s.cfg.Review.HeimdallmKey = c.Review.HeimdallmKey
			f.s.mu.Unlock()
			f.call(refreshPath, struct{}{}, 200)
			f.register(71, "Atlas/Beacon", 200)
			f.register(72, "Hera/Beacon", 200)
			const heraAPI = "/api/projects/72-801/"
			hera := f.state().project(t, "72-801").Policy
			hera.Models = []string{"heimdallm/example/one"}
			f.call(heraAPI+"settings", hera, 200)
			affected, other, id, path := atlasAPI, heraAPI, "71-701", c.Review.ChatGPTFile
			if lost == "heimdallm" {
				affected, other, id, path = heraAPI, atlasAPI, "72-801", c.Review.HeimdallmKey
			}
			project := f.state().project(t, id).Project
			f.manual(affected, 1)
			f.next().result <- review.Outcome{Status: "completed"}
			f.idle()
			f.manual(affected, 2)
			live := f.next()
			if !f.s.currentPolicy(project, live.job.ID) {
				t.Fatal("review never acquired its initial publication policy")
			}
			f.manual(affected, 3)
			f.manual(other, 4)
			f.call(affected+"run", map[string]int{"number": 0}, 200)
			stale := f.preview(affected, 5)
			unaffected := f.preview(other, 6)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			f.call(refreshPath, struct{}{}, 200)
			if live.ctx.Err() == nil || f.s.currentPolicy(project, live.job.ID) {
				t.Fatal("lost authorization left a review running or allowed publication")
			}
			if blocked := f.preview(affected, 7); blocked.Allowed || blocked.Permit != "" {
				t.Fatal("unavailable provider issued a fresh approval")
			}
			view := f.state()
			for _, r := range view.Runs {
				switch r.Number {
				case 1:
					if r.Status != "completed" {
						t.Fatal("a completed review was revoked")
					}
				case 2, 3:
					if r.Status != "canceled" || r.FinishedAt == nil || r.Number == 3 && r.StartedAt != nil {
						t.Fatal("affected active or queued work escaped cancellation")
					}
				case 0, 4:
					if r.FinishedAt != nil {
						t.Fatal("unaffected provider or map work was canceled")
					}
				}
			}
			if err := os.WriteFile(path, []byte(privateProbeMarker), 0o600); err != nil {
				t.Fatal(err)
			}
			f.call(refreshPath, struct{}{}, 200)
			if f.s.currentPolicy(project, live.job.ID) {
				t.Fatal("a recovered provider resurrected a revoked publication decision")
			}
			f.call(affected+"run", approvedRun(stale), 409)
			f.call(other+"run", approvedRun(unaffected), 200)
			want := map[int]bool{0: true, 4: true, 6: true}
			for range 3 {
				survivor := f.next()
				if !want[survivor.job.Number] || survivor.ctx.Err() != nil {
					t.Fatal("wrong worker survived provider revocation")
				}
				delete(want, survivor.job.Number)
				survivor.result <- review.Outcome{Status: "completed"}
			}
			if len(f.idle().Runs) != 6 || len(want) != 0 {
				t.Fatal("provider change duplicated work or lost history")
			}
		})
	}
}
