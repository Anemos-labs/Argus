package console

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/review"
)

func (e *Evaluator) Status() (available, running bool, message string, summary *bench.Summary) {
	return e.status(e.snapshot())
}

// Direct dispatch for synthetic runner and storage tests only. Production
// submissions must use a current, one-use evaluation preview.
func (e *Evaluator) Start(configs, split string, limit int) error {
	return e.StartMatrix(configs, split, limit, "fixtures", false)
}

func (e *Evaluator) StartMatrix(configs, split string, limit int, corpus string, restricted bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	o, err := e.selectionLocked(configs, split, limit, corpus, restricted, e.defaults.MaxNewTrials)
	if err != nil {
		return err
	}
	return e.launchLocked(o, corpus, nil)
}

// No live runner is used in these tests. Use the actual planner on a local
// toy pair, with no model calls, attempts, worker counts, or invented scores.
func writeEvaluationPair(t testing.TB, corpus, split, prefix string) {
	t.Helper()
	for _, name := range []string{"short", "long"} {
		expect := "[]"
		if name == "short" {
			expect = `[{"path":"word.go","start":2,"end":2,"category":"length","description":"Word must have four letters.","pattern":"length"}]`
		}
		info := `{"id":"` + prefix + name + `","suite":"correctness","split":"` + split + `","language":"go","title":"Rename word","pair":"` + prefix + `rename","expected":` + expect + `}`
		dir := filepath.Join(corpus, prefix+name)
		for folder, word := range map[string]string{"base": "word", "head": map[string]string{"short": "one", "long": "four"}[name]} {
			if err := os.MkdirAll(filepath.Join(dir, folder), 0o700); err != nil {
				t.Fatal(err)
			}
			body := "package word\nconst Label = \"" + word + "\"\n"
			if err := os.WriteFile(filepath.Join(dir, folder, "word.go"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "case.json"), []byte(info), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func evaluationFixture(t testing.TB) *Evaluator {
	t.Helper()
	corpus := t.TempDir()
	writeEvaluationPair(t, corpus, "dev", "")
	cfg := review.Config{Work: t.TempDir(), Sleipnir: "not-installed", ChatGPTFile: "unused", Budget: 2, Timeout: time.Hour}
	e := NewEvaluator(t.TempDir(), corpus, cfg, true)
	t.Cleanup(e.Close)
	e.run = func(context.Context, bench.Options) (bench.Summary, error) {
		t.Error("unexpected runner call")
		return bench.Summary{}, errors.New("unexpected runner call")
	}
	return e
}

func evaluationDone(t *testing.T, e *Evaluator) {
	t.Helper()
	e.mu.Lock()
	job := e.active
	e.mu.Unlock()
	if job == nil {
		return
	}
	select {
	case <-job.done:
	case <-time.After(5 * time.Second):
		t.Fatal("evaluation did not stop")
	}
}

func savePreview(t *testing.T, dir string, o bench.Options) bench.Summary {
	t.Helper()
	s, err := bench.Preview(o)
	if err != nil {
		t.Fatal(err)
	}
	if s.Planned <= 0 || s.Completed != 0 || s.Failed != 0 || s.Configs[0].F1 != nil {
		t.Fatal("expected only an unstarted plan")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestEvaluatorAdmission(t *testing.T) {
	e := evaluationFixture(t)
	for _, item := range []struct {
		arms, split string
		limit       int
	}{
		{"", "dev", 2}, {"A,,B", "dev", 2}, {"D,D", "dev", 0}, {"b", "dev", 2},
		{" A,A ", "dev", 2}, {"AB", "dev", 2}, {"I", "dev", 2}, {"A", "dev", 3},
		{"F, G,F", "dev", 2}, {"H, H", "dev", 2}, {"A,B,C,D,E,F,G,H,A", "dev", 2}, {"F,G,h", "dev", 2},
		{"A", "dev", 10}, {"A", "holdout", -2}, {"A", "all", 0}, {"A", "holdout ", 2},
	} {
		if err := e.Start(item.arms, item.split, item.limit); !errors.Is(err, ErrEvaluationOptions) {
			t.Fatalf("invalid options admitted: %+v", item)
		}
	}
	for _, limit := range []int{0, 2, 4, 6, 8} {
		t.Run("valid selection", func(t *testing.T) {
			// A disabled controller validates the selection without starting it.
			disabled := NewEvaluator(t.TempDir(), "", review.Config{}, false)
			err := disabled.Start("A, B,C,D,E", "holdout", limit)
			if !errors.Is(err, ErrEvaluationDisabled) {
				t.Fatalf("expected disabled evaluator, got %v", err)
			}
		})
	}
	if e.Cancel() {
		t.Fatal("canceled idle evaluator")
	}
	e.Close()
	if !errors.Is(e.Start("A", "dev", 2), ErrEvaluationDisabled) {
		t.Fatal("closed evaluator accepted work")
	}
}

func TestEvaluatorExplicitConfigurationSubsets(t *testing.T) {
	e := NewEvaluator(t.TempDir(), "", review.Config{}, false)
	defer e.Close()
	if e.defaults.Configs != "A,B,C" {
		t.Fatal("default evaluations opted into additional configurations")
	}
	// Disabled evaluators check the selection without dispatching work.
	// Exercise every nonempty subset, including each independent panel alone.
	const ids = "ABCDEFGH"
	for mask := 1; mask < 1<<len(ids); mask++ {
		var chosen []string
		for i, id := range ids {
			if mask&(1<<i) != 0 {
				chosen = append(chosen, string(id))
			}
		}
		if err := e.Start(strings.Join(chosen, ", "), "dev", 2); err != ErrEvaluationDisabled {
			t.Fatalf("valid selection %v returned %v", chosen, err)
		}
	}
}

func TestEvaluatorIndependentPanelAPI(t *testing.T) {
	e := evaluationFixture(t)
	called := make(chan bench.Options, 1)
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		select {
		case called <- o:
			return bench.Summary{}, errors.New("synthetic stop before model execution")
		case <-ctx.Done():
			return bench.Summary{}, ctx.Err()
		}
	}
	h, cookie := historyHandler(t, e)
	post := func(configs string, code int) {
		t.Helper()
		input := map[string]any{"configs": configs, "split": "dev", "limit": 2}
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if code == 200 {
			data = previewedRun(t, h, cookie, input)
		}
		historyCheck(t, h, historyRequest("POST", "/api/evaluations/run", data, cookie), code)
	}
	post("H, F,H", 400)
	post("F,G,I", 400)
	for _, ids := range []string{"H,F,G,E", "A,B,C,D,E,F,G,H", "A,B,C"} {
		post(strings.ReplaceAll(ids, ",", ", "), 200)
		o := selectedOptions(t, e, called)
		want := e.defaults
		want.Configs, want.Limit = ids, 2
		want.ExpectedPlanID = historyPreview(t, want).PlanID
		if o != want || o.BudgetUSD != 2 || o.Timeout != 20*time.Minute || o.Parallel != 1 {
			t.Fatal("panel selection changed order, per-trial budget, timeout or concurrency")
		}
		s := historyPreview(t, o)
		ordered := strings.Split(ids, ",")
		if len(s.Configs) != len(ordered) || s.Planned != len(ordered)*2 {
			t.Fatal("unexpected panel matrix size")
		}
		for i, m := range s.Configs {
			if m.ID != ordered[i] || strings.Contains("EFGH", m.ID) && (m.Depth != "standard" || m.Team != 8 || !m.Impact) {
				t.Fatal("planner changed a configuration ID or panel settings")
			}
		}
	}
}

func TestEvaluatorExclusionAndCancellation(t *testing.T) {
	e := evaluationFixture(t)
	started := make(chan bench.Options, 1)
	draining := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		started <- o
		<-ctx.Done()
		close(draining)
		<-release
		return bench.Summary{}, ctx.Err()
	}
	var admitted atomic.Int32
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			switch err := e.Start(" D, A,B,C ", "dev", 2); err {
			case nil:
				admitted.Add(1)
			case ErrEvaluationRunning:
			default:
				t.Errorf("unexpected admission failure %v", err)
			}
		})
	}
	group.Wait()
	if admitted.Load() != 1 {
		t.Fatalf("admitted %d concurrent evaluations", admitted.Load())
	}
	select {
	case o := <-started:
		if !o.Live || o.Report || o.Configs != "D,A,B,C" || o.Split != "dev" || o.Limit != 2 ||
			o.Parallel != 1 || o.Timeout != 20*time.Minute || o.WallTimeout != 2*time.Hour ||
			o.Binary != "not-installed" || o.ChatGPTFile != "unused" || o.BudgetUSD != 2 {
			t.Fatal("unknown settings reached the runner")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("evaluation did not start")
	}
	if available, running, msg, summary := e.Status(); !available || !running || !strings.Contains(msg, "8 trials") ||
		!strings.Contains(msg, "fixtures (Docker)") || summary != nil {
		t.Fatal("incorrect status before a trial settles")
	}

	// A second service process must not rotate the active checkpoint.
	other := NewEvaluator(filepath.Dir(e.dir), e.defaults.Corpus, review.Config{}, true)
	t.Cleanup(other.Close)
	other.run = func(context.Context, bench.Options) (bench.Summary, error) {
		t.Error("second process acquired active storage")
		return bench.Summary{}, errors.New("unexpected second runner")
	}
	if err := other.Start("A", "dev", 2); err != nil {
		t.Fatal(err)
	}
	evaluationDone(t, other)
	if _, running, msg, _ := other.Status(); running || !strings.Contains(msg, "in use") {
		t.Fatal("missing storage contention status")
	}

	if !e.Cancel() || e.Cancel() {
		t.Fatal("cancellation was not idempotent")
	}
	if _, running, msg, _ := e.Status(); !running || !strings.Contains(msg, "fixtures (Docker)") {
		t.Fatal("cancellation lost the active selection")
	}
	select {
	case <-draining:
	case <-time.After(5 * time.Second):
		t.Fatal("context was not canceled")
	}
	if err := e.Start("A", "dev", 2); !errors.Is(err, ErrEvaluationRunning) {
		t.Fatal("new run admitted before cleanup")
	}
	unblock()
	evaluationDone(t, e)
	if _, running, msg, _ := e.Status(); running || !strings.Contains(msg, "canceled") {
		t.Fatal("canceled work reported as complete")
	}
}

func TestEvaluatorShutdownAndDeadline(t *testing.T) {
	for _, stop := range []string{"shutdown", "timeout"} {
		t.Run(stop, func(t *testing.T) {
			e := evaluationFixture(t)
			if stop == "timeout" {
				e.defaults.WallTimeout = time.Second
			}
			started, drained := make(chan struct{}), make(chan struct{})
			e.run = func(ctx context.Context, _ bench.Options) (bench.Summary, error) {
				close(started)
				<-ctx.Done()
				close(drained)
				return bench.Summary{}, ctx.Err()
			}
			if err := e.Start("D", "dev", 0); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("runner did not start")
			}
			if stop == "shutdown" {
				var group sync.WaitGroup
				for range 4 {
					group.Go(e.Close)
				}
				group.Wait()
			} else {
				evaluationDone(t, e)
			}
			select {
			case <-drained:
			default:
				t.Fatal("worker leaked")
			}
			available, running, msg, _ := e.Status()
			if running || stop == "shutdown" && available || stop == "timeout" && !strings.Contains(msg, "time limit") {
				t.Fatalf("incorrect terminal state %v %v %q", available, running, msg)
			}
		})
	}
}

func TestEvaluatorOfflineProgressAndRotation(t *testing.T) {
	e := evaluationFixture(t)
	prev := savePreview(t, e.dir, e.defaults)
	offline := NewEvaluator(filepath.Dir(e.dir), "", review.Config{}, false)
	defer offline.Close()
	if available, running, _, s := offline.Status(); available || running || s == nil || s.PlanID != prev.PlanID {
		t.Fatal("offline dashboard failed to load a CLI summary")
	}

	opts := e.defaults
	opts.Configs = "B"
	ui := savePreview(t, opts.Out, opts)
	if _, _, _, s := offline.Status(); s == nil || s.PlanID != ui.PlanID {
		t.Fatal("latest dashboard was not selected")
	}
	// Corrupt data is never exposed. A valid older report remains available.
	if err := os.WriteFile(filepath.Join(e.dir, "summary.json"), []byte("sensitive-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, msg, s := offline.Status(); strings.Contains(msg, "sensitive-bytes") || s == nil || s.PlanID != ui.PlanID {
		t.Fatal("corrupt report handling")
	}

	// A different matrix must not display an earlier report as current.
	started, release := make(chan bench.Options, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		started <- o
		select {
		case <-release:
		case <-ctx.Done():
		}
		return bench.Summary{}, errors.New("sensitive-bytes")
	}
	if err := e.Start("D", "dev", 2); err != nil {
		t.Fatal(err)
	}
	select {
	case opts = <-started:
		if opts.RetryFailed {
			t.Fatal("attempted to reuse checkpoint from different matrix")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not start")
	}
	if _, running, _, s := e.Status(); !running || s != nil {
		t.Fatal("old results displayed as current")
	}
	if _, _, _, s := offline.Status(); s == nil || s.PlanID != ui.PlanID {
		t.Fatal("previous report was lost")
	}
	active := savePreview(t, opts.Out, opts)
	if _, running, _, s := e.Status(); !running || s == nil || s.PlanID != active.PlanID {
		t.Fatal("new snapshot not observed during active run")
	}
	unblock()
	evaluationDone(t, e)
	if _, running, msg, s := e.Status(); running || strings.Contains(msg, "sensitive-bytes") || s == nil || s.PlanID != active.PlanID {
		t.Fatal("failure leaked a diagnostic or lost the latest snapshot")
	}
	reopened := NewEvaluator(filepath.Dir(e.dir), "", review.Config{}, false)
	defer reopened.Close()
	if _, _, _, s := reopened.Status(); s == nil || s.PlanID != active.PlanID {
		t.Fatal("snapshot not available on restart")
	}
}

func TestEvaluatorStorageSymlinks(t *testing.T) {
	for _, child := range []bool{false, true} {
		e := evaluationFixture(t)
		other := t.TempDir()
		savePreview(t, other, e.defaults)
		link := e.dir
		if child {
			link = e.defaults.Out
			if err := os.MkdirAll(e.dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(other, link); err != nil {
			t.Skip("symlinks unavailable")
		}
		if _, _, _, s := e.Status(); s != nil {
			t.Fatal("followed a symlink while loading status")
		}
		if err := e.Start("A", "dev", 2); err != nil {
			t.Fatal(err)
		}
		evaluationDone(t, e)
		if _, err := os.Stat(filepath.Join(other, "summary.json")); err != nil {
			t.Fatal("followed a symlink during rotation")
		}
	}
}

func TestEvaluationResumeIdentity(t *testing.T) {
	e := evaluationFixture(t)
	old, err := bench.Preview(e.defaults)
	if err != nil {
		t.Fatal(err)
	}
	if resumeEvaluation(old, old.PlanID, false) || !resumeEvaluation(old, old.PlanID, true) {
		t.Fatal("a durable checkpoint is required for resume")
	}
	for _, change := range []func(*bench.Options){
		func(o *bench.Options) { o.Configs = "A,B,C,D" },
		func(o *bench.Options) { o.BudgetUSD++ },
		func(o *bench.Options) { o.Timeout += time.Minute },
		func(o *bench.Options) { o.Image = "example:2" },
		func(o *bench.Options) {
			path := filepath.Join(o.Corpus, "short", "head", "word.go")
			if err := os.WriteFile(path, []byte("package word\nconst Label = \"two\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		opts := e.defaults
		change(&opts)
		preview, err := bench.Preview(opts)
		if err != nil {
			t.Fatal(err)
		}
		if resumeEvaluation(old, preview.PlanID, true) {
			t.Fatal("changed matrix reused old results")
		}
	}
}

func TestEvaluatorCorruptCheckpoint(t *testing.T) {
	e := evaluationFixture(t)
	if err := os.MkdirAll(e.defaults.Out, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(e.defaults.Out, "results.json")
	const corrupt = "invalid-checkpoint-private-data"
	if err := os.WriteFile(file, []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.Start("A", "dev", 2); err != nil {
		t.Fatal(err)
	}
	evaluationDone(t, e)
	if _, running, msg, s := e.Status(); running || s != nil || msg == "" || strings.Contains(msg, corrupt) {
		t.Fatal("unsafe recovery from corrupt checkpoint")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != corrupt {
		t.Fatal("corrupt checkpoint was overwritten")
	}
}

func TestEvaluatorFileOnlyRuntime(t *testing.T) {
	fixture := evaluationFixture(t)
	config := review.Config{Sleipnir: "sleipnir", Work: t.TempDir(), FileOnly: true, Image: "golang:1.26.10-bookworm"}
	worker := NewEvaluator(t.TempDir(), fixture.defaults.Corpus, config, true)
	defer worker.Close()
	called := make(chan bench.Options, 1)
	worker.run = func(_ context.Context, o bench.Options) (bench.Summary, error) {
		called <- o
		return bench.Summary{}, errors.New("synthetic stop before model execution")
	}
	if err := worker.Start("A,B,C,D,E", "dev", 2); err != nil {
		t.Fatal(err)
	}
	evaluationDone(t, worker)
	select {
	case o := <-called:
		if !o.FileOnly || o.Image != "" || o.Configs != "A,B,C,D,E" {
			t.Fatal("file-only runner inherited a Docker setting or changed selection")
		}
	default:
		t.Fatal("file-only matrix did not reach the runner")
	}
	config.FileOnly = false
	docker := NewEvaluator(t.TempDir(), fixture.defaults.Corpus, config, true)
	defer docker.Close()
	if docker.defaults.FileOnly || docker.defaults.Image != config.Image {
		t.Fatal("ordinary evaluation lost its selected image")
	}
}
