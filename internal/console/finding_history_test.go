package console

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func historyViews(runs ...Run) []runView {
	views := make([]runView, len(runs))
	for i := range runs {
		views[i].Run = &runs[i]
	}
	linkEarlierFindings(views)
	return views
}

func TestEarlierFindingsAreLocalLinksBetweenOriginalIndices(t *testing.T) {
	f := newFeedbackFixture(t)
	early := deltaRun(1, deltaFinding(1, 10), deltaFinding(2, 22))
	early.Feedback = []FindingFeedback{{Index: 1, Outcome: "incorrect", UpdatedAt: *early.FinishedAt}}
	next := deltaRun(2, deltaFinding(2, 32), deltaFinding(1, 10))
	again := deltaRun(3, deltaFinding(1, 10))
	again.Head = next.Head
	current := deltaRun(4, deltaFinding(1, 10), deltaFinding(2, 36))
	current.Findings[1].Title = "Different explanation"
	current.GateConclusion = "failure"
	f.service.mu.Lock()
	f.service.db.Projects = []Project{feedbackProject(7, 45, "demo/shop")}
	f.service.db.Runs = []Run{current, again, next, early}
	before, err := json.Marshal(f.service.db)
	f.service.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	result := f.send(t.Context(), "/api/state", "")
	var state struct{ Runs []runView }
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &state) != nil || len(state.Runs) != 4 {
		t.Fatal("missing state")
	}
	want := [][]earlierFindings{
		{{"run-3", [][2]int{{0, 0}}}, {"run-2", [][2]int{{1, 0}}}},
		{{"run-2", [][2]int{{0, 1}}}},
		{{"run-1", [][2]int{{0, 1}, {1, 0}}}},
		nil,
	}
	for i, r := range state.Runs {
		if !reflect.DeepEqual(r.EarlierFindings, want[i]) {
			t.Fatalf("review %d links %v want %v", i, r.EarlierFindings, want[i])
		}
	}
	data := result.Body.String()
	if strings.Contains(data, "anchorKey") || strings.Contains(data, early.Findings[0].AnchorKey) ||
		state.Runs[0].GateConclusion != "failure" || len(state.Runs[0].Feedback) != 0 || len(state.Runs[3].Feedback) != 1 {
		t.Fatal("private identifier leaked, feedback copied or check changed")
	}
	f.service.mu.Lock()
	after, err := json.Marshal(f.service.db)
	f.service.mu.Unlock()
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("earlierFindings")) {
		t.Fatal("history must not mutate the catalog")
	}
}

func TestEarlierFindingsRespectGapsAndCompetingObservations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		mutate func(*Run)
		linked bool
	}{
		{"clean report", func(r *Run) {}, true},
		{"same finding on other PR", func(r *Run) { r.Number++; r.Findings = []review.Summary{deltaFinding(1, 22)} }, true},
		{"different project", func(r *Run) { r.ProjectID = "1-1"; r.Status = "partial" }, true},
		{"other line", func(r *Run) { r.Findings = []review.Summary{deltaFinding(9, 13)} }, true},
		{"start reused", func(r *Run) { r.Findings = []review.Summary{deltaFinding(9, 10)} }, false},
		{"end reused", func(r *Run) { r.Findings = []review.Summary{deltaFinding(3, 12)} }, false},
		{"repeated source", func(r *Run) { r.Findings = []review.Summary{deltaFinding(1, 13), deltaFinding(1, 14)} }, false},
		{"partial", func(r *Run) { r.Status = "partial" }, false},
		{"unsaved", func(r *Run) { r.UnsavedFindings = 1 }, false},
		{"competing run", func(r *Run) { end := r.CreatedAt.Add(70 * time.Second); r.FinishedAt = &end }, false},
		{"repeated id", func(r *Run) { r.ID = "run-1" }, false},
		{"restriction", func(r *Run) { r.Restricted = true }, false},
		{"renamed", func(r *Run) { r.Repo = "demo/renamed" }, false},
		{"ref", func(r *Run) { r.BaseRef = "release" }, false},
		{"base", func(r *Run) { r.Base = strings.Repeat("e", 40) }, false},
		{"settings", func(r *Run) { r.DiscussionContext = true }, false},
		{"no summary", func(r *Run) { r.SummaryComplete = false }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := deltaRun(3, deltaFinding(1, 12))
			gap := deltaRun(2)
			early := deltaRun(1, deltaFinding(1, 10))
			tc.mutate(&gap)
			result := historyViews(current, gap, early)[0].EarlierFindings
			if (len(result) == 1) != tc.linked || tc.linked && result[0].RunID != early.ID {
				t.Fatalf("unexpected link %v", result)
			}
		})
	}
}

func TestEarlierFindingsSameHeadAndRetention(t *testing.T) {
	t.Parallel()
	first := deltaRun(1, deltaFinding(1, 4), deltaFinding(2, 8))
	rerun := deltaRun(2, deltaFinding(2, 5), deltaFinding(1, 4))
	rerun.Head = first.Head
	expected := []earlierFindings{{first.ID, [][2]int{{1, 0}}}}
	if links := historyViews(rerun, first)[0].EarlierFindings; !reflect.DeepEqual(links, expected) {
		t.Fatalf("a move on an unchanged commit has no reliable identity %v", links)
	}
	runs := make([]Run, maxHistory+1)
	for i := range runs {
		runs[i] = deltaRun(maxHistory+1-i, deltaFinding(7, 14))
	}
	views := historyViews(runs...)
	for i, v := range views {
		if i >= maxHistory-1 {
			if len(v.EarlierFindings) != 0 {
				t.Fatal("link beyond retention")
			}
		} else if len(v.EarlierFindings) != 1 || v.EarlierFindings[0].RunID != runs[i+1].ID {
			t.Fatalf("broken chain at %d", i)
		}
	}
	// Removing an intermediate run rebuilds links using retained evidence.
	reduced := historyViews(runs[0], runs[2])
	if len(reduced[0].EarlierFindings) != 1 || reduced[0].EarlierFindings[0].RunID != runs[2].ID {
		t.Fatal("stale relationship after pruning")
	}
}

func BenchmarkEarlierFindings(b *testing.B) {
	items := make([]review.Summary, review.MaxFindingSummaries)
	for i := range items {
		items[i] = deltaFinding(i+1, i+1)
	}
	runs := make([]Run, maxHistory)
	for i := range runs {
		runs[i] = deltaRun(maxHistory-i, items...)
	}
	b.ReportAllocs()
	var result []runView
	for b.Loop() {
		result = historyViews(runs...)
	}
	bytes, links := 0, 0
	for _, v := range result {
		if v.EarlierFindings == nil {
			continue
		}
		for _, group := range v.EarlierFindings {
			links += len(group.Pairs)
		}
		raw, err := json.Marshal(v.EarlierFindings)
		if err != nil {
			b.Fatal(err)
		}
		bytes += len(raw) + len(`,"earlierFindings":`)
	}
	if links != (maxHistory-1)*review.MaxFindingSummaries {
		b.Fatal("missing comparisons")
	}
	b.ReportMetric(float64(bytes), "wire-bytes/op")
}
