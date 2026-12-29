package review

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

type batchLauncher func(context.Context, harness.Config, string, string, string, string, string, []string) ([]string, harness.Stats, error)

type batchPass struct {
	diff     changes.Diff
	evidence string
	quotas   []int
	workers  map[string]string
	team     int
}

type batchResponse struct {
	answers []string
	usage   harness.Stats
	err     error
}

// Stripe a model's contiguous slice of worker slots over all ready passes.
// Any eight consecutive slots cover all configured models. Distributing the
// remainders across passes preserves the roster's exact per-model totals.
func allocateBatch(work []batchPass, team, models int) {
	for i := range work {
		work[i].quotas = make([]int, models)
		work[i].workers = make(map[string]string)
	}
	slot := 0
	for m := range models {
		for range harness.GroupSize(team, models, m) {
			job := &work[slot%len(work)]
			job.quotas[m]++
			job.team++
			slot++
		}
	}
}

// One process per model, one native Sleipnir child per task. No process
// shares a model answer, home or budget allocation with a sibling.
func (rn *Runner) dispatchBatch(ctx context.Context, input workerInput, tasks [][]string, budget float64, launch batchLauncher) ([]batchResponse, error) {
	share := math.Floor(budget*1e6/float64(len(tasks))) / 1e6
	if !(share > 0) || math.IsInf(share, 0) {
		return nil, errors.New("Heimdallm budget exhausted.")
	}
	result := make([]batchResponse, len(tasks))
	var wg sync.WaitGroup
	for i, goals := range tasks {
		wg.Go(func() {
			hc := rn.Cfg.Harness()
			hc.Team, hc.Budget, hc.EvidenceOnly = len(goals), share, true
			if report := hc.Progress; report != nil {
				hc.Progress = func(e harness.Activity) { e.Group = i; e.Expected = len(goals); report(e) }
			}
			r := &result[i]
			r.answers, r.usage, r.err = launch(ctx, hc, harness.FileOnlyBinary, rn.Cfg.HeimdallmKey, input.src, input.parent, rn.Cfg.Models[i], goals)
		})
	}
	wg.Wait()
	for i, r := range result {
		responded := 0
		for _, a := range r.answers {
			if a != "" {
				responded++
			}
		}
		if r.err != nil || r.usage.Error || r.usage.Plan || r.usage.CostUSD < 0 || math.IsNaN(r.usage.CostUSD) || r.usage.CostUSD > share ||
			responded == 0 || r.usage.Workers != responded || len(r.answers) != len(tasks[i]) {
			return result, fmt.Errorf("Group %d received %d of %d responses. %s", i+1, r.usage.Workers, len(tasks[i]), harness.BatchFailure(r.err))
		}
	}
	return result, ctx.Err()
}

// Only independent reviewers count as workers. Record the validation
// round's tokens and spend too, including when a process exits early.
func accountBatch(out *Outcome, responses []batchResponse, models []string, leads bool) {
	if len(responses) == 0 {
		return
	}
	teams := make([]TeamEvidence, len(models))
	for m, r := range responses {
		s := r.usage
		out.InputTokens += s.InputTokens
		out.OutputTokens += s.OutputTokens
		out.CostUSD += s.CostUSD
		t := TeamEvidence{Model: models[m], Focus: "Independent checks of assigned changes.", InputTokens: s.InputTokens, OutputTokens: s.OutputTokens, CostUSD: s.CostUSD}
		if !leads {
			out.Workers += s.Workers
			t.Responded = s.Workers
		}
		for _, raw := range r.answers {
			if vote, ok := decodeAnswer(raw); ok {
				if leads {
					t.Nominated += len(distinctNominations(vote.Findings))
				} else {
					t.Usable++
				}
			}
		}
		teams[m] = t
	}
	out.Teams = mergePassTeams(out.Teams, teams)
}

