package bench

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestSchedulerRedactionResumeAndReport(t *testing.T) {
	o := testOptions(t)
	o.Parallel = 3
	root := testRoot(t, o.Out)
	a := newTestArchive(t, o)
	var calls atomic.Int32
	run := func(_ context.Context, _ Options, t task, _ fixture) attempt {
		calls.Add(1)
		return goodAttempt(t)
	}
	var progress bytes.Buffer
	if err := a.schedule(t.Context(), root, a.pending(false), o, nil, &progress, run); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 8 || len(a.pending(true)) != 0 {
		t.Fatal("lost or repeated trials")
	}
	for _, name := range []string{"results.json", "summary.json", "report.md"} {
		info, err := root.Stat(name)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s needs private permissions", name)
		}
		b, err := root.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{"pending cards", "Collect wall labels", "shareable labels", "chatgpt.json", "SLEIPNIR_HOME", o.Work} {
			if bytes.Contains(b, []byte(leak)) {
				t.Fatalf("unexpected content in %s", name)
			}
		}
	}
	s, err := ReadSummary(filepath.Join(o.Out, "summary.json"))
	if err != nil || s.Completed != 8 || len(s.Configs) != 2 || s.Configs[0].WorkerMin != 8 {
		t.Fatalf("summary %+v err %v", s, err)
	}
	o.Live = true
	o.Binary = "unused-binary"
	s, err = Run(t.Context(), o, nil)
	if err != nil || s.Completed != 8 {
		t.Fatalf("resuming completed trials should not launch or require credentials: %v", err)
	}
	o.Timeout += time.Second
	if _, err = Run(t.Context(), o, nil); err == nil || !strings.Contains(err.Error(), "matrix changed") {
		t.Fatalf("unexpected matrix reuse: %v", err)
	}
	o.Live = false
	o.Report = true
	o.Corpus = "does-not-exist"
	if err := root.Remove("summary.json"); err != nil {
		t.Fatal(err)
	}
	if _, err = Run(t.Context(), o, nil); err != nil {
		t.Fatalf("offline reporting required external input: %v", err)
	}
	if _, err = ReadSummary(filepath.Join(o.Out, "summary.json")); err != nil {
		t.Fatal(err)
	}
}

func TestFailureStopRetryAndCostAccounting(t *testing.T) {
	o := testOptions(t)
	o.StopAfterFailures = 2
	root := testRoot(t, o.Out)
	a := newTestArchive(t, o)
	fail := func(_ context.Context, _ Options, t task, _ fixture) attempt {
		x := goodAttempt(t)
		x.Failure = "workers"
		x.Workers = 1
		x.score = score{}
		return x
	}
	if err := a.schedule(t.Context(), root, a.pending(false), o, nil, io.Discard, fail); err == nil {
		t.Fatal("missing failure break")
	}
	read, err := loadArchive(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.pending(false)) != 6 || len(read.pending(true)) != 8 {
		t.Fatal("wrong remaining attempts")
	}
	o.Report = true
	s, err := Run(t.Context(), o, nil)
	if err == nil || s.Failed != 2 || s.Completed != 0 || s.Planned != 8 || s.Configs[0].ControlCases != 0 || s.Configs[0].Precision != nil {
		t.Fatal("failures cannot be counted as clean or complete")
	}
	retry := func(_ context.Context, _ Options, t task, _ fixture) attempt { return goodAttempt(t) }
	if err := read.schedule(t.Context(), root, read.pending(true), o, nil, io.Discard, retry); err != nil {
		t.Fatal(err)
	}
	s, err = Run(t.Context(), o, nil)
	if err != nil || s.Failed != 0 || s.Completed != 8 || s.Retries != 2 {
		t.Fatal("retry failed", err)
	}
	for _, m := range s.Configs {
		if m.Attempts != 5 || m.ListUSD != 1.25 || m.Failures["workers"] != 1 || m.Completed != 4 {
			t.Fatal("prior failed attempt lost from cost accounting")
		}
	}
}

func TestCancellationAndRetryLimit(t *testing.T) {
	o := testOptions(t)
	o.Limit = 2
	root := testRoot(t, o.Out)
	a := newTestArchive(t, o)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	run := func(ctx context.Context, _ Options, t task, _ fixture) attempt {
		cancel()
		<-ctx.Done()
		return attempt{StartedAt: time.Now().UTC(), Failure: "interrupted"}
	}
	if err := a.schedule(ctx, root, a.pending(false), o, nil, io.Discard, run); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	if len(a.Trials) != 1 {
		t.Fatal("started more trials after cancellation")
	}
	for key, rows := range a.Trials {
		a.Trials[key] = []attempt{rows[0], rows[0], rows[0]}
	}
	if len(a.pending(true)) != 3 {
		t.Fatal("attempt limit ignored")
	}
}

