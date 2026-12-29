package console

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/review"
)

var (
	ErrEvaluationDisabled = errors.New("live evaluations are unavailable")
	ErrEvaluationRunning  = errors.New("an evaluation is already running")
	ErrEvaluationOptions  = errors.New("choose unique configurations A–H, a supported corpus and split, and a case count offered for that corpus. Evidence-only runs require file-only workers")
)

// Evaluator owns one serial matrix. Only a caller with live readiness can
// launch jobs. An offline console can still read previously saved measurements.
type Evaluator struct {
	dir      string
	defaults bench.Options
	run      func(context.Context, bench.Options) (bench.Summary, error)

	mu sync.Mutex
	evaluationReadiness
	closed   bool
	paused   bool
	changing bool
	previews evaluationPreviews
	active   *evaluation
	message  string
	// Dashboard reads and archive rotation share a separate lock so they
	// cannot delay cancellation of a running model.
	historyMu    sync.Mutex
	historyCache [historyLimit]*historyEntry
}

type evaluationReadiness struct {
	available bool
	plannable bool
	bundles   []evaluationBundle
}

type evaluationSnapshot struct {
	evaluationReadiness
	running, preparing bool
	message            string
}

type evaluation struct {
	cancel   context.CancelFunc
	done     chan struct{}
	label    string
	stopping bool
	prepared bool
	approval *evaluationApproval
}

func NewEvaluator(stateDir, corpus string, cfg review.Config, available bool) *Evaluator {
	o := bench.Defaults()
	o.Live = true
	// A comparison is a plan. Each submission authorizes a small part of
	// that plan, even for a client that predates the batch selector.
	o.MaxNewTrials = 1
	o.Corpus, o.Work, o.ChatGPTFile, o.Image = corpus, cfg.Work, cfg.ChatGPTFile, cfg.Image
	o.FileOnly = cfg.FileOnly
	if o.FileOnly {
		// The confined launcher has no container image. In particular,
		// do not carry the Docker default into the benchmark plan.
		o.Image = ""
	}
	if cfg.Sleipnir != "" {
		o.Binary = cfg.Sleipnir
	}
	if cfg.Budget > 0 {
		o.BudgetUSD = min(o.BudgetUSD, cfg.Budget)
	}
	if cfg.Timeout > 0 {
		o.Timeout = min(o.Timeout, cfg.Timeout)
	}
	dir := ""
	if stateDir != "" {
		dir = filepath.Join(stateDir, "bench")
		o.Out = filepath.Join(dir, "console")
	}
	e := &Evaluator{
		dir: dir, defaults: o,
		run: func(ctx context.Context, opts bench.Options) (bench.Summary, error) {
			return bench.Run(ctx, opts, nil)
		},
	}
	e.evaluationReadiness = e.checkReadiness(available)
	return e
}

// Inspect configured fixtures outside the service and evaluator locks.
// A login installed after startup can enable the same packaged corpora.
func (e *Evaluator) checkReadiness(ready bool) evaluationReadiness {
	corpus := e.defaults.Corpus
	if e.dir == "" || strings.TrimSpace(corpus) == "" {
		return evaluationReadiness{}
	}
	if info, err := os.Stat(corpus); err != nil || !info.IsDir() {
		return evaluationReadiness{}
	}
	return evaluationReadiness{available: ready, plannable: true, bundles: evaluationBundles(corpus, "/usr/share/argus")}
}

func (e *Evaluator) applyReadiness(ready evaluationReadiness) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.evaluationReadiness = ready
	e.previews.clear()
	if !e.available {
		e.cancelLocked()
	}
}

// The provider and evaluator flags are captured together under Service.mu.
// Disk reads for history and reports happen after releasing both locks.
func (e *Evaluator) snapshot() evaluationSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	ready := e.evaluationReadiness
	ready.available = ready.available && !e.paused && !e.changing
	ready.plannable = ready.plannable && !e.closed
	return evaluationSnapshot{
		evaluationReadiness: ready, running: e.active != nil,
		preparing: e.active != nil && !e.active.prepared, message: e.message,
	}
}

func evaluationDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("unavailable evaluation directory")
	}
	return nil
}

// Status returns only validated reports. Each poll reads the latest atomic
// snapshot, so no progress goroutine or copy of a model response is needed.
func (e *Evaluator) Status() (available, running bool, message string, summary *bench.Summary) {
	return e.status(e.snapshot())
}

