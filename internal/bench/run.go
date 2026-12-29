package bench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

// ImpactContextBytes is the common checkout map budget for arms D through H.
const ImpactContextBytes = 12288

// ErrBatchLimit means all admitted attempts settled and eligible tasks were
// deferred by MaxNewTrials. Resume the same matrix to continue.
var ErrBatchLimit = errors.New("benchmark batch limit reached with eligible reviews remaining")

func (o Options) batchSize(pending int) int {
	if o.MaxNewTrials > 0 {
		return min(pending, o.MaxNewTrials)
	}
	return pending
}

// Run validates synthetic fixtures by default. Live mode is the sole path
// that starts an external reviewer. Report mode only needs saved counters.
func Run(ctx context.Context, o Options, progress io.Writer) (Summary, error) {
	if err := o.validate(); err != nil {
		return Summary{}, err
	}
	if progress == nil {
		progress = io.Discard
	}
	ctx, cancel := context.WithTimeout(ctx, o.WallTimeout)
	defer cancel()
	var matrix plan
	cases := map[string]fixture{}
	if !o.Report {
		var selected []fixture
		var err error
		matrix, selected, err = o.prepareMatrix()
		if err != nil {
			return Summary{}, err
		}
		for _, c := range selected {
			cases[c.ID] = c
		}
		if err := validateDiffs(ctx, selected, o.Work); err != nil {
			return Summary{}, err
		}
		fmt.Fprintf(progress, "Worker runtime · %s\n", runtimeLabel(matrix.runtime()))
		fmt.Fprintf(progress, "Validated %d synthetic PRs, %d configs, %d planned reviews, corpus %.12s.\n", len(selected), len(matrix.Arms), len(matrix.tasks()), matrix.Corpus)
		if !o.Live {
			fmt.Fprintln(progress, "Validation only. No model started and no scores generated.")
			return Summary{}, nil
		}
		if err := os.MkdirAll(o.Out, 0700); err != nil {
			return Summary{}, err
		}
	}
	root, err := os.OpenRoot(o.Out)
	if err != nil {
		return Summary{}, err
	}
	defer root.Close()
	lock, err := lockDirectory(root)
	if err != nil {
		return Summary{}, err
	}
	defer lock.Close()
	var a archive
	if o.Report {
		a, err = readCounters(root)
	} else {
		a, err = o.loadDispatch(root, matrix)
	}
	if err != nil {
		return Summary{}, err
	}
	if o.Live {
		pending := a.pending(o.RetryFailed)
		if len(pending) > 0 {
			cli, err := o.preflight(ctx, harness.CheckFileOnly)
			if err != nil {
				return Summary{}, err
			}
			o.Binary = cli.Binary
			n := o.batchSize(len(pending))
			fmt.Fprintf(progress, "Starting up to %d reviews on %s at %s effort, %d in parallel.\n", n, harness.Model, harness.Effort, min(n, o.Parallel))
			if err := a.schedule(ctx, root, pending, o, cases, progress, execute); err != nil {
				return a.summarize(time.Now()), err
			}
		}
	}
	s, err := a.writeReports(root)
	if err != nil {
		return Summary{}, err
	}
	fmt.Fprintf(progress, "Completed %d of %d, failed %d, retries %d.\n", s.Completed, s.Planned, s.Failed, s.Retries)
	return s, o.Gate.Check(s)
}

// loadDispatch runs under the output lock, before preflight or reservations.
// The scheduler uses exactly the counters checked here. No second read can
// substitute a different pending queue between the check and dispatch.
func (o Options) loadDispatch(root *os.Root, matrix plan) (archive, error) {
	id := digest(matrix)
	if o.ExpectedPlanID != "" && id != o.ExpectedPlanID {
		return archive{}, errors.New("benchmark plan changed since preview")
	}
	a, err := loadArchive(root)
	if errors.Is(err, os.ErrNotExist) {
		if o.ExpectedCheckpointID != "" {
			return archive{}, errors.New("benchmark checkpoint changed since preview")
		}
		for _, name := range []string{"summary.json", "report.md"} {
			if _, statErr := root.Lstat(name); !errors.Is(statErr, os.ErrNotExist) {
				return archive{}, errors.New("existing report without a checkpoint: use a new -out directory")
			}
		}
		return archive{Plan: matrix, Trials: map[string][]attempt{}}, nil
	}
	if err != nil {
		return archive{}, err
	}
	if o.ExpectedPlanID != "" && digest(a) != o.ExpectedCheckpointID {
		return archive{}, errors.New("benchmark checkpoint changed since preview")
	}
	if id != digest(a.Plan) {
		return archive{}, errors.New("matrix changed: use a new -out directory")
	}
	return a, nil
}

