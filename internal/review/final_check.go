package review

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

// An independent review and a final check are different stages. In
// particular, a broken final answer doesn't mean the file couldn't be read.
type finalCheck struct {
	shortfall          string
	retried, recovered int
}

// Mark only the interrupted assignments. Future assignments haven't run
// yet. A reader shortfall found before synthesis takes precedence over a
// provider failure in another assignment in the same group.
func (c *ReviewCoverage) interrupted(work []batchPass, role batchRole) {
	if c.causes == nil {
		c.causes = make(map[string]string)
	}
	for _, job := range work {
		cause := "review"
		switch role {
		case searchRole:
			cause = "search"
		case verificationRole, repairRole:
			cause = job.shortfall
		}
		for _, f := range job.diff.Files {
			if c.causes[f.Path] == "" {
				c.causes[f.Path] = cause
			}
		}
	}
}

func (c *ReviewCoverage) recordShortfall(job *batchPass) {
	if job.shortfall == "" {
		return
	}
	if job.shortfall == "final" {
		c.FinalFailures++
	}
	if c.causes == nil {
		c.causes = map[string]string{}
	}
	for _, file := range job.diff.Files {
		// A previous check can already have identified the precise
		// per-file gap. Prefer it to a later group-wide explanation.
		if c.causes[file.Path] == "" {
			c.causes[file.Path] = job.shortfall
		}
	}
}

// A deliberate abstention, a bad citation and a refusal to return a
// finding aren't format errors. Never resubmit valid answers for a
// different verdict. Missing responses have transport-level recovery.
func finalFormats(checks []batchResponse, pos int) []int {
	var retry []int
	for m, r := range checks {
		if r.err != nil && errors.Is(r.err, harness.ErrBatchCutoff) {
			retry = append(retry, m)
			continue
		}
		raw := r.answers[pos]
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		_, issue := decodeAnswerDetailed(raw)
		switch issue {
		case ballotOK:
		case ballotJSON, ballotSchema, ballotFindingsMissing:
			retry = append(retry, m)
		default:
			// Every model is required. Repairing a sibling would be
			// wasted work when this pass still couldn't be assembled.
			return nil
		}
	}
	return retry
}

const compactFinal = "\nRepeat this final check once. The previous response was incomplete or incorrectly formatted. Return only the checked and findings arrays in one compact JSON object. Keep the same evidence, verification and matching rules. Use one short sentence per claim and fix. Use [] for no findings. Never mark an unassessed path as checked."

// Retry the affected final checks once with the original evidence and
// nominations. A replacement must pass normal validation. The rejected
// text doesn't enter any prompt and no new independent votes are counted.
func (rn *Runner) retryChecks(ctx context.Context, input workerInput, work []batchPass, eligible []int, leads [][]string, checks []batchResponse, out *Outcome, progress func(string), launch batchLauncher) error {
	cfg := rn.Cfg
	cfg.Restricted = true
	if !cfg.investigate() || ctx.Err() != nil {
		return nil
	}
	tasks := make([][]string, len(checks))
	positions := make([][]int, len(checks))
	count, groups := 0, 0
	for pos := range eligible {
		for _, m := range finalFormats(checks, pos) {
			goal := boundedGoal(cfg, leads[m][pos]+compactFinal)
			if goal == "" {
				continue
			}
			if len(tasks[m]) == 0 {
				groups++
			}
			tasks[m] = append(tasks[m], goal)
			positions[m] = append(positions[m], pos)
			count++
		}
	}
	balance := cfg.Budget - out.CostUSD
	if count == 0 || math.Floor(balance*1e6) < float64(groups) {
		return nil
	}
	// Leave time to check Git and keep completed results, even if this
	// optional retry takes all of its allowance.
	if until, ok := ctx.Deadline(); ok {
		until = until.Add(-2 * time.Second)
		if !time.Now().Before(until) {
			return nil
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, until)
		defer cancel()
	}
	if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
		return nil
	}
	progress("Retrying an incomplete final check. Keeping the independent reviews.")
	replacements, err := rn.dispatchBatch(ctx, input, tasks, balance, out, repairRole, launch)
	for m, indexes := range positions {
		for j, pos := range indexes {
			job := &work[eligible[pos]]
			job.retried++
			if err != nil {
				continue
			}
			raw := replacements[m].answers[j]
			if _, ok := decodeAnswer(raw); ok {
				job.recovered++
			}
			checks[m].answers[pos] = raw
		}
	}
	return err
}
