package review

import (
	"context"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestReviewPassExclusionsCountPaths(t *testing.T) {
	// One path fails twice, then has a good section. A different split path
	// succeeds in both passes. A third path is excluded during planning.
	d := passFixture(3, 13000)
	for i, n := range []int{3, 2, 0} {
		section := d.Pieces[i]
		d.Pieces[i].Truncated = true
		for range n {
			d.Pieces[i].Segments = append(d.Pieces[i].Segments, section)
		}
	}
	rn := Runner{}
	out := Outcome{Head: "tip", Restricted: true}
	j := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Passes: 5}}
	var snapshots []*ReviewCoverage
	progress := func(string) { snapshots = append(snapshots, out.Coverage) }
	run := func(_ context.Context, _ Config, _, _, base, head, _ string, _ *Outcome, _ *changes.Diff) (*Report, harness.Stats, error) {
		switch len(snapshots) {
		case 1:
			return nil, harness.Stats{}, ErrEvidenceDiff
		case 2:
			return nil, harness.Stats{}, ErrEvidenceData
		}
		counts := Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}
		return &Report{Phase: "done", Base: base, Commit: head, Counts: counts}, harness.Stats{Workers: 8}, nil
	}
	report, err := rn.reviewPasses(t.Context(), "", "", "base", j, d, &out, progress, run)
	if err != nil || report == nil || complete(report) || len(snapshots) != 5 || out.Workers != 24 {
		t.Fatalf("unexpected section results %+v, error %v", out.Coverage, err)
	}
	for i, before := range snapshots {
		if before.Excluded != min(i+1, 2) || before.Verified != 0 {
			t.Fatalf("before pass %d, got %+v", i+1, before)
		}
	}
	if c := out.Coverage; c.Paths != 3 || c.Excluded != 2 || c.Verified != 1 || c.Started != 5 {
		t.Fatalf("section totals %+v", c)
	}
}

func TestParallelPassExclusionsCountPaths(t *testing.T) {
	h, _, out := evidenceHistory(t)
	cfg := evidenceConfig(t.TempDir())
	cfg.Models = []string{"heimdallm/example/a"}
	rn := Runner{Cfg: cfg}
	out.Restricted, out.Head = true, h.head
	// Force both packets to fail evidence validation before any launch.
	out.Map.Head = ""
	d := passFixture(2, 100)
	section := d.Pieces[0]
	d.Pieces[0].Truncated = true
	d.Pieces[0].Segments = []changes.Diff{section, section}
	passes, coverage := planPasses(d, true, batchPathBytes)
	if len(passes) != 2 || len(passes[1].Files) != 2 {
		t.Fatal("expected a split file followed by a shared packet")
	}
	remaining := map[string]int{d.Files[0].Path: 2, d.Files[1].Path: 1}
	launch := func(context.Context, harness.Config, string, string, string, string, string, []string) ([]string, harness.Stats, error) {
		t.Fatal("invalid evidence reached the launcher")
		return nil, harness.Stats{}, nil
	}
	combined := &Report{Base: h.fork, Commit: h.head, Phase: "done"}
	report, err := rn.parallelPasses(t.Context(), h.origin, h.fork, &out, passes, coverage, combined, remaining, false, func(string) {}, launch)
	if err != nil || report == nil || report.Phase != "partial" {
		t.Fatalf("expected incomplete review, error %v", err)
	}
	if c := out.Coverage; !c.Parallel || c.Paths != 2 || c.Excluded != 2 || c.Verified != 0 || c.Started != 0 {
		t.Fatalf("batch exclusions %+v", c)
	}
}

func TestContextAloneCostsNoPassButIsStillScreened(t *testing.T) {
	d := passFixture(1, 18000)
	section := d.Pieces[0]
	tail := section
	tail.ContextOnly = true
	tail.Context = strings.Repeat("c", 9000)
	d.Pieces[0].Truncated = true
	d.Pieces[0].Segments = []changes.Diff{section, tail}
	passes, c := planPasses(d, true, batchPathBytes)
	if len(passes) != 1 || c.Excluded != 0 || len(passes[0].Context) != len(section.Context) {
		t.Fatal("unchanged fragment consumed an assignment")
	}
	d.Pieces[0].Segments[1].Context = "token = example"
	if passes, c := planPasses(d, true, batchPathBytes); len(passes) > 0 || c.Excluded != 1 {
		t.Fatal("skipping context disabled whole-file screening")
	}
}