// Only pending live trials enter preflight. Validate file-only support before
// touching the login or running the CLI. A failure cannot select another route.
func (o Options) preflight(ctx context.Context, checkFileOnly func(context.Context) error) (harness.Capabilities, error) {
	if o.FileOnly {
		if err := checkFileOnly(ctx); err != nil {
			return harness.Capabilities{}, err
		}
	}
	if err := harness.CheckAuth(o.ChatGPTFile); err != nil {
		return harness.Capabilities{}, err
	}
	return harness.Preflight(ctx, o.binary())
}

func (a archive) pending(retry bool) []task {
	var tasks []task
	for _, t := range a.Plan.tasks() {
		rows := a.Trials[t.key()]
		if len(rows) == 0 || retry && len(rows) < maxAttempts && rows[len(rows)-1].Failure != "" {
			tasks = append(tasks, t)
		}
	}
	return tasks
}

type trialFunc func(context.Context, Options, task, fixture) attempt

// Only the scheduler mutates the checkpoint. Reserve each attempt on disk
// before launch, so a kill or machine restart is visible as interrupted work.
// Stop launching after repeated failures, while accounting for in-flight work.
func (a archive) schedule(ctx context.Context, root *os.Root, todo []task, o Options, cases map[string]fixture, progress io.Writer, run trialFunc) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Freeze the eligible prefix before dispatch. Each task can get at most
	// one attempt in this invocation, regardless of completion order.
	batch := o.batchSize(len(todo))
	deferred := len(todo) - batch
	todo = todo[:batch]
	type done struct {
		t      task
		result attempt
	}
	events := make(chan done, o.Parallel)
	active := map[string]bool{}
	consecutive := 0
	var stop error
	for len(todo) > 0 || len(active) > 0 {
		for stop == nil && len(todo) > 0 && len(active) < o.Parallel {
			if err := ctx.Err(); err != nil {
				stop = err
				break
			}
			t := todo[0]
			todo = todo[1:]
			key := t.key()
			prior := a.Trials[key]
			a.Trials[key] = append(prior, attempt{StartedAt: time.Now().UTC(), Failure: "interrupted"})
			if err := saveJSON(root, "results.json", a); err != nil {
				if len(prior) == 0 {
					delete(a.Trials, key)
				} else {
					a.Trials[key] = prior
				}
				stop = err
				cancel()
				break
			}
			fmt.Fprintf(progress, "[%s] started\n", key)
			active[key] = true
			go func() { events <- done{t, run(ctx, o, t, cases[t.sample.ID])} }()
		}
		if len(active) == 0 {
			break
		}
		d := <-events
		if stop == nil {
			stop = ctx.Err()
		}
		delete(active, d.t.key())
		rows := a.Trials[d.t.key()]
		rows[len(rows)-1] = d.result
		if d.result.Failure == "" {
			consecutive = 0
			fmt.Fprintf(progress, "[%s] done, %d workers, TP %d FP %d FN %d, %.1fs\n", d.t.key(), d.result.Workers, d.result.TruePositives, d.result.FalsePositives, d.result.FalseNegatives, d.result.Seconds)
		} else {
			consecutive++
			reason := d.result.Failure
			if d.result.UsableWorkers != nil {
				reason += fmt.Sprintf(", %d/%d usable", *d.result.UsableWorkers, d.t.arm.Team)
			}
			fmt.Fprintf(progress, "[%s] failed (%s), %d workers, %.1fs\n", d.t.key(), reason, d.result.Workers, d.result.Seconds)
			if consecutive >= o.StopAfterFailures && stop == nil {
				stop = errors.New("consecutive failure limit reached")
			}
		}
		if err := saveJSON(root, "results.json", a); err != nil {
			stop = err
			cancel()
		}
		// Keep resumable reservations in the checkpoint but out of
		// completion and failure counts until each attempt settles.
		if _, err := a.settled(active).writeReports(root); err != nil {
			stop = err
			cancel()
		}
	}
	if stop != nil {
		return stop
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if deferred > 0 {
		fmt.Fprintf(progress, "Batch limit reached after %d attempts. Deferred %d eligible reviews.\n", batch, deferred)
		return ErrBatchLimit
	}
	return nil
}

func (a archive) settled(active map[string]bool) archive {
	if len(active) == 0 {
		return a
	}
	a.Trials = maps.Clone(a.Trials)
	for key := range active {
		rows := a.Trials[key]
		if len(rows) <= 1 {
			delete(a.Trials, key)
		} else {
			a.Trials[key] = rows[:len(rows)-1]
		}
	}
	return a
}

