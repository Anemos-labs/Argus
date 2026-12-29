package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/harness"
)

func TestBatchRegroupRejectedPassOnce(t *testing.T) {
	h, _, initial := evidenceHistory(t)
	for _, tc := range []struct {
		name      string
		completed int
	}{
		{"both recover", 2},
		{"one recovers", 1},
		{"persistent failure", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a"}
			rn := Runner{Cfg: cfg}
			out := initial
			out.Head, out.Restricted = h.head, true
			d := passFixture(8, 20)
			passes, c := planPasses(d, true, batchPathBytes)
			if len(passes) != 1 || len(passes[0].Pieces) != 8 {
				t.Fatal("pass lost its original pieces")
			}
			remaining := map[string]int{}
			for _, f := range d.Files {
				remaining[f.Path] = 1
			}
			calls := 0
			launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
				calls++
				if calls > 3 {
					t.Error("regrouped pass retried again")
					return nil, harness.Stats{}, fmt.Errorf("unexpected extra attempt")
				}
				answers := make([]string, len(goals))
				for i, goal := range goals {
					var paths []string
					for _, f := range d.Files {
						if strings.Contains(goal, f.Path) {
							paths = append(paths, f.Path)
						}
					}
					if calls == 1 && len(paths) != 8 || calls > 1 && len(paths) != 4 {
						t.Errorf("attempt %d assigned %d paths", calls, len(paths))
					}
					answers[i] = "invalid"
					if calls > 1 && (tc.completed == 2 || tc.completed == 1 && strings.Contains(goal, d.Files[0].Path)) {
						checked, _ := json.Marshal(paths)
						answers[i] = fmt.Sprintf(`{"checked":%s,"findings":[]}`, checked)
					}
				}
				return answers, harness.Stats{Workers: len(answers)}, nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), cfg.Timeout)
			defer cancel()
			result, err := rn.parallelPasses(ctx, h.origin, h.fork, &out, passes, c, &Report{Phase: "done", Base: h.fork, Commit: h.head}, remaining, false, func(string) {}, launch)
			got := out.Coverage
			want := 4 * tc.completed
			if err != nil || result == nil || got == nil || got.Repacked != 1 || got.Started != 3 || got.Planned != 3 ||
				got.Completed != tc.completed || got.Rejected != 2-tc.completed || got.Verified != want || got.Paths != 8 ||
				len(result.Changes) != want || complete(result) != (want == 8) || want < 8 && result.Phase != "partial" {
				t.Fatalf("coverage %+v, calls %d, error %v", got, calls, err)
			}
			for i, f := range d.Files {
				if (remaining[f.Path] == 0) != (i < want) {
					t.Fatal("unverified path credited or successful path lost")
				}
			}
		})
	}
}
