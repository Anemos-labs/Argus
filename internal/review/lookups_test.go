package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestLookupNeverVotesOrPublishesModelText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, plan           string
		matched, unavailable int
		failed               bool
	}{
		{"source only", `{"checked":[],"findings":[],"lookups":[{"path":"core/units.go","line":801},{"symbol":"MissingName"}]}`, 1, 0, false},
		{"nothing needed", `{"lookups":[]}`, 0, 0, false},
		{"invalid vote", `{"checked":["docs/guide.md"],"findings":[],"lookups":[{"symbol":"MissingName"}]}`, 0, 1, false},
		{"malformed", `{"lookups":[],"extra":"MissingName"}`, 0, 1, false},
		{"stopped before voting", "", 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "docs/guide.md"
			const content = "func ConvertMeasure() int { return 14 }"
			other := strings.Repeat("// units\n", 800) + content + "\n"
			dir, base, head := replayHistory(t, replaySnapshot{path: "Earlier guidance.\n", "core/units.go": other}, replaySnapshot{path: "Updated instructions.\n", "core/units.go": other})
			d, err := changes.ReadReview(t.Context(), dir, base, head)
			if err != nil {
				t.Fatal(err)
			}
			passes, c := planPasses(d, batchPathBytes)
			out := Outcome{Base: base, Head: head}
			cfg := Config{Team: 128, Models: []string{"heimdallm/example/a"}, FileOnly: true, Work: t.TempDir(), Depth: "deep", Budget: 4, Timeout: time.Minute}
			var phases []string
			rn := Runner{Cfg: cfg.forReview(&out), Stage: func(stage string) { phases = append(phases, stage) }}
			rn.Cfg.live.scope(d, passes)
			launch := func(_ context.Context, h harness.Config, _, _, src, _, _ string, goals []string) ([]string, harness.Stats, error) {
				stats := harness.Stats{Workers: len(goals), InputTokens: 30, OutputTokens: 12, CostUSD: .125, ProviderTurns: len(goals)}
				if h.Team != len(goals) || h.Slots > 8 || !h.EvidenceOnly || src == dir {
					t.Error("workspace or slot limit changed")
				}
				if len(phases) == 1 {
					if h.Budget != .4 || len(goals) != 1 || !strings.HasPrefix(goals[0], searchInstructions) || strings.Contains(goals[0], content) {
						t.Error("unexpected initial search")
					}
					if tc.failed {
						return nil, stats, errors.New("failed")
					}
					return []string{tc.plan}, stats, nil
				}
				answers := make([]string, len(goals))
				for i, goal := range goals {
					if strings.Contains(goal, content) != (tc.matched > 0) || strings.Contains(goal, "MissingName") || !strings.Contains(goal, d.Context) || len(goal) > maxEvidencePrompt {
						t.Error("review did not receive only approved evidence")
					}
					answers[i] = `{"checked":["docs/guide.md"],"findings":[]}`
				}
				return answers, stats, nil
			}
			result, err := rn.parallelPasses(t.Context(), dir, base, &out, passes, c, &Report{Base: base, Commit: head, Phase: "done"}, map[string]int{path: 1}, false, func(string) {}, launch)
			s := out.Sources
			if s == nil || s.SearchPlans != 1 || s.Matched != tc.matched || s.SearchUnavailable != tc.unavailable {
				t.Fatalf("lost search diagnostics %+v", s)
			}
			if tc.failed {
				if err == nil || out.CostUSD != .125 || out.Workers != 0 || len(phases) != 1 || out.Coverage.Verified != 0 {
					t.Error("dispatched after incomplete billing")
				}
				return
			}
			if err != nil || !complete(result) || !slices.Equal(phases, []string{"search", "review", "synthesis"}) || out.Coverage.Verified != 1 {
				t.Fatal("review did not complete", err, phases)
			}
			if out.CostUSD != .375 || out.InputTokens != 90 || out.OutputTokens != 36 || out.ProviderTurns != 10 ||
				out.Workers != 8 || len(out.Teams) != 1 || out.Teams[0].Requested != 8 || out.Teams[0].Responded != 8 || out.Teams[0].Usable != 8 || out.Teams[0].CostUSD != .375 {
				t.Error("query confused with reviewer or excluded from usage")
			}
			js, err := json.Marshal(out)
			if err != nil || strings.Contains(string(js), "MissingName") || strings.Contains(string(js), content) || strings.Contains(string(js), "core/units.go") {
				t.Error("transient text or query in outcome")
			}
		})
	}
}

func TestSharedLookupFanoutAndPolicy(t *testing.T) {
	t.Parallel()
	files := replaySnapshot{}
	for i := range 6 {
		files[fmt.Sprintf("ref%d.go", i)] = fmt.Sprintf("value = %d\n", i)
	}
	dir, _, head := replayHistory(t, files, files)
	lib, err := briefing.OpenLibrary(t.Context(), dir, head, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	models := []string{"heimdallm/example/a", "heimdallm/example/b"}
	cfg := Config{Team: 8, Models: models, FileOnly: true, Restricted: true, Depth: "deep", Budget: 5}
	for _, stop := range []bool{false, true} {
		out := &Outcome{Head: head}
		rn := Runner{Cfg: cfg.forReview(out)}
		rn.Cfg.live.library = lib
		checks := 0
		rn.PolicyCurrent = func() bool { checks++; return !stop || checks == 1 }
		work := make([]batchPass, 6)
		for i := range work {
			work[i].search.budget = 1024
			work[i].evidence = fmt.Sprintf("assignment %d", i)
		}
		work[2].diff.OmitExcerpts = true
		run := func(_ context.Context, h harness.Config, _, _, _, _, model string, tasks []string) ([]string, harness.Stats, error) {
			var ids []int
			if model == models[0] {
				ids = []int{0, 3, 5}
			} else {
				ids = []int{1, 4}
			}
			responses := make([]string, len(tasks))
			if len(tasks) != len(ids) || h.Team != len(ids) || h.Budget != .25 {
				t.Error("unbalanced lookup dispatch")
				return nil, harness.Stats{}, errors.New("test failed")
			}
			for i, id := range ids {
				if !strings.Contains(tasks[i], fmt.Sprintf("assignment %d", id)) {
					t.Error("unexpected assignment")
				}
				responses[i] = fmt.Sprintf(`{"lookups":[{"path":"ref%d.go","line":1}]}`, id)
			}
			return responses, harness.Stats{Workers: len(tasks), CostUSD: .125}, nil
		}
		err := rn.prepareLookups(t.Context(), workerInput{}, work, 45, out, func(string) {}, run)
		if stop != (err != nil) || checks != 2 || out.CostUSD != .25 || out.Workers != 0 || len(out.Teams) != 2 || out.Sources == nil ||
			out.Sources.SearchPlans != 5 || out.Sources.Matched != 5 {
			t.Fatalf("bad policy or cost accounting %v", err)
		}
		for i, w := range work {
			if strings.Contains(w.evidence, fmt.Sprintf("value = %d", i)) != (i != 2) || strings.Count(w.evidence, "value = ") > 1 {
				t.Error("crossed pass boundary")
			}
		}
	}
}
