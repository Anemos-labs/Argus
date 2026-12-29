package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// This synthetic matrix is deliberately independent of any on-disk corpus.
func cadenceMatrix(t *testing.T, o Options) archive {
	t.Helper()
	p, err := o.matrix([]fixture{
		{ID: "one", Pair: "pair", Suite: "correctness", Split: "dev", Language: "python", digest: digest("one"), Expected: []expectation{testLabel("example")}},
		{ID: "two", Pair: "pair", Suite: "correctness", Split: "dev", Language: "python", digest: digest("two")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return archive{Plan: p, Trials: map[string][]attempt{}}
}

func cadenceSuccess(_ context.Context, _ Options, job task, _ fixture) attempt {
	return goodAttempt(job)
}

func cadenceFailure(job task) attempt {
	x := goodAttempt(job)
	x.Failure = "timeout"
	x.score = score{}
	return x
}

func TestBatchLimitIdentityAndBoundaries(t *testing.T) {
	o := Defaults()
	if o.MaxNewTrials != 0 {
		t.Fatal("default cap changed")
	}
	o.Configs, o.Parallel, o.Repeat = "E,H", 3, 2
	id := digest(cadenceMatrix(t, o).Plan)
	o.MaxNewTrials = -1
	if err := o.validate(); err == nil || !strings.Contains(err.Error(), "max-new-trials") {
		t.Fatal("negative cap accepted", err)
	}
	for _, limit := range []int{0, 1, 2, 3, 5, 7, 8, math.MaxInt} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			o := o
			o.Out, o.MaxNewTrials = t.TempDir(), limit
			if err := o.validate(); err != nil {
				t.Fatal(err)
			}
			root := testRoot(t, o.Out)
			a := cadenceMatrix(t, o)
			todo := a.pending(false)
			want := 8
			if limit > 0 && limit < want {
				want = limit
			}
			var progress bytes.Buffer
			err := a.schedule(t.Context(), root, todo, o, nil, &progress, cadenceSuccess)
			if want < 8 {
				if !errors.Is(err, ErrBatchLimit) || !strings.Contains(progress.String(), fmt.Sprintf("Deferred %d eligible", 8-want)) {
					t.Fatal("missing batch stop", err, progress.String())
				}
			} else if err != nil || strings.Contains(progress.String(), "Deferred") {
				t.Fatal("exact fit or uncapped was stopped", err)
			}
			read, err := loadArchive(root)
			if err != nil || digest(read.Plan) != id || len(read.Trials) != want {
				t.Fatal("changed plan or incorrect admission count", err, len(read.Trials))
			}
			for i, job := range todo {
				_, ok := read.completed(job)
				if ok != (i < want) {
					t.Fatal("unexpected queue order", i)
				}
			}
			s, err := ReadSummary(filepath.Join(o.Out, "summary.json"))
			if err != nil || s.Completed != want || s.Failed != 0 || s.Planned != len(todo) || s.PlanID != id || (o.Gate.Check(s) == nil) != (want == 8) {
				t.Fatal("unexpected report or coverage gate", err, s.Completed, s.Failed)
			}
		})
	}
}

