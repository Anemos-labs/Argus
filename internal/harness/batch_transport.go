package harness

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Assignments stay in their original slots. Only the transport is divided,
// never a prompt or a response. Validate every part before starting any
// session, including the concurrency header and both byte limits.
type batchPart struct {
	count    int
	envelope string
}

func planBatches(ctx context.Context, cfg Config, tasks []string, wire, expanded int) ([]batchPart, error) {
	if len(tasks) < 1 || len(tasks) > 512 || cfg.Team != len(tasks) {
		return nil, errBatchInput
	}
	// Bound the entire input before allocating multiple envelopes. The
	// largest Argus prompt is 124 KiB. Leave room for framing.
	for _, v := range tasks {
		if len(v) > 128<<10 || strings.TrimSpace(v) == "" || strings.ContainsRune(v, 0) || !utf8.ValidString(v) {
			return nil, errBatchInput
		}
	}
	var parts []batchPart
	var encode func([]string) error
	encode = func(group []string) error {
		count := ""
		if len(group) > cfg.slotCount() {
			count = strconv.Itoa(len(group)) + "\n"
		}
		goal, err := batchGoal(ctx, group, wire-len(count), expanded)
		if err == nil {
			if count != "" {
				goal = batchPrefix + count + strings.TrimPrefix(goal, batchPrefix)
			}
			parts = append(parts, batchPart{len(group), goal})
			return nil
		}
		if !errors.Is(err, errBatchInput) || len(group) == 1 {
			return err
		}
		mid := len(group) / 2
		if err := encode(group[:mid]); err != nil {
			return err
		}
		return encode(group[mid:])
	}
	if err := encode(tasks); err != nil {
		return nil, err
	}
	return parts, nil
}

// Keep the normal single process for batches that fit. Otherwise use
// consecutive sessions on the same model, sharing the original slots,
// deadline and budget. No subsequent part starts on an unverified ledger.
func sendBatches(ctx context.Context, cfg Config, parts []batchPart, send func(Config, string) ([]string, Stats, error)) ([]string, Stats, error) {
	if len(parts) == 1 {
		return send(cfg, parts[0].envelope)
	}
	var total Stats
	var answers []string
	var last Activity
	var cutoff error
	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return nil, total, err
		}
		child := cfg
		child.Team = p.count
		child.Budget = cfg.Budget - total.CostUSD
		if remaining := cfg.Team - len(answers); p.count < remaining {
			child.Budget *= float64(p.count) / float64(remaining)
		}
		if !(child.Budget > 0) {
			return nil, total, errStream
		}
		if cfg.Progress != nil {
			before := last
			child.Progress = func(a Activity) {
				a.Expected = cfg.Team
				a.Started += len(answers)
				a.Workers += total.Workers
				a.Events += before.Events
				a.Responses += before.Responses
				a.InputTokens = min(a.InputTokens, math.MaxInt-total.InputTokens) + total.InputTokens
				a.OutputTokens = min(a.OutputTokens, math.MaxInt-total.OutputTokens) + total.OutputTokens
				a.Done = a.Done && a.Workers == cfg.Team
				a.Agents = slices.Concat(before.Agents, a.Agents)
				last = a
				cfg.Progress(a)
			}
		}
		got, usage, err := send(child, p.envelope)
		// A verified cutoff is an empty slot, never a vote. As in an
		// unsplit batch, only the outer attempt can retry missing slots.
		if errors.Is(err, ErrBatchCutoff) && len(got) == 0 && usage.Workers == 0 &&
			usage.ProviderTurns == p.count && usage.Cutoffs == p.count && !usage.Plan &&
			usage.CostUSD >= 0 && usage.CostUSD <= child.Budget {
			cutoff = err
			err = nil
			usage.Error = false
			got = make([]string, p.count)
		}
		if e := total.add(usage); e != nil {
			return nil, total, e
		}
		if err != nil {
			return nil, total, err
		}
		if usage.Error || usage.Plan || usage.CostUSD < 0 || !(usage.CostUSD <= child.Budget) ||
			total.CostUSD > cfg.Budget || len(got) != p.count || usage.Workers != nonemptyAnswers(got) {
			return nil, total, errStream
		}
		answers = append(answers, got...)
	}
	if total.Workers == 0 && cutoff != nil {
		total.Error = true
		return nil, total, cutoff
	}
	return answers, total, nil
}

func nonemptyAnswers(answers []string) int {
	count := 0
	for _, v := range answers {
		if v != "" {
			count++
		}
	}
	return count
}