func (rn *Runner) evaluateBatch(ctx context.Context, input workerInput, base string, work []batchPass, out *Outcome, progress func(string), launch batchLauncher) ([]*Report, error) {
	cfg := rn.Cfg
	cfg.Restricted = true
	n := len(cfg.Models)
	allocateBatch(work, cfg.Team, n)
	tasks := make([][]string, n)
	var files []changes.File
	for _, job := range work {
		files = append(files, job.diff.Files...)
		slot := 0
		for m, count := range job.quotas {
			for range count {
				goal := panelAssignment(cfg, job.evidence, slot)
				if goal == "" {
					return nil, ErrEvidenceDiff
				}
				tasks[m] = append(tasks[m], goal)
				slot++
			}
		}
	}
	rn.startPass(changes.Diff{Files: files})
	progress(fmt.Sprintf("Dispatching %d workers across %d passes.", cfg.Team, len(work)))
	balance := cfg.Budget - out.CostUSD
	// Reserve a proportional part of the remaining cap for verification.
	workerBudget := balance * float64(cfg.Team) / float64(cfg.Team+len(work)*n)
	responses, err := rn.dispatchBatch(ctx, input, tasks, workerBudget, launch)
	accountBatch(out, responses, cfg.Models, false)
	if len(responses) > 0 {
		for i := range tasks {
			out.Teams[i].Requested += len(tasks[i])
		}
	}
	if err != nil {
		return nil, err
	}
	for m, r := range responses {
		offset := 0
		for _, job := range work {
			for range job.quotas[m] {
				job.workers[fmt.Sprintf("m%d/w%d", m+1, offset)] = r.answers[offset]
				offset++
			}
		}
	}
	leads := make([][]string, n)
	var eligible []int
	for i, job := range work {
		cfg.Team = job.team
		goal, err := panelCoordinator(cfg, job.diff, job.evidence, job.workers)
		if err != nil {
			// Reject this pass without discarding unrelated assessments.
			continue
		}
		eligible = append(eligible, i)
		for m := range n {
			leads[m] = append(leads[m], goal)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
		return nil, errors.New("Review settings changed before response verification.")
	}
	if len(eligible) == 0 {
		return nil, errors.New("No pass returned enough valid, anchored assessments for verification.")
	}
	rn.stage("synthesis")
	progress(fmt.Sprintf("Checking responses across %d passes.", len(eligible)))
	checks, err := rn.dispatchBatch(ctx, input, leads, cfg.Budget-out.CostUSD, launch)
	accountBatch(out, checks, cfg.Models, true)
	if err != nil {
		return nil, err
	}
	if out.CostUSD > cfg.Budget || math.IsNaN(out.CostUSD) {
		return nil, errors.New("Heimdallm usage exceeded the review budget.")
	}
	reports := make([]*Report, len(work))
	for pos, i := range eligible {
		job := work[i]
		cfg.Team = job.team
		for m, r := range checks {
			job.workers[fmt.Sprintf("m%d/main", m+1)] = r.answers[pos]
		}
		votes, err := combineQuotas(cfg, job.workers, job.quotas)
		if err != nil {
			continue
		}
		reports[i], err = assemble(cfg, base, out.Head, job.diff, votes)
		if err != nil {
			reports[i] = nil
		}
	}
	return reports, nil
}

func (rn *Runner) parallelPasses(ctx context.Context, src, base string, out *Outcome, passes []changes.Diff, c ReviewCoverage, combined *Report, remaining map[string]int, partial bool, progress func(string), launch batchLauncher) (*Report, error) {
	cfg := rn.Cfg
	cfg.Restricted = true
	if !out.Restricted || !cfg.FileOnly || cfg.Panel || len(cfg.Models) == 0 || harness.ValidateModels(cfg.Models) != nil || cfg.Harness().ValidateMixed() != nil || cfg.Timeout <= 0 || harness.CheckCheckout(src) != nil {
		return nil, ErrEvidenceMode
	}
	check := func() bool {
		head, err := git(ctx, src, "", "rev-parse", "--verify", "HEAD")
		return err == nil && head == out.Head
	}
	if !check() {
		return nil, errors.New("The checkout does not match the selected revision.")
	}
	if out.Map != nil {
		cfg.RelatedPaths = out.Map.ImpactedPaths
	}
	c.Parallel = true
	publish := func() { v := c; out.Coverage = &v }
	publish()
	// Each pass retains at least eight readers and every selected model.
	width := cfg.Team / 8
	var input workerInput
	defer func() {
		if input.parent != "" {
			os.RemoveAll(input.parent)
		}
	}()
	for cursor := 0; cursor < len(passes); {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
			c.Stop = "Review settings changed."
			break
		}
		var work []batchPass
		for len(work) < width && cursor < len(passes) {
			d := passes[cursor]
			cursor++
			var text string
			var err error
			if input.parent == "" {
				input, err = prepareWorker(ctx, cfg, src, "", base, out.Head, d, out)
				text = input.evidence
			} else {
				text, err = cfg.buildEvidence(ctx, src, base, out.Head, d, out)
			}
			if errors.Is(err, ErrEvidenceData) || errors.Is(err, ErrEvidenceDiff) {
				c.Excluded += len(d.Files)
				continue
			}
			if err != nil {
				return nil, err
			}
			work = append(work, batchPass{diff: d, evidence: text})
		}
		if len(work) == 0 {
			break
		}
		c.Batch = len(work)
		c.Started += c.Batch
		publish()
		reports, err := rn.evaluateBatch(ctx, input, base, work, out, progress, launch)
		if err != nil {
			if c.Verified == 0 {
				return nil, err
			}
			c.Stop = err.Error() + " No further work was started."
			break
		}
		if !check() {
			return nil, errors.New("The checkout moved during review.")
		}
		for i, rep := range reports {
			if !complete(rep) {
				combined.Phase = "partial"
				continue
			}
			for _, f := range work[i].diff.Files {
				remaining[f.Path]--
				if remaining[f.Path] == 0 {
					c.Verified++
				}
			}
			combined.appendPass(rep)
		}
		publish()
		progress(fmt.Sprintf("Verified %d of %d changed paths.", c.Verified, c.Paths))
	}
	if c.Verified != c.Paths || c.Stop != "" || partial {
		combined.Phase = "partial"
	}
	publish()
	return combined, nil
}
