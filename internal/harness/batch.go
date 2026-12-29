package harness

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	batchPrefix   = "ARGUS_BATCH_V1\n"
	maxBatchInput = 8 << 20
	maxBatchJSON  = 40 << 20
)

var errBatchInput = errors.New("invalid or oversized evidence batch")

// Batch runs a single isolated Heimdallm session. The pinned launcher starts
// one direct child per supplied task, without a coordinator or model tools.
// Answers are private untrusted data in task order. The caller supplies the
// deadline and validates the functional requirements of each answer.
func Batch(ctx context.Context, cfg Config, binary, keyFile, src, parent, model string, tasks []string) ([]string, Stats, error) {
	failed := Stats{Error: true}
	if err := cfg.validate(true, 1); err != nil {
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
	g := group{config: cfg, model: model, goal: goal, batch: newBatchEvidence(cfg.Team)}
	if err := g.run(ctx, path, key, src, parent); err != nil {
		g.stats.Error = true
		if ctx.Err() != nil {
			return nil, g.stats, ctx.Err()
		}
		return nil, g.stats, g.failure(err)
	}
	return g.batch.ordered(g.answers), g.stats, nil
}

// Stream the envelope one task at a time. Both limits include framing and
// JSON escaping. No individual task, provider key or evidence goes on argv.
func batchGoal(ctx context.Context, tasks []string, wireLimit, jsonLimit int) (string, error) {
	if len(tasks) < 1 || len(tasks) > MaxTeam(true) {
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
