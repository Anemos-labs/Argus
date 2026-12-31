package review

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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

func TestDeepReviewSharesRoomAcrossBothSearches(t *testing.T) {
	t.Parallel()
	before := replaySnapshot{"price.go": "func CalculatePrice() int { return 4 }\n"}
	after := replaySnapshot{"price.go": "func CalculatePrice() int { return 5 }\n"}
	for i := range 65 {
		path := fmt.Sprintf("handlers/cart%d.go", i)
		body := strings.Repeat("// price in cents\n", 105) + fmt.Sprintf("var cart%d = CalculatePrice()\n", i) + strings.Repeat("// price in cents\n", 105)
		before[path], after[path] = body, body
	}
	// Only the later readers should see the extra code they request.
	before["ship.go"] = "func ShipCart() int { return 451 }\n"
	after["ship.go"] = before["ship.go"]
	dir, base, head := replayHistory(t, before, after)
	ctx := t.Context()
	d, err := changes.ReadReview(ctx, dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, _ := planPasses(d, batchPathBytes)
	for _, tc := range []struct {
		depth   string
		readers int
		ask     bool
	}{
		{"standard", 8, false}, {"deep", 4, false}, {"deep", 8, true}, {"deep", 8, false},
	} {
		out := &Outcome{Base: base, Head: head}
		cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, Team: 8, Budget: 4, Depth: tc.depth}.forReview(out)
		cfg.live.scope(d, passes)
		work := []batchPass{{diff: passes[0]}}
		j := &work[0]
		j.evidence, err = cfg.prepareEvidence(ctx, dir, base, head, j.diff, out, &j.search)
		if err != nil || j.search.spare.Context == "" || strings.Contains(j.evidence, "ShipCart") {
			t.Fatal("missing extra caller or premature answer", err, tc, len(j.search.prior), len(j.search.spare.Spans), strings.Contains(j.evidence, "ShipCart"), len(j.evidence), j.search.budget)
		}
		deep := tc.depth == "deep"
		again := deep && tc.readers == 8
		limit, prompt := maxEvidenceSource, maxEvidencePrompt
		if deep {
			limit, prompt = 80<<10, 124<<10
		}
		if cfg.promptLimit() != prompt || boundedGoal(cfg, strings.Repeat("a", prompt)) == "" || boundedGoal(cfg, strings.Repeat("a", prompt+1)) != "" {
			t.Fatal("wrong prompt allowance")
		}
		launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, tasks []string) ([]string, harness.Stats, error) {
			if len(tasks) != 1 || len(tasks[0]) > prompt {
				t.Fatal("unexpected search")
			}
			return []string{`{"lookups":[]}`}, harness.Stats{Workers: 1, CostUSD: .01}, nil
		}
		rn := Runner{Cfg: cfg}
		if err := rn.prepareLookups(ctx, workerInput{}, work, tc.readers+1, out, func(string) {}, launch); err != nil {
			t.Fatal(err)
		}
		if j.search.reserve != 0 || len(j.evidence) > limit || !strings.Contains(j.evidence, j.diff.Context) || (len(j.evidence) > maxEvidenceSource) != deep {
			t.Fatalf("invalid first budget %s %d: %d bytes", tc.depth, tc.readers, len(j.evidence))
		}
		initial := len(j.search.added)
		if !again {
			if initial != len(j.search.spare.Spans) {
				t.Fatal("held back automatic evidence in a single round")
			}
			continue
		}
		if !cfg.allowFollowup(j) || j.room() < 4<<10 || initial >= len(j.search.spare.Spans) {
			t.Fatal("no room for a real follow-up", j.room(), initial, len(j.search.spare.Spans))
		}
		votes := map[string]string{"m1/w1": `{"checked":["price.go"],"findings":[]}`}
		if tc.ask {
			votes["m1/w1"] = `{"checked":["price.go"],"findings":[],"need":{"symbol":"ShipCart"}}`
		}
		j.workers = votes
		if err := cfg.live.followup(ctx, j, votes); err != nil {
			t.Fatal(err)
		}
		if (cfg.live.counts.ReaderMatches == 1) != tc.ask || strings.Contains(j.evidence, "ShipCart") != tc.ask || len(j.evidence) > limit || len(j.search.added) <= initial || j.search.before["m1/w1"] != initial {
			t.Fatal("incorrect second-round visibility, budget or match count")
		}
		seen := map[string]bool{}
		for _, span := range slices.Concat(j.search.prior, j.search.added) {
			if seen[span.Path] {
				t.Fatal("duplicate excerpt", span.Path)
			}
			seen[span.Path] = true
		}
		if len(seen) > maxPanelRecords || len(seen) != cfg.live.counts.Source+cfg.live.counts.Changed {
			t.Fatal("miscounted excerpt records")
		}
	}
}

func TestFollowupHintsUseOnlyUnusedHostLocations(t *testing.T) {
	t.Parallel()
	j := batchPass{}
	for i := range 12 {
		v := briefing.Suggestion{Path: fmt.Sprintf("caller%d.go", i), Line: 5, Kind: "caller"}
		j.search.suggestions = append(j.search.suggestions, v)
		if i > 0 {
			j.search.offered = append(j.search.offered, v.Lookup())
		}
	}
	j.search.requested = j.search.offered[:1]
	j.search.added = []briefing.Span{{Path: "caller2.go", Start: 3, End: 6}}
	s := j.followupPrompt()
	if !strings.HasPrefix(s, followupInstructions) || len(s) > len(followupInstructions)+1120 || strings.Count(s, `"line":5`) != 6 || !strings.Contains(s, "caller3.go") || strings.Contains(s, "caller0.go") || strings.Contains(s, "caller1.go") || strings.Contains(s, "caller2.go") {
		t.Fatal("hint was not offered by the host or was already answered")
	}
	j.search.offered = nil
	if j.followupPrompt() != followupInstructions {
		t.Fatal("showed hints never offered to the selector")
	}
}