func TestCheckpointRejectsForgedCounters(t *testing.T) {
	o := testOptions(t)
	o.Configs = "B"
	o.Limit = 1
	for name, edit := range map[string]func(*attempt){
		"fewer responders":   func(a *attempt) { a.Workers = 7 },
		"route":              func(a *attempt) { a.Plan = false },
		"bad usage":          func(a *attempt) { a.UsageKnown = false },
		"inconsistent total": func(a *attempt) { a.TruePositives = 3 },
		"failed with score":  func(a *attempt) { a.Failure = "timeout" },
		"free text":          func(a *attempt) { a.score = score{}; a.Failure = "raw provider content" },
		"negative latency":   func(a *attempt) { a.Seconds = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			a := newTestArchive(t, o)
			task := a.Plan.tasks()[0]
			x := goodAttempt(task)
			edit(&x)
			a.Trials[task.key()] = []attempt{x}
			if a.validate() == nil {
				t.Fatal("bad checkpoint accepted")
			}
		})
	}
}

func TestOutputLockAndMalformedSummary(t *testing.T) {
	o := testOptions(t)
	root := testRoot(t, o.Out)
	lock, err := lockDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if second, err := lockDirectory(root); err == nil {
		second.Close()
		t.Fatal("second runner acquired lock")
	}
	s, err := Preview(o)
	if err != nil {
		t.Fatal(err)
	}
	id, err := PlanID(o)
	if err != nil || s.PlanID != id || s.Planned != 8 || s.Completed+s.Failed != 0 || s.Configs[0].F1 != nil {
		t.Fatal("preview does not match plan")
	}
	if err := saveJSON(root, "summary.json", s); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSummary(filepath.Join(o.Out, "summary.json")); err != nil {
		t.Fatal(err)
	}
	s.Completed++
	if err := saveJSON(root, "summary.json", s); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSummary(filepath.Join(o.Out, "summary.json")); err == nil {
		t.Fatal("inconsistent summary accepted")
	}
	if err := os.Symlink("summary.json", filepath.Join(o.Out, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSummary(filepath.Join(o.Out, "linked")); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestValidationDoesNotCreateRun(t *testing.T) {
	o := testOptions(t)
	o.Binary = "an-intentionally-missing-binary"
	o.Out = filepath.Join(o.Out, "untouched")
	o.Limit = 2
	var progress bytes.Buffer
	s, err := Run(t.Context(), o, &progress)
	if err != nil || s.Completed != 0 || !strings.Contains(progress.String(), "Validation only") {
		t.Fatal(progress.String(), err)
	}
	if _, err := os.Stat(o.Out); !os.IsNotExist(err) {
		t.Fatal("validation wrote results")
	}
	entries, err := os.ReadDir(o.Work)
	if err != nil || len(entries) != 0 {
		t.Fatal("temporary checkout leaked")
	}
}

func TestParallelProgressDistinguishesRunningFromInterrupted(t *testing.T) {
	o := testOptions(t)
	a := newTestArchive(t, o)
	active := map[string]bool{}
	for i, task := range a.Plan.tasks() {
		switch i {
		case 0:
			a.Trials[task.key()] = []attempt{goodAttempt(task)}
		case 1, 2:
			a.Trials[task.key()] = []attempt{{StartedAt: time.Now().UTC(), Failure: "interrupted"}}
			active[task.key()] = true
		}
	}
	live := a.settled(active)
	if err := live.validate(); err != nil {
		t.Fatal(err)
	}
	if s := live.summarize(time.Now()); s.Failed != 0 || s.Completed != 1 || s.Planned != 8 {
		t.Fatal("inflight attempt appeared failed")
	}
	if s := a.summarize(time.Now()); s.Failed != 2 {
		t.Fatal("restart lost durable reservations")
	}
}

func TestReadSummaryChecksArithmetic(t *testing.T) {
	o := testOptions(t)
	a := newTestArchive(t, o)
	for _, task := range a.Plan.tasks() {
		a.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	root := testRoot(t, o.Out)
	for name, edit := range map[string]func(*Summary){
		"wrong ratio":           func(s *Summary) { *s.Configs[0].Precision = .2 },
		"negative cost":         func(s *Summary) { s.Configs[0].CostUSD = -1 },
		"bad failure":           func(s *Summary) { s.Configs[0].Failures["raw provider message"] = 1 },
		"unknown language":      func(s *Summary) { s.Breakdown[0].Language = "unknown" },
		"repeated arm":          func(s *Summary) { s.Configs[1] = s.Configs[0] },
		"misleading comparison": func(s *Summary) { s.Comparisons[0].Losses++ },
		"missing upper bound":   func(s *Summary) { s.Comparisons[0].High95 = nil },
		"missing p95":           func(s *Summary) { s.Configs[0].P95Seconds = nil },
	} {
		t.Run(name, func(t *testing.T) {
			s := a.summarize(time.Now())
			edit(&s)
			if err := saveJSON(root, "summary.json", s); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadSummary(filepath.Join(o.Out, "summary.json")); err == nil {
				t.Fatal("inconsistent summary accepted")
			}
		})
	}
}

func TestOrphanReportProtected(t *testing.T) {
	o := testOptions(t)
	o.Live = true
	o.Limit = 1
	path := filepath.Join(o.Out, "report.md")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), o, nil); err == nil || !strings.Contains(err.Error(), "existing report") {
		t.Fatalf("orphan report should be protected: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "existing" {
		t.Fatal("overwrote existing report")
	}
}
