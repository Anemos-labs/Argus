package console

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/review"
)

func deltaFinding(key, line int) review.Summary {
	return review.Summary{
		AnchorKey: fmt.Sprintf("%032x", key), Title: "Generated example", Category: "behavior",
		Severity: "medium", Confirms: 3, Path: "demo/labels.go", Line: line,
	}
}

func deltaRun(n int, findings ...review.Summary) Run {
	created := time.Unix(1700000000+int64(n*60), 0).UTC()
	end := created.Add(time.Second)
	return Run{
		ID: fmt.Sprintf("run-%d", n), ProjectID: "7-45", Number: 19, Repo: "demo/shop",
		Depth: "standard", Team: 8, CreatedAt: created, FinishedAt: &end,
		Outcome: review.Outcome{
			Head: fmt.Sprintf("%040x", n+1000), Base: strings.Repeat("d", 40), BaseRef: "main",
			Status: "completed", SummaryComplete: true, Findings: append([]review.Summary{}, findings...),
		},
	}
}

func TestFindingDeltaExactMovedAndOneSided(t *testing.T) {
	before := deltaRun(1, deltaFinding(2, 12), deltaFinding(3, 18), deltaFinding(1, 5), deltaFinding(6, 20))
	after := deltaRun(2, deltaFinding(1, 5), deltaFinding(2, 15), deltaFinding(4, 17), deltaFinding(5, 20))
	after.Findings[0].Title, after.Findings[0].Severity = "Updated wording", "high"
	after.Findings[1].Severity = "critical"
	before.Feedback = []FindingFeedback{{Index: 2, Outcome: "helpful", UpdatedAt: *before.FinishedAt}}
	before.Posted, after.Posted = 4, 0
	runs := []Run{after, before}
	original, _ := json.Marshal(runs)
	got := CompareFindings(runs, after.ID)
	zero, two := 0, 2
	want := FindingDelta{
		State: "available", PriorRunID: before.ID,
		Current: []FindingMatch{
			{Index: 0, State: "same_anchor", PriorIndex: &two},
			{Index: 1, State: "possible_move", PriorIndex: &zero},
			{Index: 2, State: "new"},
			{Index: 3, State: "needs_recheck"},
		},
		PriorOnly: []int{1}, RecheckPrior: []int{3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected stored indices or states: %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil || !strings.Contains(string(raw), `"priorIndex":0`) {
		t.Fatal("index zero was lost")
	}
	for _, value := range []string{before.Repo, before.Head, before.Findings[0].AnchorKey, before.Findings[0].Path,
		before.Findings[0].Title, "helpful", "fixed", "resolved"} {
		if strings.Contains(string(raw), value) {
			t.Fatal("comparison contains private context, a vote or an unjustified resolution")
		}
	}
	*got.Current[0].PriorIndex, got.PriorOnly[0], got.RecheckPrior[0] = 99, 99, 99
	again := CompareFindings(runs, after.ID)
	final, _ := json.Marshal(runs)
	if !reflect.DeepEqual(again, want) || !slices.Equal(original, final) {
		t.Fatal("comparison mutated input or reused mutable output")
	}
}

func TestFindingDeltaAmbiguousPairs(t *testing.T) {
	a, moved, b := deltaFinding(1, 1), deltaFinding(1, 10), deltaFinding(2, 1)
	c := deltaFinding(2, 10)
	b.Category = "different"
	for _, tc := range []struct {
		name      string
		now, then []review.Summary
	}{
		{"repeated line", []review.Summary{a, moved}, []review.Summary{a}},
		{"repeated and reordered", []review.Summary{a, moved}, []review.Summary{moved, a}},
		{"changed source or category in place", []review.Summary{a}, []review.Summary{b}},
		{"two categories on one line", []review.Summary{a, b}, []review.Summary{a}},
		{"occupied move destination", []review.Summary{moved}, []review.Summary{a, c}},
		{"swapped anchors", []review.Summary{moved, b}, []review.Summary{a, c}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 2 {
				now, then := deltaRun(2, tc.now...), deltaRun(1, tc.then...)
				d := CompareFindings([]Run{now, then}, now.ID)
				if d.State != "available" || len(d.PriorOnly) != 0 || len(d.RecheckPrior) != len(then.Findings) || len(d.Current) != len(now.Findings) {
					t.Fatalf("ambiguous history misclassified: %+v", d)
				}
				for i, m := range d.Current {
					if m.Index != i || m.State != "needs_recheck" || m.PriorIndex != nil {
						t.Fatalf("ambiguous anchors were paired: %+v", m)
					}
				}
				tc.now, tc.then = tc.then, tc.now
			}
		})
	}
}

// Enumerate every pair of reports formed by two possible observations at
// two line numbers. This includes every combination of repeats, conflicting
// coordinates, moves, swaps and omissions in this small domain.
func TestFindingDeltaSymmetricPartition(t *testing.T) {
	var reports [16][]review.Summary
	for mask := range reports {
		for bit := range 4 {
			if mask&(1<<bit) != 0 {
				reports[mask] = append(reports[mask], deltaFinding(1+bit/2, 1+bit%2))
			}
		}
	}
	compare := func(a, b int) FindingDelta {
		now, old := deltaRun(2, reports[a]...), deltaRun(1, reports[b]...)
		return CompareFindings([]Run{now, old}, now.ID)
	}
	for a := range reports {
		for b := range reports {
			d, reverse := compare(a, b), compare(b, a)
			if d.State != "available" || len(d.Current) != len(reports[a]) {
				t.Fatalf("missing rows for %d vs %d", a, b)
			}
			seen := make([]int, len(reports[b]))
			for _, j := range d.PriorOnly {
				seen[j]++
				if reverse.Current[j].State != "new" {
					t.Fatalf("asymmetric omission for %d vs %d", a, b)
				}
			}
			for _, j := range d.RecheckPrior {
				seen[j]++
				if reverse.Current[j].State != "needs_recheck" {
					t.Fatalf("asymmetric ambiguity for %d vs %d", a, b)
				}
			}
			for i, m := range d.Current {
				if m.Index != i || (m.PriorIndex != nil) != (m.State == "same_anchor" || m.State == "possible_move") {
					t.Fatalf("invalid index or pairing for %d vs %d", a, b)
				}
				if m.PriorIndex == nil {
					continue
				}
				j := *m.PriorIndex
				seen[j]++
				back := reverse.Current[j]
				if back.PriorIndex == nil || *back.PriorIndex != i || back.State != m.State ||
					reports[a][i].AnchorKey != reports[b][j].AnchorKey {
					t.Fatalf("asymmetric match for %d vs %d", a, b)
				}
			}
			for _, n := range seen {
				if n != 1 {
					t.Fatalf("prior finding appeared %d times for %d vs %d", n, a, b)
				}
			}
		}
	}
}

func TestFindingDeltaCompleteEmptyAndRestricted(t *testing.T) {
	for _, restricted := range []bool{true, false} {
		old := deltaRun(1, deltaFinding(1, 4))
		empty := deltaRun(2)
		next := deltaRun(3, deltaFinding(1, 4))
		old.Restricted, empty.Restricted, next.Restricted = restricted, restricted, restricted
		runs := []Run{next, empty, old}
		d := CompareFindings(runs, empty.ID)
		if d.State != "available" || d.PriorRunID != old.ID || !slices.Equal(d.PriorOnly, []int{0}) || len(d.Current) != 0 {
			t.Fatalf("omitted finding must remain visible for verification: %+v", d)
		}
		d = CompareFindings(runs, next.ID)
		if d.PriorRunID != empty.ID || !reflect.DeepEqual(d.Current, []FindingMatch{{Index: 0, State: "new"}}) {
			t.Fatalf("must compare to immediately preceding distinct revision only: %+v", d)
		}
	}
}

func TestFindingDeltaBarriers(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		change      func(*Run)
	}{
		{"legacy", "incomplete", func(r *Run) { r.SummaryComplete = false }},
		{"partial", "incomplete", func(r *Run) { r.Status = "partial" }},
		{"failed after publication", "incomplete", func(r *Run) { r.Status, r.Posted = "failed", 1 }},
		{"canceled", "incomplete", func(r *Run) { r.Status = "canceled" }},
		{"skipped", "incomplete", func(r *Run) { r.Status = "skipped" }},
		{"unfinished", "incomplete", func(r *Run) { r.FinishedAt = nil }},
		{"unresolved", "incomplete", func(r *Run) { r.Unresolved = 1 }},
		{"partial map", "incomplete", func(r *Run) { r.Map = &codemap.Report{Partial: true} }},
		{"missing list", "incomplete", func(r *Run) { r.Findings = nil }},
		{"oversize", "incomplete", func(r *Run) { r.Findings = make([]review.Summary, review.MaxFindingSummaries+1) }},
		{"no key", "incomplete", func(r *Run) { r.Findings[0].AnchorKey = "" }},
		{"public marker", "incomplete", func(r *Run) { r.Findings[0].AnchorKey = strings.Repeat("a", 16) }},
		{"invalid key", "incomplete", func(r *Run) { r.Findings[0].AnchorKey = strings.Repeat("x", 32) }},
		{"no quorum", "incomplete", func(r *Run) { r.Findings[0].Confirms = 1 }},
		{"no line", "incomplete", func(r *Run) { r.Findings[0].Line = 0 }},
		{"missing base", "unavailable", func(r *Run) { r.Base = "" }},
		{"missing branch", "unavailable", func(r *Run) { r.BaseRef = "" }},
		{"short head", "unavailable", func(r *Run) { r.Head = "abcdefg" }},
		{"zero head", "unavailable", func(r *Run) { r.Head = strings.Repeat("0", 40) }},
		{"different repo", "scope_changed", func(r *Run) { r.Repo = "demo/store" }},
		{"different base", "scope_changed", func(r *Run) { r.Base = strings.Repeat("f", 40) }},
		{"target change", "scope_changed", func(r *Run) { r.BaseRef = "Main" }},
		{"restricted", "scope_changed", func(r *Run) { r.Restricted = true }},
		{"team", "profile_changed", func(r *Run) { r.Team++ }},
		{"depth", "profile_changed", func(r *Run) { r.Depth = "deep" }},
		{"earlier code", "profile_changed", func(r *Run) { r.EarlierCode = true }},
		{"discussion context", "profile_changed", func(r *Run) { r.DiscussionContext = true }},
		{"merged discussions", "profile_changed", func(r *Run) { r.MergedDiscussions = true }},
		{"panel", "profile_changed", func(r *Run) { r.Panel = true }},
		{"models", "profile_changed", func(r *Run) { r.Models = []string{"heimdallm/demo/model"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := range 2 {
				f := deltaFinding(1, 3)
				runs := []Run{deltaRun(3, f), deltaRun(2, f), deltaRun(1, f)}
				tc.change(&runs[i])
				d := CompareFindings(runs, runs[0].ID)
				if d.State != tc.state || d.PriorRunID != "" || len(d.Current)+len(d.PriorOnly)+len(d.RecheckPrior) != 0 {
					t.Fatalf("invalid comparison at index %d: %+v", i, d)
				}
			}
		})
	}
}

func TestFindingDeltaAdmissionOrderAndRetention(t *testing.T) {
	now := deltaRun(5)
	rerun, otherOrg, otherPR, older := deltaRun(4), deltaRun(3), deltaRun(2), deltaRun(1)
	rerun.Head = now.Head
	otherOrg.ProjectID, otherPR.Number = "8-45", now.Number+1
	newer := deltaRun(6)
	runs := []Run{newer, now, rerun, otherOrg, otherPR, older}
	if d := CompareFindings(runs, now.ID); d.PriorRunID != older.ID {
		t.Fatalf("future run, rerun or unrelated project/PR affected baseline: %+v", d)
	}
	if d := CompareFindings(runs[:5], now.ID); d.State != "no_baseline" || d.PriorRunID != "" {
		t.Fatal("missing baseline must not mark all findings new")
	}
	if d := CompareFindings([]Run{now, newer}, now.ID); d.State != "unavailable" {
		t.Fatal("out-of-order future result admitted as a baseline")
	}
	if d := CompareFindings(runs, "unknown"); d.State != "unavailable" {
		t.Fatal("unknown run admitted")
	}
	runs = []Run{deltaRun(maxHistory + 1)}
	for n := maxHistory; n > 1; n-- {
		r := deltaRun(n)
		r.Number++
		runs = append(runs, r)
	}
	runs = append(runs, older)
	if d := CompareFindings(runs, runs[0].ID); d.State != "no_baseline" {
		t.Fatal("comparison expanded the catalog retention bound")
	}
	runs[1].FinishedAt = nil
	if d := CompareFindings(runs, runs[0].ID); d.PriorRunID != older.ID {
		t.Fatal("an unrelated active job used a retained-history slot")
	}
}

func TestFindingDeltaCatalogRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if _, err := load(dir); err != nil {
		t.Fatal(err)
	}
	p := feedbackProject(7, 45, "demo/shop")
	f := deltaFinding(1, 4)
	legacy := deltaRun(1, f)
	legacy.SummaryComplete, legacy.Findings[0].AnchorKey = false, ""
	legacy.Findings[0].SupportingModels = []string{"synthetic"}
	legacy.Feedback = []FindingFeedback{{Index: 0, Outcome: "helpful", UpdatedAt: *legacy.FinishedAt}}
	oldJSON, err := json.Marshal(legacy)
	if err != nil || strings.Contains(string(oldJSON), "summaryComplete") || strings.Contains(string(oldJSON), "anchorKey") {
		t.Fatal("legacy entries must retain their original shape")
	}
	previous, current := deltaRun(2, f), deltaRun(3, f)
	for _, run := range []*Run{&previous, &current} {
		run.Restricted = true
		run.Head, run.Base = strings.Repeat("1", 24)+run.Head, strings.Repeat("2", 24)+run.Base
	}
	db := catalog{Version: 1, Projects: []Project{p}, Runs: []Run{current, previous, legacy}}
	if err := db.save(dir); err != nil {
		t.Fatal(err)
	}
	read, err := load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read.Runs, db.Runs) {
		t.Fatal("persistence changed the private summaries or legacy fields")
	}
	if d := CompareFindings(read.Runs, current.ID); d.PriorRunID != previous.ID || len(d.Current) != 1 || d.Current[0].State != "same_anchor" {
		t.Fatal("restricted comparison lost its private key after reload")
	}
	if d := CompareFindings(read.Runs, previous.ID); d.PriorRunID != "" || d.State == "available" {
		t.Fatal("a legacy record became eligible after reload")
	}
}

// The retained catalog can contain 200 finished reviews of up to 100
// summaries each. Exercise both the history scan and full-size comparison.
func BenchmarkCompareFindings(b *testing.B) {
	findings := make([]review.Summary, review.MaxFindingSummaries)
	for i := range findings {
		findings[i] = deltaFinding(i+1, i+1)
	}
	runs := make([]Run, maxHistory)
	for i := range runs {
		runs[i] = deltaRun(maxHistory-i, findings...)
		if i > 0 && i+1 < len(runs) {
			runs[i].Number++
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		d := CompareFindings(runs, runs[0].ID)
		if d.PriorRunID != runs[len(runs)-1].ID || len(d.Current) != len(findings) {
			b.Fatal("full comparison was skipped")
		}
	}
}
