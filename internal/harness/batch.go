package harness

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	batchPrefix   = "ARGUS_BATCH_V1\n"
	maxBatchInput = 8 << 20
	maxBatchJSON  = 40 << 20
)

var errNoBatchReplies = errors.New("no usable batch responses")
var errBatchInput = errors.New("invalid or oversized evidence batch")

// Batch runs a single isolated Heimdallm session. The pinned launcher starts
// one direct child per supplied task, without a coordinator or model tools.
// Answers are private untrusted data in task order. The caller supplies the
// deadline and validates the functional requirements of each answer.
func Batch(ctx context.Context, cfg Config, binary, keyFile, src, parent, model string, tasks []string) ([]string, Stats, error) {
	failed := Stats{Error: true}
	limited := cfg
	limited.Team = cfg.slotCount()
	if err := limited.validate(true, 1); err != nil {
		return nil, failed, err
	}
	if !cfg.FileOnly || !cfg.EvidenceOnly || cfg.Budget <= 0 || cfg.Team != len(tasks) {
		return nil, failed, errors.New("batch requires one evidence-only worker per task and a positive budget")
	}
	if err := ValidateModels([]string{model}); err != nil {
		return nil, failed, err
	}
	if _, ok := ctx.Deadline(); !ok {
		return nil, failed, errors.New("batch requires a deadline")
	}
	goal, err := batchGoal(ctx, tasks, maxBatchInput, maxBatchJSON)
	if err != nil {
		return nil, failed, err
	}
	path, key, err := prepareMixed(ctx, binary, keyFile, src, parent)
	if err != nil {
		return nil, failed, err
	}
	defer clear(key)
	return runBatchAttempts(ctx, cfg, tasks, func(c Config, pending []string) ([]string, Stats, error) {
		if len(pending) != len(tasks) {
			var err error
			goal, err = batchGoal(ctx, pending, maxBatchInput, maxBatchJSON)
			if err != nil {
				return nil, failed, err
			}
		}
		envelope := goal
		if c.Team > c.slotCount() {
			envelope = batchPrefix + strconv.Itoa(c.Team) + "\n" + strings.TrimPrefix(goal, batchPrefix)
		}
		g := group{config: c, model: model, goal: envelope, batch: newBatchEvidence(c.Team)}
		g.batch.native = true
		if err := g.run(ctx, path, key, src, parent); err != nil {
			if ctx.Err() != nil {
				return nil, g.stats, ctx.Err()
			}
			// A retry with no usable answers can still be reconciled if its
			// terminal ledger accounted for the entire set of missing slots.
			if len(pending) < len(tasks) && errors.Is(err, errNoBatchReplies) && g.stats.CostUSD <= c.Budget {
				return make([]string, c.Team), g.stats, nil
			}
			g.stats.Error = true
			return nil, g.stats, g.failure(err)
		}
		return g.batch.ordered(g.answers), g.stats, nil
	})
}

// Retry only identified holes, once, from the remaining group budget.
// A missing ledger, policy violation or process failure is never replayed.
// Empty slots remain explicit so callers cannot shift assignments or lower
// the required number of independent votes on a pass.
func runBatchAttempts(ctx context.Context, cfg Config, tasks []string, launch func(Config, []string) ([]string, Stats, error)) ([]string, Stats, error) {
	var last Activity
	report := cfg.Progress
	if report != nil {
		cfg.Progress = func(a Activity) { last = a; report(a) }
	}
	answers, stats, err := launch(cfg, tasks)
	if err != nil {
		return nil, stats, err
	}
	if len(answers) != len(tasks) {
		return nil, stats, errStream
	}
	var missing []int
	var pending []string
	for i, a := range answers {
		if a == "" {
			missing = append(missing, i)
			pending = append(pending, tasks[i])
		}
	}
	if len(missing) == 0 {
		return answers, stats, nil
	}
	if stats.Workers != len(tasks)-len(missing) || stats.Workers < 1 || stats.Plan || stats.Error || stats.CostUSD < 0 || !(stats.CostUSD <= cfg.Budget) {
		return nil, stats, errStream
	}
	cfg.Team = len(pending)
	cfg.Budget = math.Floor((cfg.Budget-stats.CostUSD)*1e6) / 1e6
	if ctx.Err() != nil {
		return nil, stats, ctx.Err()
	}
	if cfg.Budget <= 0 {
		return answers, stats, nil
	}
	if report != nil {
		// Child IDs change between processes. Preserve the original slots
		// and totals without treating a retry as an extra reviewer.
		cfg.Progress = func(a Activity) {
			a.Expected, a.Started = len(tasks), len(tasks)
			a.Retrying = len(missing)
			a.Events += last.Events
			a.Responses += last.Responses
			a.InputTokens += stats.InputTokens
			a.OutputTokens += stats.OutputTokens
			a.Workers += stats.Workers
			agents := slices.Clone(last.Agents)
			pos := 0
			for i := range agents {
				if !agents[i].Replied && pos < len(a.Agents) {
					agents[i] = a.Agents[pos]
					pos++
				}
			}
			a.Agents = agents
			report(a)
		}
	}
	extra, usage, err := launch(cfg, pending)
	if addErr := stats.add(usage); addErr != nil {
		return nil, stats, addErr
	}
	if err != nil {
		return nil, stats, err
	}
	if usage.Plan || usage.Error || usage.CostUSD < 0 || !(usage.CostUSD <= cfg.Budget) || len(extra) != len(missing) {
		return nil, stats, errStream
	}
	for i, index := range missing {
		answers[index] = extra[i]
	}
	return answers, stats, nil
}

// Stream the envelope one task at a time. Both limits include framing and
// JSON escaping. No individual task, provider key or evidence goes on argv.
func batchGoal(ctx context.Context, tasks []string, wireLimit, jsonLimit int) (string, error) {
	if len(tasks) < 1 || len(tasks) > 512 {
		return "", errBatchInput
	}
	var wire strings.Builder
	wire.WriteString(batchPrefix)
	encoded := base64.NewEncoder(base64.StdEncoding, &wire)
	z := gzip.NewWriter(encoded)
	left := jsonLimit
	write := func(p []byte) bool {
		if len(p) > left {
			return false
		}
		left -= len(p)
		_, err := z.Write(p)
		return err == nil && wire.Len() <= wireLimit
	}
	if !write([]byte(`{"tasks":[`)) {
		return "", errBatchInput
	}
	for i, task := range tasks {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if i > 0 && !write([]byte{','}) {
			return "", errBatchInput
		}
		if len(task) > left || strings.TrimSpace(task) == "" || !utf8.ValidString(task) || strings.ContainsRune(task, 0) {
			return "", errBatchInput
		}
		data, err := json.Marshal(task)
		if err != nil || !write(data) {
			return "", errBatchInput
		}
	}
	if !write([]byte("]}")) || z.Close() != nil || encoded.Close() != nil || wire.Len() > wireLimit {
		return "", errBatchInput
	}
	return wire.String(), nil
}
