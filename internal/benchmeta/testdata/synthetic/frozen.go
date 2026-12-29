// Package synthetic constructs small, artificial wire fixtures for the
// comparison and command tests. It never reads actual benchmark results.
package synthetic

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

// Field order is part of the recorded corpus digest.
type Sample struct {
	ID       string `json:"id"`
	Pair     string `json:"pair"`
	Suite    string `json:"suite"`
	Split    string `json:"split"`
	Language string `json:"language"`
	Expected int    `json:"expected"`
	Digest   string `json:"digest"`
	Image    string `json:"image"`
}

type Row = map[string]any

type Matrix struct {
	Plan    Row              `json:"plan"`
	Trials  map[string][]Row `json:"trials"`
	Samples []Sample         `json:"-"`
}

func New(prefix string, families, repeats int, arms ...string) Matrix {
	m := Matrix{Plan: Row{
		"assessment": "argus-readonly/v2", "protocol": "argus-bench/v1", "model": harness.Model,
		"effort": harness.Effort, "sleipnir_version": harness.Version, "repeat": repeats,
		"budget_usd": 4, "timeout_ns": 20 * time.Minute,
	}, Trials: map[string][]Row{}}
	var configs []Row
	for _, id := range arms {
		depth := map[string]string{"A": "survey", "B": "standard", "C": "deep", "D": "standard", "E": "standard"}[id]
		configs = append(configs, Row{"id": id, "depth": depth, "team": 8, "impact": id == "D" || id == "E"})
	}
	m.Plan["arms"] = configs
	for i := range families * 2 {
		id := fmt.Sprintf("private-%s-case-%d", prefix, i)
		expected := 1 - i%2
		m.Samples = append(m.Samples, Sample{
			ID: id, Pair: fmt.Sprintf("private-%s-family-%d", prefix, i/2), Suite: "context", Split: "holdout",
			Language: "go", Expected: expected, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(id))), Image: "private-image:1",
		})
		for _, arm := range arms {
			for round := 1; round <= repeats; round++ {
				m.Trials[m.Key(arm, i, round)] = []Row{{
					"true_positives": expected, "false_positives": 0, "false_negatives": 0, "text_matches": expected,
					"duplicates": 0, "unproven": 0, "workers": 8, "steps": 2, "input_tokens": 80, "cache_read_tokens": 0,
					"output_tokens": 20, "cost_usd": 0, "list_usd": .1, "plan": true, "error": false,
					"started_at": "2026-01-01T00:00:00Z", "seconds": 2, "usage_known": true,
				}}
			}
		}
	}
	return m
}

func (m Matrix) Key(arm string, sample, round int) string {
	return fmt.Sprintf("%s/%s/%d", arm, m.Samples[sample].ID, round)
}

func (m Matrix) Trial(arm string, sample, round int) Row {
	rows := m.Trials[m.Key(arm, sample, round)]
	return rows[len(rows)-1]
}

func (m Matrix) Miss(arm string, family, round int) {
	x := m.Trial(arm, 2*family, round)
	x["true_positives"], x["text_matches"], x["false_negatives"] = 0, 0, m.Samples[2*family].Expected
}

func (m Matrix) Write(t testing.TB) string {
	t.Helper()
	b, err := json.Marshal(m.Samples)
	if err != nil {
		t.Fatal(err)
	}
	m.Plan["samples"], m.Plan["corpus"] = m.Samples, fmt.Sprintf("%x", sha256.Sum256(b))
	b, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "results.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}
