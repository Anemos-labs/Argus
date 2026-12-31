package review

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestReaderLookupsOnlyGiveScreenedCodeToLaterReaders(t *testing.T) {
	t.Parallel()
	const code = "func ComputeShipping() int { return 14 }"
	tree := func(n string) replaySnapshot {
		return replaySnapshot{"cart.go": n + "\n", "shipping.go": code + "\n", "pkg/skip.go": "func NeverShow() int { return 12 }\n"}
	}
	dir, base, head := replayHistory(t, tree("return 13"), tree("return 14"))
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	var out Outcome
	cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, Depth: "deep", Team: 8, Budget: 4}.forReview(&out)
	r := cfg.live
	r.scope(d, []changes.Diff{d})
	if err := r.open(t.Context(), dir, head, []string{"pkg/**"}, nil); err != nil {
		t.Fatal(err)
	}
	work := []batchPass{{diff: d, evidence: d.Context, search: searchRoom{planned: true, budget: 4096, requested: []briefing.Lookup{{Symbol: "BeforeReview"}}}}}
	allocateBatch(work, 8, 1)
	const claim = `{"checked":["cart.go"],"findings":[],"cases":[{"input":"privateInput","expected":"14","actual":"14","result":"pass","path":"cart.go","line":1,"support":{"path":"shipping.go","line":1}}]`
	asks := []string{`{"symbol":"fees.ComputeShipping()"}`, `{"symbol":"ComputeShipping"}`, `{"path":"pkg/skip.go","line":1}`, `{"symbol":"BeforeReview"}`}
	var rounds int
	launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
		rounds++
		if len(goals) != 4 {
			t.Error("unexpected number of reviewers")
		}
		var answers []string
		for i, g := range goals {
			if strings.Contains(g, followupInstructions) != (rounds == 1) || strings.Contains(g, code) != (rounds == 2) || len(g) > maxEvidencePrompt {
				t.Error("did not isolate early requests and later code")
			}
			if strings.Contains(g, "privateInput") || strings.Contains(g, "BeforeReview") || strings.Contains(g, "NeverShow") ||
				strings.Contains(g, "fees.ComputeShipping") || strings.Contains(g, "pkg/skip.go") {
				t.Error("passed an excluded fixture or reviewer text to another reader")
			}
			answer := `{"checked":["cart.go"],"findings":[]}`
			if rounds == 1 {
				answer = claim + `,"need":` + asks[i] + "}"
			}
			answers = append(answers, answer)
		}
		return answers, harness.Stats{Workers: len(goals), ProviderTurns: len(goals)}, nil
	}
	rn := Runner{Cfg: cfg}
	if err := rn.runReaders(t.Context(), cfg, workerInput{}, work, 8, &out, func(string) {}, launch); err != nil {
		t.Fatal(err)
	}
	s := out.Sources
	if rounds != 2 || out.Workers != 8 || out.ProviderTurns != 8 || s == nil || s.ReaderLookups != 4 || s.ReaderMatches != 1 || s.RepeatedLookups != 2 || s.UnavailableLookups != 1 || s.Matched != 1 || s.Lookups != 4 {
		t.Fatalf("incorrect usage: %d rounds, %d readers, %+v", rounds, out.Workers, s)
	}
	r.recordCitations(&work[0])
	if r.cited.snapshot(r.files) != nil {
		t.Fatal("credited an early guess before the code was visible")
	}
	work[0].workers["m1/w1"] = claim + "}"
	r.recordCitations(&work[0])
	if got := r.cited.snapshot(r.files); got == nil || got.Source != 1 {
		t.Fatal("missed a later citation")
	}
	data, err := json.Marshal(out)
	if err != nil || strings.Contains(string(data), "ComputeShipping") || strings.Contains(string(data), "privateInput") || strings.Contains(string(data), "skip.go") {
		t.Fatal("saved private request data")
	}
	job := work[0]
	for _, change := range []func(*batchPass){
		func(j *batchPass) { j.search.budget = 0 },
		func(j *batchPass) { j.search.planned = false },
		func(j *batchPass) { j.search.prior = make([]briefing.Span, maxPanelRecords) },
		func(j *batchPass) { j.evidence = strings.Repeat("x", maxEvidenceSource) },
		func(j *batchPass) {
			j.diff.OmitExcerpts = true
			j.diff.Files = []changes.File{{Path: "cart.go", Redacted: true}}
		},
	} {
		copy := job
		change(&copy)
		if cfg.allowFollowup(&copy) {
			t.Fatal("requested unavailable follow-up")
		}
	}
	cfg.replayDiffOnly = true
	if cfg.allowFollowup(&job) {
		t.Fatal("added repository requests to diff-only replay")
	}
}