func (e *Evaluator) status(v evaluationSnapshot) (available, running bool, message string, summary *bench.Summary) {
	available, running, message = v.available, v.running, v.message
	if v.preparing || e.dir == "" {
		return
	}

	if err := evaluationDirectory(e.dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return available, running, "Benchmark storage is unavailable.", nil
	}
	var paths []string
	if err := evaluationDirectory(e.defaults.Out); err == nil {
		paths = append(paths, filepath.Join(e.defaults.Out, "summary.json"))
	} else if !errors.Is(err, os.ErrNotExist) && message == "" {
		message = "Benchmark storage is unavailable."
	}
	if !running {
		// The top-level file may be supplied by the CLI on a read-only
		// deployment. Never overwrite it with console results.
		paths = append(paths, filepath.Join(e.dir, "summary.json"), filepath.Join(e.dir, "console-previous.json"))
	}
	for _, path := range paths {
		s, err := bench.ReadSummary(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && message == "" {
				message = "A saved evaluation could not be verified."
			}
			continue
		}
		if summary == nil || s.GeneratedAt.After(summary.GeneratedAt) {
			summary = &s
		}
	}
	if message == "" {
		switch {
		case summary != nil && summary.Completed != summary.Planned:
			message = "Saved results are incomplete."
		case !available:
			message = "Live evaluations are unavailable."
		}
	}
	return
}

// Only server-selected paths are permitted. Called with e.mu held.
func (e *Evaluator) selectionLocked(configs, split string, limit int, corpus string, restricted bool, maxNewTrials int) (bench.Options, error) {
	if corpus == "" {
		corpus = "fixtures"
	}
	if maxNewTrials < 1 || maxNewTrials > 128 || len(configs) > 32 || !validCorpusSelection(corpus, split, limit) || restricted && !e.defaults.FileOnly {
		return bench.Options{}, ErrEvaluationOptions
	}
	ids := strings.Split(configs, ",")
	allowed := bench.ConfigIDs()
	for i := range ids {
		id := strings.TrimSpace(ids[i])
		if !slices.Contains(allowed, id) || slices.Contains(ids[:i], id) {
			return bench.Options{}, ErrEvaluationOptions
		}
		ids[i] = id
	}
	o := e.defaults
	o.Configs, o.Split, o.Limit = strings.Join(ids, ","), split, limit
	o.Restricted = restricted
	o.MaxNewTrials = maxNewTrials

	if !e.plannable || e.closed {
		return bench.Options{}, ErrEvaluationDisabled
	}
	o.Corpus = e.corpusPath(corpus)
	if o.Corpus == "" {
		return bench.Options{}, ErrEvaluationDisabled
	}
	return o, nil
}

func (e *Evaluator) launchLocked(o bench.Options, corpus string, approval *evaluationApproval) error {
	if !e.available || e.paused || e.changing || e.closed {
		return ErrEvaluationDisabled
	}
	if e.active != nil {
		return ErrEvaluationRunning
	}
	e.previews.clear()
	if corpus == "" {
		corpus = "fixtures"
	}
	runtime := "Docker"
	if o.Restricted {
		runtime = bench.EvidenceOnlyRuntime
	} else if o.FileOnly {
		runtime = bench.FileOnlyRuntime
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.WallTimeout)
	job := &evaluation{cancel: cancel, done: make(chan struct{}), label: fmt.Sprintf("%s (%s)", corpus, runtime), approval: approval}
	e.active = job
	e.message = "Validating cases for " + job.label + "."
	go e.evaluate(ctx, job, o)
	return nil
}

