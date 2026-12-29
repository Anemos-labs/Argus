package console

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

const pauseAPI = "/api/model/pause"
const resumeAPI = "/api/model/resume"

func readPause(t *testing.T, f *githubConsole) modelPauseStatus {
	t.Helper()
	var view struct {
		System struct{ ModelPause modelPauseStatus }
	}
	if err := json.Unmarshal(f.call("/api/state", nil, 200), &view); err != nil {
		t.Fatal(err)
	}
	return view.System.ModelPause
}

func TestPauseModelDrainsReviewsAndPreservesMaps(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	if got := readPause(t, f); got.Paused || !got.Persisted || got.Revision != "" {
		t.Fatal("unexpected initial model control")
	}
	// Keep one request active, a separate installation queued and a map behind them.
	f.manual(atlasAPI, 11)
	active := f.next()
	f.manual("/api/projects/72-801/", 12)
	stale := f.preview(atlasAPI, 13)
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	f.call(pauseAPI, struct{}{}, 200)
	select {
	case <-active.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("active review not canceled")
	}
	job := f.next()
	if job.job.Number != 0 {
		t.Fatal("queued PR dispatched during pause")
	}
	job.result <- review.Outcome{Status: "completed"}
	state := f.idle()
	if len(state.Runs) != 3 || state.Runs[0].Status != "completed" || state.Runs[1].Status != "canceled" || state.Runs[1].StartedAt != nil ||
		state.Runs[2].Status != "canceled" || state.Runs[2].StartedAt == nil {
		t.Fatal("pause mishandled active, queued, or map job")
	}
	f.s.mu.Lock()
	permits := len(f.s.approvals) + len(f.s.approvedJobs)
	f.s.heimdallm = true
	unavailable := !f.s.providerReady(nil) && !f.s.providerReady([]string{"example/provider"})
	f.s.mu.Unlock()
	if permits != 0 || !unavailable {
		t.Fatal("pause retained manual approvals or provider admission")
	}
	f.call(atlasAPI+"preview", map[string]int{"number": 14}, 409)
	if !f.s.admit(webhook.Job{Installation: 71, RepositoryID: 701, Repo: "Atlas/Beacon", Number: 15, Reason: "command", CommentID: 27}) {
		t.Fatal("paused event should be ignored")
	}
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	mapping := f.next()
	if mapping.job.Number != 0 {
		t.Fatal("unexpected model work during pause")
	}
	mapping.result <- review.Outcome{Status: "completed"}
	if len(f.idle().Runs) != 4 {
		t.Fatal("ignored event added a job")
	}
	first := readPause(t, f)
	if !first.Paused || !first.Persisted || first.Revision == "" {
		t.Fatal("missing persisted pause")
	}
	f.s.Close()
	f.open()
	if restored := readPause(t, f); restored != first {
		t.Fatal("restart lost pause")
	}
	f.call(atlasAPI+"preview", map[string]int{"number": 14}, 409)
	f.call(pauseAPI, struct{}{}, 200)
	second := readPause(t, f)
	if second.Revision == first.Revision {
		t.Fatal("pause did not invalidate an older window")
	}
	f.call(resumeAPI, map[string]string{"revision": first.Revision}, 409)
	f.call(resumeAPI, map[string]string{"revision": second.Revision}, 200)
	f.call(resumeAPI, map[string]string{"revision": second.Revision}, 409)
	f.call(atlasAPI+"run", approvedRun(stale), 409)
	f.manual(atlasAPI, 16)
	fresh := f.next()
	if fresh.job.Number != 16 {
		t.Fatal("resume replayed canceled work")
	}
	fresh.result <- review.Outcome{Status: "completed"}
	if len(f.idle().Runs) != 5 {
		t.Fatal("only a newly authorized job should have been added")
	}
}

func TestPauseModelStopsEvaluationAcrossRefresh(t *testing.T) {
	f := newGitHubConsole(t)
	e := evaluationFixture(t)
	f.s.eval.Close()
	f.s.eval = e
	ready := e.snapshot().evaluationReadiness
	entered, drain := make(chan struct{}), make(chan struct{})
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		close(entered)
		<-ctx.Done()
		close(drain)
		return bench.Summary{}, ctx.Err()
	}
	payload := map[string]any{"configs": "E", "split": "dev", "limit": 2}
	f.call("/api/evaluations/run", f.previewEvaluation(payload), 200)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("synthetic runner did not start")
	}
	f.call(pauseAPI, struct{}{}, 200)
	select {
	case <-drain:
	case <-time.After(5 * time.Second):
		t.Fatal("synthetic runner did not drain")
	}
	evaluationDone(t, e)
	e.applyReadiness(ready)
	f.call("/api/evaluations/run", payload, 409)
	if e.snapshot().available || !errors.Is(e.Start("B", "dev", 2), ErrEvaluationDisabled) {
		t.Fatal("readiness lifted the pause")
	}
	f.call(resumeAPI, map[string]string{"revision": readPause(t, f).Revision}, 200)
	if v := e.snapshot(); !v.available || v.running {
		t.Fatal("resume did not restore availability or replayed work")
	}
}

func TestPauseModelCatalogFailure(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.manual(atlasAPI, 1)
	active := f.next()
	// A directory cannot atomically replace a catalog. Use a second, entirely
	// synthetic state location so the original remains available for cleanup.
	bad := t.TempDir()
	if err := os.Mkdir(filepath.Join(bad, "catalog.json"), 0700); err != nil {
		t.Fatal(err)
	}
	swap := func(dir string) { f.s.mu.Lock(); f.s.cfg.State = dir; f.s.mu.Unlock() }
	defer swap(f.cfg.State)
	swap(bad)
	f.call(pauseAPI, struct{}{}, 503)
	select {
	case <-active.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("storage failure left worker active")
	}
	state := readPause(t, f)
	if !state.Paused || state.Persisted {
		t.Fatal("unsaved pause not distinguished")
	}
	f.call(resumeAPI, map[string]string{"revision": state.Revision}, 503)
	if got := readPause(t, f); got != state {
		t.Fatal("resume changed state without saving")
	}
	swap(f.cfg.State)
	f.call(pauseAPI, struct{}{}, 200)
	state = readPause(t, f)
	if !state.Paused || !state.Persisted {
		t.Fatal("retry did not save the pause")
	}
	f.call(resumeAPI, map[string]string{"revision": state.Revision}, 200)
}

func TestPauseModelAccess(t *testing.T) {
	f := newGitHubConsole(t)
	for _, endpoint := range []string{pauseAPI, resumeAPI} {
		auth := f.cookie
		f.cookie = nil
		f.call(endpoint, struct{}{}, 401)
		f.cookie = auth
		f.call(endpoint, nil, 405)
		f.call(endpoint, map[string]bool{"enabled": true}, 400)
		w := httptest.NewRecorder()
		f.s.Webhook().ServeHTTP(w, httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader("{}")))
		if w.Code != 404 {
			t.Fatal("control available on webhook listener")
		}
	}
	f.call(resumeAPI, struct{}{}, 409)
	if p := readPause(t, f); p.Paused || p.Revision != "" {
		t.Fatal("invalid control request changed admission")
	}
}
