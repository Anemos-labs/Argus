package review

import (
	"context"
	"encoding/json"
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
	passes, c := planPasses(d, true, 0)
	if len(passes) != 1 || c.Paths != 4 || c.Binary != 1 || c.Excluded != 2 || len(passes[0].Files) != 1 || passes[0].Files[0].Path != d.Files[2].Path {
		t.Fatal("unsafe or incomplete evidence reached restricted review")
	}
}

func TestIncompletePassWithholdsItsOwnObservations(t *testing.T) {
	rn := Runner{Cfg: Config{Budget: 4}}
	out := Outcome{Head: "tip", Restricted: true}
	j := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Passes: 2}}
	report, err := rn.reviewPasses(t.Context(), "", "", "base", j, passFixture(2, 13000), &out, func(string) {}, func(_ context.Context, _ Config, _, _, base, head, _ string, _ *Outcome, d *changes.Diff) (*Report, harness.Stats, error) {
		path := d.Files[0].Path
		r := &Report{Phase: "done", Base: base, Commit: head, Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}, Findings: []Finding{{Title: path}}}
		if path == "src/00001.go" {
			r.Phase = "partial"
			r.Counts.Open = 1
		}
		return r, harness.Stats{Workers: 8}, nil
	})
	if err != nil || complete(report) || out.Coverage.Verified != 1 || out.Workers != 16 || len(report.Findings) != 1 || report.Findings[0].Title != "src/00000.go" {
		t.Fatal("incomplete pass contributed findings or clean coverage")
	}
}

func TestBatchPathBudgetPreservesAllEvidence(t *testing.T) {
	d := passFixture(150, 28)
	for i := range d.Files {
		d.Files[i].Path = "src/" + strings.Repeat("a&", 12) + d.Files[i].Path
		d.Pieces[i].Files[0] = d.Files[i]
	}
	passes, c := planPasses(d, true, batchPathBytes)
	if c.Planned < 2 || c.Excluded != 0 {
		t.Fatal("expected multiple fully supplied passes")
	}
	i := 0
	for _, d2 := range passes {
		names := []string{}
		for _, f := range d2.Files {
			if f.Path != d.Files[i].Path {
				t.Fatal("lost or reordered evidence")
			}
			i++
			names = append(names, f.Path)
		}
		raw, _ := json.Marshal(names)
		if len(raw) > batchPathBytes+1 {
			t.Fatalf("path bytes %d", len(raw))
		}
	}
	if i != len(d.Files) {
		t.Fatal("assignment limit lost paths")
	}
}

func TestRegroupDoesNotReconsiderFindingsOrDropPieces(t *testing.T) {
	input, _ := planPasses(passFixture(11, 28), true, batchPathBytes)
	if len(input) != 1 {
		t.Fatal("unexpected initial plan")
	}
	d := input[0]
	if regroup(d, &Report{Phase: "partial", Findings: []Finding{{Title: "observed"}}}) != nil {
		t.Fatal("discarded a retained finding")
	}
	var restored []changes.File
	for _, g := range regroup(d, nil) {
		if len(g.Files) > 4 || len(regroup(g, nil)) != 0 {
			t.Fatal("unbounded retry")
		}
		restored = append(restored, g.Files...)
	}
	if len(restored) != len(d.Files) {
		t.Fatal("split lost pieces")
	}
	for i, file := range restored {
		if file.Path != d.Files[i].Path {
			t.Fatal("split changed evidence order")
		}
	}
	d.Pieces[1].Truncated = true
	if len(regroup(d, nil)) > 0 {
		t.Fatal("incomplete evidence eligible for another review")
	}
}