func (e *Evaluator) evaluate(ctx context.Context, job *evaluation, o bench.Options) {
	message := "Evaluation could not start. Check the fixtures and benchmark storage."
	defer func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		switch ctx.Err() {
		case context.Canceled:
			message = "Evaluation canceled."
		case context.DeadlineExceeded:
			message = "Evaluation reached the time limit."
		}
		job.cancel()
		e.active = nil
		e.message = message
		close(job.done)
	}()
	if ctx.Err() != nil {
		return
	}
	preview, err := bench.Preview(o)
	if err != nil || ctx.Err() != nil {
		return
	}
	if os.MkdirAll(e.dir, 0o700) != nil || evaluationDirectory(e.dir) != nil {
		return
	}
	// Serialize rotation across service restarts and concurrent processes.
	// bench.Run also protects its own output directory for the entire trial.
	lock, err := os.Open(e.dir)
	if err != nil {
		return
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		message = "Benchmark storage is in use."
		return
	}
	if job.approval != nil {
		if err := e.confirmCheckpoint(&o, job.approval); err != nil || o.ExpectedPlanID != preview.PlanID {
			message = "The saved plan changed. Preview the batch again before starting any trials."
			return
		}
	}
	if err := e.prepare(ctx, &o, preview.PlanID); err != nil {
		message = "Evaluation could not start. Check the saved report, checkpoint and history storage."
		return
	}
	if ctx.Err() != nil {
		return
	}
	e.mu.Lock()
	if job.stopping {
		e.mu.Unlock()
		return
	}
	job.prepared = true
	e.message = fmt.Sprintf("Running %s on the %s split of %s. New attempt limit %d · %d trials planned.",
		o.Configs, o.Split, job.label, min(o.MaxNewTrials, preview.Planned), preview.Planned)
	e.mu.Unlock()

	s, err := e.run(ctx, o)
	switch {
	case s.Planned == 0 || s.PlanID != preview.PlanID:
		message = "No new results. Check the reviewer runtime and credentials."
	case errors.Is(err, bench.ErrBatchLimit):
		message = fmt.Sprintf("Batch stopped at your limit. %d of %d trials completed, %d failed. Submit the same selection to continue.",
			s.Completed, s.Planned, s.Failed)
	case err != nil || s.Completed != s.Planned || s.Failed > 0:
		message = fmt.Sprintf("Evaluation incomplete. %d of %d trials completed, %d failed.", s.Completed, s.Planned, s.Failed)
	default:
		message = fmt.Sprintf("Evaluation complete. All %d trials finished.", s.Planned)
	}
}

// Only the UI's fixed output directory is reused. The matrix identity includes
// both snapshots, labels, reviewer version, timeouts and the selected arms.
func (e *Evaluator) prepare(ctx context.Context, o *bench.Options, plan string) error {
	err := evaluationDirectory(o.Out)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Join(o.Out, "results.json"))
	checkpoint := err == nil
	if checkpoint && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("invalid benchmark checkpoint")
	}
	path := filepath.Join(o.Out, "summary.json")
	s, err := bench.ReadSummary(path)
	if errors.Is(err, os.ErrNotExist) {
		if !checkpoint {
			return nil
		}
		// Recover an interrupted first trial from the durable checkpoint.
		// Report mode loads existing counters only and never starts a reviewer.
		read := *o
		read.Live, read.Report = false, true
		_, _ = bench.Run(ctx, read, nil)
		s, err = bench.ReadSummary(path)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Preserve both the last pre-history report and the current observation
	// before overwriting either. A resume can update the current report too.
	previous := filepath.Join(e.dir, "console-previous.json")
	resume := resumeEvaluation(s, plan, checkpoint)
	if o.ExpectedPlanID != "" {
		// A reviewed rollover is explicit, including a repeat after every
		// remaining failed trial has exhausted its retries.
		resume = o.ExpectedCheckpointID != ""
		if resume && (!checkpoint || s.PlanID != plan) {
			return errors.New("saved benchmark changed")
		}
	}
	if !resume {
		old, err := bench.ReadSummary(previous)
		if err == nil {
			_, err = e.retain(ctx, old, "archive")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if _, err := e.retain(ctx, s, "archive"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if resume {
		o.RetryFailed = true
		return nil
	}
	// Keep one previous report and its underlying counters in case a new
	// matrix fails before its first result. Leave unrelated files alone.
	if err := os.Rename(path, previous); err != nil {
		return err
	}
	for _, name := range []string{"results.json", "report.md"} {
		prev := filepath.Join(e.dir, "console-previous-"+name)
		if err := os.Rename(filepath.Join(o.Out, name), prev); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// A report alone cannot resume work. The scheduler needs its checkpoint to
// skip completed trials, track retries and retain their original costs.
func resumeEvaluation(previous bench.Summary, plan string, checkpoint bool) bool {
	return checkpoint && previous.PlanID == plan && previous.Completed < previous.Planned
}

// Cancel requests shutdown without admitting another matrix until the runner
// has drained its workers and written the last checkpoint.
func (e *Evaluator) Cancel() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cancelLocked()
}

func (e *Evaluator) cancelLocked() bool {
	if e.active == nil || e.active.stopping {
		return false
	}
	e.active.stopping = true
	e.message = "Stopping the evaluation for " + e.active.label + "."
	e.active.cancel()
	return true
}

// Close prevents new work, cancels any active job and waits for cleanup.
func (e *Evaluator) Close() {
	e.mu.Lock()
	e.closed = true
	e.previews.clear()
	e.available = false
	job := e.active
	e.mu.Unlock()
	if job != nil {
		e.Cancel()
		<-job.done
	}
}
