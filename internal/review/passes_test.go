package review

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func passFixture(n, size int) changes.Diff {
	d := changes.Diff{InventoryComplete: true}
	for i := range n {
		f := changes.File{Path: fmt.Sprintf("src/%05d.go", i)}
		d.Files = append(d.Files, f)
		d.Pieces = append(d.Pieces, changes.Diff{InventoryComplete: true, Files: []changes.File{f}, Context: strings.Repeat("x", size)})
	}
	return d
}

func TestPassInventoryAndBudget(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		models                             []string
		passes, n, size, started, verified int
		budget                             float64
	}{
		{"many tiny changes", nil, 1, 1603, 8, 1, 1603, 4},
		{"default Astra", nil, 0, 3, 13000, 1, 1, 4},
		{"operator Astra", nil, 3, 3, 13000, 3, 3, 4},
		{"paid full", []string{"heimdallm/sample/a"}, 0, 3, 13000, 3, 3, 1},
		{"paid balance", []string{"heimdallm/sample/a"}, 0, 3, 13000, 2, 2, 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rn := Runner{Cfg: Config{Models: tc.models, Budget: tc.budget}}
			out := Outcome{Head: "tip", Restricted: true}
			j := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Passes: tc.passes}}
			var views []*ReviewCoverage
			var calls int
			rep, err := rn.reviewPasses(t.Context(), "", "", "base", j, passFixture(tc.n, tc.size), &out, func(string) { views = append(views, out.Coverage) }, func(_ context.Context, cfg Config, _, _, base, head, _ string, part *Outcome, d *changes.Diff) (*Report, harness.Stats, error) {
				if !cfg.Restricted || d.Truncated || len(d.Context) > maxEvidenceDiff {
					t.Fatal("lost restricted evidence boundary")
				}
				var cost float64
				if len(cfg.Models) > 0 {
					if cfg.Budget != tc.budget-float64(calls)*.25 {
						t.Fatalf("got budget %v", cfg.Budget)
					}
					cost = .25
				}
				calls++
				part.Teams = []TeamEvidence{{Model: "example", Requested: 8, InputTokens: 42, CostUSD: cost}}
				n := len(d.Files)
				return &Report{Phase: "done", Base: base, Commit: head, Counts: Counts{Files: n, Shards: n, Mapped: n, Hunted: n}}, harness.Stats{Workers: 8, InputTokens: 42, CostUSD: cost}, nil
			})
			if err != nil || calls != tc.started || out.Coverage.Verified != tc.verified || out.Coverage.Paths != tc.n || complete(rep) != (tc.verified == tc.n) || out.InputTokens != 42*calls || out.Teams[0].Requested != 8*calls || views[0].Verified != 0 {
				t.Fatalf("unexpected result %+v error %v", out.Coverage, err)
			}
		})
	}
}
func TestRestrictedPassCoverageKeepsOmissionsVisible(t *testing.T) {
	d := passFixture(4, 20)
	d.Pieces[0].Context = "token = example"
	d.Pieces[1].Truncated = true
	d.Pieces = d.Pieces[:3]
	d.BinaryFiles = 1
	d.Partial = true
	passes, c := planPasses(d, true)
	if len(passes) != 1 || c.Paths != 4 || c.Binary != 1 || c.Excluded != 2 || len(passes[0].Files) != 1 || passes[0].Files[0].Path != d.Files[2].Path {
		t.Fatal("unsafe or incomplete evidence reached restricted review")
	}
}
