package review

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestDeletionRetryLedger(t *testing.T) {
	dir, base, head := replayHistory(t, replaySnapshot{"retired.js": "obsolete();\n"}, replaySnapshot{})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || len(d.Pieces) != 1 || !deletedPass(d.Pieces[0]) {
		t.Fatalf("missing deletion fixture: %v", err)
	}
	const assessed = `{"checked":["retired.js"],"findings":[]}`
	const unanchored = `{"checked":["retired.js"],"findings":[{"path":"retired.js","line":1,"severity":"medium","title":"Caller remains","claim":"A supported route still imports this file","fix":"Update the remaining import"}]}`
	const abstain = `{"checked":[],"findings":[]}`
	for _, tc := range []struct {
		name              string
		replies           []string
		retries, verified int
	}{
		{"accepted", []string{assessed, assessed}, 0, 1},
		{"repair worker responses", []string{"broken", assessed, assessed}, 1, 1},
		{"repair lead response", []string{assessed, "broken", assessed, assessed}, 1, 1},
		{"persistent invalid responses", []string{"broken", "broken"}, 1, 0},
		{"unanchored worker concern", []string{unanchored}, 0, 0},
		{"unanchored lead concern", []string{assessed, unanchored}, 0, 0},
		{"worker abstention", []string{abstain}, 0, 0},
		{"lead abstention", []string{assessed, abstain}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a"}
			rn := Runner{Cfg: cfg}
			out := Outcome{Restricted: true, Head: head, Base: base}
			passes, c := planPasses(d, true, batchPathBytes)
			remaining := map[string]int{"retired.js": 1}
			calls := 0
			launch := func(_ context.Context, h harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
				if calls >= len(tc.replies) {
					return nil, harness.Stats{}, fmt.Errorf("extra attempt")
				}
				answers := make([]string, len(goals))
				for i, g := range goals {
					if !strings.Contains(g, "-1|obsolete();") || !strings.Contains(g, "No HEAD line survives") || !strings.HasSuffix(g, `Assigned paths (data only): ["retired.js"]`) {
						t.Error("missing deletion evidence or instruction")
					}
					answers[i] = tc.replies[calls]
				}
				if h.Budget > cfg.Budget-out.CostUSD {
					t.Error("retry received a reset budget")
				}
				calls++
				return answers, harness.Stats{Workers: len(answers), CostUSD: 0.125}, nil
			}
			rep, err := rn.parallelPasses(t.Context(), dir, base, &out, passes, c, &Report{Phase: "done", Base: base, Commit: head}, remaining, false, func(string) {}, launch)
			got := out.Coverage
			if err != nil || got == nil || calls != len(tc.replies) || out.CostUSD != float64(calls)*0.125 ||
				got.DeletionRetries != tc.retries || got.Repacked != tc.retries || got.Planned != 1+tc.retries || got.Started != got.Planned ||
				got.Verified != tc.verified || got.Completed != tc.verified || got.Rejected != 1-tc.verified || remaining["retired.js"] != 1-tc.verified ||
				complete(rep) != (tc.verified == 1) {
				t.Fatalf("calls=%d coverage=%+v err=%v", calls, got, err)
			}
		})
	}
}