func TestBatchResumeAndRetry(t *testing.T) {
	o := Defaults()
	o.Configs, o.Parallel, o.Out = "E,H", 3, t.TempDir()
	root := testRoot(t, o.Out)
	a := cadenceMatrix(t, o)
	jobs := a.pending(false)
	// Fail the first admitted attempt. It cannot be retried automatically
	// during this same invocation, even when the retry option is enabled.
	o.MaxNewTrials = 2
	failFirst := func(_ context.Context, _ Options, job task, _ fixture) attempt {
		if job.key() == jobs[0].key() {
			return cadenceFailure(job)
		}
		return goodAttempt(job)
	}
	if err := a.schedule(t.Context(), root, a.pending(true), o, nil, io.Discard, failFirst); !errors.Is(err, ErrBatchLimit) {
		t.Fatal(err)
	}
	read := func() archive {
		t.Helper()
		current, err := loadArchive(root)
		if err != nil {
			t.Fatal(err)
		}
		return current
	}
	a = read()
	if len(a.pending(false)) != 2 || len(a.pending(true)) != 3 || len(a.Trials[jobs[0].key()]) != 1 {
		t.Fatal("failed attempt retried implicitly or successful attempt still pending")
	}
	// Change the batch size on resume. Only the failed job fits.
	o.MaxNewTrials = 1
	if err := a.schedule(t.Context(), root, a.pending(true), o, nil, io.Discard, cadenceSuccess); !errors.Is(err, ErrBatchLimit) {
		t.Fatal(err)
	}
	a = read()
	s := a.summarize(time.Now())
	if s.Completed != 2 || s.Retries != 1 || s.Failed != 0 || len(a.pending(true)) != 2 || len(a.Trials[jobs[0].key()]) != 2 {
		t.Fatal("retry did not consume exactly one admission")
	}
	o.MaxNewTrials = 2
	if err := a.schedule(t.Context(), root, a.pending(true), o, nil, io.Discard, cadenceSuccess); err != nil {
		t.Fatal(err)
	}
	o.Report = true
	s, err := Run(t.Context(), o, nil)
	if err != nil || s.Completed != 4 || s.Retries != 1 || s.Failed != 0 || s.Configs[0].Failures["timeout"] != 1 ||
		s.Configs[0].Attempts+s.Configs[1].Attempts != 5 || s.Configs[0].ListUSD+s.Configs[1].ListUSD != 1.25 {
		t.Fatal("wrong totals after resume", err, s.Completed, s.Retries)
	}
}

func TestBatchExcludedFailuresAreNotDeferred(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprint(retry), func(t *testing.T) {
			o := Defaults()
			o.Configs, o.MaxNewTrials, o.Out = "B", 1, t.TempDir()
			root := testRoot(t, o.Out)
			a := cadenceMatrix(t, o)
			job := a.pending(false)[0]
			n := 1
			if retry {
				n = maxAttempts
			}
			for range n {
				a.Trials[job.key()] = append(a.Trials[job.key()], cadenceFailure(job))
			}
			if err := a.schedule(t.Context(), root, a.pending(retry), o, nil, io.Discard, cadenceSuccess); err != nil {
				t.Fatal("ineligible retry counted as deferred", err)
			}
			o.Report = true
			s, err := Run(t.Context(), o, nil)
			if err == nil || errors.Is(err, ErrBatchLimit) || s.Completed != 1 || s.Failed != 1 || s.Retries != n-1 {
				t.Fatal("incomplete matrix escaped coverage gate", err)
			}
		})
	}
}