func (t task) reviewConfig(o Options) review.Config {
	return review.Config{
		Sleipnir: o.binary(), Timeout: o.Timeout, ChatGPTFile: o.ChatGPTFile, FileOnly: o.FileOnly, Restricted: o.Restricted,
		Team: t.arm.Team, Depth: t.arm.Depth, Panel: t.arm.panel(),
		Calibrated: t.arm.calibrated(), Balanced: t.arm.balanced(),
		Image: t.sample.Image, Budget: o.BudgetUSD,
	}
}

func execute(parent context.Context, o Options, t task, c fixture) (result attempt) {
	ctx, cancel := context.WithTimeout(parent, o.Timeout)
	defer cancel()
	start := time.Now()
	result.StartedAt = start.UTC()
	defer func() {
		result.Seconds = time.Since(start).Seconds()
		if ctx.Err() != nil {
			result.Failure = "interrupted"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				result.Failure = "timeout"
			}
		}
		if result.Failure != "" {
			result.score = score{}
			result.Diagnostics = nil
			if result.Failure != "panel_session" {
				result.PanelStop = nil
			}
			if result.Failure != "panel_workers" {
				result.Rejected = nil
			}
			if result.Failure != "worker_answers" {
				result.UsableWorkers = nil
			}
		}
	}()
	tmp, err := os.MkdirTemp(o.Work, "job-")
	if err != nil {
		result.Failure = "workspace"
		return
	}
	defer func() {
		if os.RemoveAll(tmp) != nil {
			result.Failure = "cleanup"
		}
	}()
	p, err := prepare(ctx, tmp, c)
	if err != nil || harness.CheckCheckout(p.dir) != nil {
		result.Failure = "checkout"
		return
	}
	cfg := t.reviewConfig(o)
	mapping, err := t.analyze(ctx, p, tmp)
	if err != nil {
		result.Failure = "map"
		return
	}
	// Optional graph limits do not imply that mandatory change evidence
	// was omitted. Record them independently of scoring and trial status.
	result.MapLimited = cfg.Restricted && mapping != nil && (mapping.Partial || mapping.Truncated)
	report, stats, err := assessTrial(ctx, cfg, p, tmp, mapping)
	result.Stats = stats
	result.UsageKnown = stats.Steps > 0 && stats.InputTokens > 0 && stats.OutputTokens > 0 && !stats.Error
	result.Failure, result.UsableWorkers = classifyFailure(err, stats, cfg.Team)
	if result.Failure == "panel_session" {
		result.PanelStop = panelStopFrom(err)
	}
	if result.Failure == "panel_workers" {
		result.Rejected = panelRejectionFrom(err, cfg.Team)
	}
	if result.Failure != "" {
		return
	}
	if err := completedReport(c, report, p.base, p.head, cfg.Depth); err != nil {
		result.Failure = err.Error()
		return
	}
	measured, details := evaluate(c, report)
	result.score = measured
	result.Diagnostics = &details
	return
}

// Worker prompts in restricted mode accept only the verified map. Trials use
// a two-commit history, so the trusted base and merge base are the same object.
func (t task) analyze(ctx context.Context, p checkout, parent string) (*codemap.Report, error) {
	if !t.arm.Impact {
		return nil, nil
	}
	m, err := codemap.Analyze(ctx, codemap.Request{
		Dir: p.dir, CacheDir: filepath.Join(parent, "cache"), Installation: 1, Repo: "synthetic/project",
		Base: p.base, MergeBase: p.base, Head: p.head,
	})
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func assessTrial(ctx context.Context, cfg review.Config, p checkout, parent string, mapping *codemap.Report) (*review.Report, harness.Stats, error) {
	if cfg.Restricted {
		if !cfg.FileOnly || cfg.Image != "" || cfg.Sleipnir != harness.FileOnlyBinary {
			return nil, harness.Stats{}, review.ErrEvidenceMode
		}
		if mapping != nil && (mapping.Base != p.base || mapping.Head != p.head) {
			return nil, harness.Stats{}, review.ErrEvidenceData
		}
		return review.AssessRestricted(ctx, cfg, p.dir, parent, p.base, p.head, mapping)
	}
	var hints string
	if mapping != nil {
		if cfg.Balanced {
			hints = mapping.BalancedPrompt(ImpactContextBytes)
		} else {
			hints = mapping.Context(ImpactContextBytes)
		}
		cfg.RelatedPaths = mapping.ImpactedPaths
	}
	return review.Assess(ctx, cfg, p.dir, parent, p.base, p.head, hints)
}
