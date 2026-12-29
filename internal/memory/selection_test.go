package memory

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// Keep labels independent of the strategy's input. In the noisy scenario,
// related paths include 36 irrelevant modules before any relevant neighbors.
// These are context retrieval metrics, not estimates of model correctness.
type selectionCase struct {
	name     string
	notes    []Entry
	relevant map[string]bool
	changed  []string
	related  []string
}

func selectionFixture(name string, direct, indirect, noise int) selectionCase {
	tc := selectionCase{name: name, relevant: map[string]bool{}}
	path := func(i int) string { return fmt.Sprintf("src/module-%03d/transform.go", i) }
	for i := range 96 {
		msg := fmt.Sprintf("Module %03d rounds each amount once at the output boundary. Compare the transform and the export contract, including their behavior for empty batches and fractional values.", i)
		tc.notes = append(tc.notes, Entry{
			ID: fmt.Sprintf("p_%032x", i), Status: Active,
			Input: Input{Text: msg, Paths: []string{path(i)}},
		})
		if i < direct+indirect {
			tc.relevant[path(i)] = true
		}
	}
	// A reproducible recency order unrelated to the module number.
	rng := rand.New(rand.NewPCG(71, 137))
	rng.Shuffle(len(tc.notes), func(i, j int) { tc.notes[i], tc.notes[j] = tc.notes[j], tc.notes[i] })
	for i := range direct {
		tc.changed = append(tc.changed, path(i))
	}
	for i := range noise {
		tc.related = append(tc.related, path(95-i))
	}
	for i := range indirect {
		tc.related = append(tc.related, path(direct+i))
	}
	return tc
}

func selectionCases() []selectionCase {
	return []selectionCase{
		selectionFixture("narrow", 2, 5, 0),
		selectionFixture("broad", 18, 24, 0),
		selectionFixture("noisy", 2, 5, 36),
	}
}

type strategy struct {
	name  string
	focus []string
}

func (tc selectionCase) strategies() []strategy {
	return []strategy{
		{"A_recent", nil},
		{"B_changed", tc.changed},
		{"C_impact", slices.Concat(tc.changed, tc.related)},
	}
}

func (tc selectionCase) score(t testing.TB, variant strategy) (Result, int) {
	t.Helper()
	r := buildResult(slices.Clone(tc.notes), variant.focus)
	_, data, _ := strings.Cut(r.Context, "\n")
	var selected []Input
	if err := json.Unmarshal([]byte(data), &selected); err != nil {
		t.Fatal(err)
	}
	if len(r.Context) > MaxContext || r.Included != len(selected) || r.Active != len(tc.notes) {
		t.Fatal("invalid context size or counts")
	}
	seen := make(map[string]bool)
	hits := 0
	for _, in := range selected {
		if len(in.Paths) != 1 || seen[in.Paths[0]] {
			t.Fatal("missing or duplicate note")
		}
		seen[in.Paths[0]] = true
		if tc.relevant[in.Paths[0]] {
			hits++
		}
	}
	if len(variant.focus) != 0 {
		for _, p := range tc.changed {
			if !seen[p] {
				t.Fatalf("omitted directly changed path %s", p)
			}
		}
	}
	return r, hits
}

func TestSelectionBudget(t *testing.T) {
	for _, tc := range selectionCases() {
		t.Run(tc.name, func(t *testing.T) {
			for _, variant := range tc.strategies() {
				r, hits := tc.score(t, variant)
				t.Logf("%s retrieved %d/%d relevant notes, %d total in %d bytes", variant.name, hits, len(tc.relevant), r.Included, len(r.Context))
				if variant.name == "C_impact" && tc.name != "noisy" && hits != min(r.Included, len(tc.relevant)) {
					t.Fatal("available, correctly ordered evidence was displaced")
				}
			}
		})
	}
}

func BenchmarkContextSelection(b *testing.B) {
	for _, tc := range selectionCases() {
		for _, variant := range tc.strategies() {
			b.Run(tc.name+"/"+variant.name, func(b *testing.B) {
				r, hits := tc.score(b, variant)
				b.ReportAllocs()
				for b.Loop() {
					_ = buildResult(slices.Clone(tc.notes), variant.focus)
				}
				b.ReportMetric(float64(len(r.Context)), "context-bytes")
				b.ReportMetric(100*float64(hits)/float64(r.Included), "precision-%")
				b.ReportMetric(100*float64(hits)/float64(len(tc.relevant)), "recall-%")
			})
		}
	}
}