func TestBatchParallelDrain(t *testing.T) {
	o := Defaults()
	o.Configs, o.MaxNewTrials, o.Parallel, o.Out = "E,H", 3, 2, t.TempDir()
	root := testRoot(t, o.Out)
	a := cadenceMatrix(t, o)
	jobs := a.pending(false)
	// Channel handshakes determine execution order. Allow ample time for
	// checkpoint fsyncs under parallel builds and the race detector.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	finished := make(chan struct{})
	defer func() {
		cancel()
		<-finished
	}()
	started := make(chan string, len(jobs))
	release := map[string]chan struct{}{}
	for _, job := range jobs {
		release[job.key()] = make(chan struct{})
	}
	run := func(ctx context.Context, _ Options, job task, _ fixture) attempt {
		started <- job.key()
		select {
		case <-release[job.key()]:
			return goodAttempt(job)
		case <-ctx.Done():
			return cadenceFailure(job)
		}
	}
	done := make(chan error, 1)
	go func() {
		defer close(finished)
		done <- a.schedule(ctx, root, jobs, o, nil, io.Discard, run)
	}()
	next := func() string {
		t.Helper()
		select {
		case k := <-started:
			return k
		case err := <-done:
			t.Fatal("returned before drain", err)
		case <-ctx.Done():
			t.Fatal("admission timed out")
		}
		return ""
	}
	first, second := next(), next()
	if first == second || release[first] == nil || release[second] == nil {
		t.Fatal("duplicate or unknown admission")
	}
	// Let the second callback finish first. While two others are active,
	// inspect the durable reservations and the settled-only report.
	close(release[second])
	third := next()
	if third != jobs[2].key() {
		t.Fatal("expected third eligible job")
	}
	pending, err := loadArchive(root)
	if err != nil || len(pending.Trials) != 3 || pending.Trials[first][0].Failure != "interrupted" || pending.Trials[third][0].Failure != "interrupted" {
		t.Fatal("admission checkpoint", err)
	}
	s, err := ReadSummary(filepath.Join(o.Out, "summary.json"))
	if err != nil || s.Completed != 1 || s.Failed != 0 {
		t.Fatal("active attempts entered report", err)
	}
	close(release[third])
	close(release[first])
	select {
	case err := <-done:
		if !errors.Is(err, ErrBatchLimit) || len(started) != 0 {
			t.Fatal("over-admission or wrong stopping condition", err)
		}
	case <-ctx.Done():
		t.Fatal("drain timed out")
	}
	s, err = ReadSummary(filepath.Join(o.Out, "summary.json"))
	if err != nil || s.Completed != 3 || s.Failed != 0 {
		t.Fatal("admitted jobs were lost", err)
	}
}

type cadenceCancelWriter struct{ cancel context.CancelFunc }

func (w cadenceCancelWriter) Write(p []byte) (int, error) {
	w.cancel()
	return len(p), nil
}

func TestBatchStopPrecedence(t *testing.T) {
	for _, mode := range []string{"before", "during-admission", "during-attempt", "failure-limit", "reservation", "retry-reservation", "report"} {
		t.Run(mode, func(t *testing.T) {
			o := Defaults()
			o.MaxNewTrials, o.StopAfterFailures = 1, 1
			root := testRoot(t, t.TempDir())
			a := cadenceMatrix(t, o)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			progress := io.Discard
			wantCalls := int32(1)
			switch mode {
			case "before":
				cancel()
				wantCalls = 0
			case "during-admission":
				o.Parallel, o.MaxNewTrials = 3, 3
				progress = cadenceCancelWriter{cancel}
			case "reservation", "retry-reservation":
				wantCalls = 0
				if mode == "retry-reservation" {
					job := a.pending(false)[0]
					a.Trials[job.key()] = []attempt{cadenceFailure(job)}
				}
				if err := root.Mkdir("results.json", 0700); err != nil {
					t.Fatal(err)
				}
			case "report":
				if err := root.Mkdir("report.md", 0700); err != nil {
					t.Fatal(err)
				}
			}
			oldDigest := digest(a)
			var calls atomic.Int32
			run := func(_ context.Context, _ Options, job task, _ fixture) attempt {
				calls.Add(1)
				switch mode {
				case "during-attempt":
					cancel()
					return cadenceFailure(job)
				case "failure-limit":
					return cadenceFailure(job)
				}
				return goodAttempt(job)
			}
			err := a.schedule(ctx, root, a.pending(true), o, nil, progress, run)
			if err == nil || errors.Is(err, ErrBatchLimit) || calls.Load() != wantCalls {
				t.Fatal("wrong stop or admission count", err, calls.Load())
			}
			if wantCalls == 0 && digest(a) != oldDigest {
				t.Fatal("unadmitted attempt changed archive")
			}
			switch mode {
			case "before", "during-admission", "during-attempt":
				if !errors.Is(err, context.Canceled) {
					t.Fatal("cancellation was masked", err)
				}
			case "failure-limit":
				if !strings.Contains(err.Error(), "consecutive failure limit") {
					t.Fatal("failure threshold was masked", err)
				}
			default:
				var pe *os.LinkError
				if !errors.As(err, &pe) {
					t.Fatal("storage error was masked", err)
				}
			}
		})
	}
}
