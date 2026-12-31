package review

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestReviewOmissionsStayLocal(t *testing.T) {
	d := passFixture(82, 8)
	d.Pieces = d.Pieces[:79]
	d.BinaryFiles, d.Partial = 3, true
	for i := 79; i < len(d.Files); i++ {
		d.Files[i].Omission = "binary"
	}
	for i := range d.Pieces {
		d.Pieces[i].Context = "token = synthetic-private-marker"
	}
	// A filtered context-only section still withholds its whole path.
	part := d.Pieces[0]
	part.ContextOnly = true
	d.Pieces[0].Truncated = true
	d.Pieces[0].Segments = []changes.Diff{{Context: "visible"}, part}
	d.Pieces[1].Truncated = true
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 0 || c.Excluded != 79 || c.Binary != 3 || len(c.Omissions) != 82 {
		t.Fatal("incomplete omission ledger")
	}
	for i, f := range d.Files {
		reason := "withheld"
		if i == 1 {
			reason = "incomplete"
		} else if i >= 79 {
			reason = "binary"
		}
		if !slices.Contains(c.Omissions, ReviewOmission{Path: f.Path, Reason: reason}) {
			t.Fatalf("missing %s reason for path %d", reason, i)
		}
	}
	data, err := json.Marshal(c)
	if err != nil || strings.Contains(string(data), "synthetic-private-marker") ||
		!strings.Contains(string(data), `"omissions":[{"path":"src/00079.go","reason":"binary"}`) {
		t.Fatal("unexpected local omission payload")
	}
	out := savedReportExample()
	out.Coverage = &c
	for _, mode := range []string{"summary", "findings"} {
		body, _, _, err := GitHubReportBody("o/r", 3, out, mode)
		if err != nil || strings.Contains(body, "src/000") || strings.Contains(c.description(), "src/000") {
			t.Fatal("public report disclosed local omission paths")
		}
	}
}

func TestReviewOmissionsSeparateFixturesFromBinaries(t *testing.T) {
	d := passFixture(2, 16)
	d.Pieces = d.Pieces[:1]
	d.BinaryFiles, d.Partial = 1, true
	d.Files[1].Omission = "binary"
	rn := Runner{Cfg: Config{FileOnly: true, FixturePaths: []string{"src/**"}}}
	job := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Restricted: true}}
	out := Outcome{Restricted: true}
	_, err := rn.reviewPasses(t.Context(), "", "", "base", job, d, &out, func(string) {}, nil)
	want := []ReviewOmission{{Path: d.Files[1].Path, Reason: "binary"}}
	if err != nil || out.Coverage.Fixtures != 1 || out.Coverage.Paths != 1 || !slices.Equal(out.Coverage.Omissions, want) {
		t.Fatal("fixture filtering misidentified a binary path")
	}
	d.InventoryComplete = false
	if _, c := planPasses(d, 0); len(c.Omissions) != 0 {
		t.Fatal("attributed a binary path without a complete inventory")
	}
}

func TestReviewOmissionsFinalLedger(t *testing.T) {
	d := passFixture(4, 13000)
	job := webhook.Job{Reason: "manual", Approval: &webhook.Approval{Passes: 3}}
	out := Outcome{Head: "tip", Restricted: true}
	var snapshots []*ReviewCoverage
	progress := func(string) { snapshots = append(snapshots, out.Coverage) }
	run := func(_ context.Context, _ Config, _, _, base, head, _ string, _ *Outcome, _ *changes.Diff) (*Report, harness.Stats, error) {
		if len(snapshots) == 2 {
			return nil, harness.Stats{}, ErrEvidenceData
		}
		r := &Report{Phase: "done", Base: base, Commit: head, Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}}
		if len(snapshots) == 3 {
			r.Phase = "partial"
		}
		return r, harness.Stats{}, nil
	}
	rn := Runner{}
	_, err := rn.reviewPasses(t.Context(), "", "", "base", job, d, &out, progress, run)
	want := []ReviewOmission{
		{Path: d.Files[1].Path, Reason: "incomplete"},
		{Path: d.Files[2].Path, Reason: "unverified"},
		{Path: d.Files[3].Path, Reason: "unverified"},
	}
	if err != nil || len(snapshots) != 3 || out.Coverage.Verified != 1 || !slices.Equal(out.Coverage.Omissions, want) ||
		len(snapshots[1].Omissions) != 0 || !slices.Equal(snapshots[2].Omissions, want[:1]) {
		t.Fatal("lost a stopped or incomplete path, or mutated an earlier snapshot")
	}
}

func TestReviewOmissionsScreenedAndBounded(t *testing.T) {
	d := passFixture(110, 8)
	for i, path := range []string{"../outside", "token=synthetic", "x\ny", "<tag>", strings.Repeat("x", 513)} {
		d.Files[i].Path = path
		d.Pieces[i].Files[0].Path = path
	}
	for i := range d.Pieces {
		d.Pieces[i].Truncated = true
	}
	_, c := planPasses(d, 0)
	if c.Excluded != 110 || len(c.Omissions) != 100 {
		t.Fatal("bounded details changed coverage counts")
	}
	for i, item := range c.Omissions {
		if item.Path != d.Files[i+5].Path || item.Reason != "incomplete" {
			t.Fatal("unsafe or misordered omission")
		}
	}
}
