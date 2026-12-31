package review

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestPanelPromptsUseTheIntendedSnapshot(t *testing.T) {
	h := newPipelineHistory(t)
	d, err := changes.Read(t.Context(), h.origin, h.fork, h.head)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Team: 8, Depth: "standard", Panel: true, RelatedPaths: []string{"badge.py"}}
	source := panelSource(t.Context(), cfg, h.origin, h.fork, h.head, d, "verified hint")
	seen := map[string]bool{}
	for i := range cfg.Team {
		goal := panelAssignment(Config{}, source, i)
		if seen[goal] {
			t.Fatal("shared assignment")
		}
		seen[goal] = true
		for _, want := range []string{h.head, h.fork, "+2|    return items > 2", "badge.py", "verified hint", "VISIBLE = available(2)", "read-only", panelPerspectives[i]} {
			if !strings.Contains(goal, want) {
				t.Errorf("missing source or focus %q", want)
			}
		}
		if strings.Contains(goal, "STATUS = available(2)") || strings.Contains(goal, h.main) {
			t.Fatal("included another revision")
		}
	}
}

func TestPanelBlindsAndValidatesBeforeSynthesis(t *testing.T) {
	h := newPipelineHistory(t)
	d, err := changes.Read(t.Context(), h.origin, h.fork, h.head)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Team: 8, Depth: "standard", Panel: true}
	n := observation{Path: "quota.py", Line: 2, Category: "correctness", Severity: "medium", Title: "Votes do not establish correctness", Claim: "The quota excludes exactly two items at the minimum.", Fix: "not shared verbatim"}
	votes := map[string]string{}
	for i := range 8 {
		votes[fmt.Sprintf("reviewer-%d", i)] = testNominations(t, n)
	}
	for range 5 {
		goal, err := panelCoordinator(cfg, d, "provided-source", votes)
		if err != nil || strings.Count(goal, n.Claim) != 1 || !strings.Contains(goal, "provided-source") || strings.Contains(goal, n.Fix) || strings.Contains(goal, n.Title) || strings.Contains(goal, "reviewer-") {
			t.Fatal("missing or unblinded evidence", err)
		}
	}
	wrongLine := n
	wrongLine.Line = 1
	for name, modify := range map[string]func(map[string]string){
		"short":          func(m map[string]string) { delete(m, "reviewer-1") },
		"coordinator":    func(m map[string]string) { m["main"] = m["reviewer-1"]; delete(m, "reviewer-1") },
		"not JSON":       func(m map[string]string) { m["reviewer-3"] = "private diagnostic" },
		"unknown file":   func(m map[string]string) { m["reviewer-2"] = `{"checked":["different.go"],"findings":[]}` },
		"no coverage":    func(m map[string]string) { m["reviewer-2"] = `{"checked":[],"findings":[]}` },
		"unchanged line": func(m map[string]string) { m["reviewer-1"] = testNominations(t, wrongLine) },
	} {
		t.Run(name, func(t *testing.T) {
			m := maps.Clone(votes)
			modify(m)
			prompt, err := panelCoordinator(cfg, d, "", m)
			if err == nil || prompt != "" || strings.Contains(err.Error(), "private diagnostic") {
				t.Fatal("unusable worker reached arbitration")
			}
		})
	}
	for k := range votes {
		votes[k] = testNominations(t)
	}
	goal, err := panelCoordinator(cfg, d, "", votes)
	if err != nil || !strings.HasSuffix(goal, "[]\n") {
		t.Error("clean panel rejected")
	}
}

func TestBallotQuorumExcludesCoordinatorsAndDuplicateVotes(t *testing.T) {
	h := newPipelineHistory(t)
	d, err := changes.Read(t.Context(), h.origin, h.fork, h.head)
	if err != nil {
		t.Fatal(err)
	}
	n := observation{Path: "quota.py", Line: 2, Category: "correctness", Severity: "high", Title: "Quota excludes minimum", Claim: "Two items should qualify but the minimum quota is excluded.", Fix: "Include equality."}
	other := n
	other.Title, other.Claim = "Sorting order", "Requested quantity ordering must preserve original relative placement."
	votes := map[string]string{"main": testNominations(t, n)}
	for i := range 8 {
		votes[fmt.Sprint(i)] = testNominations(t)
	}
	votes["0"] = testNominations(t, n, n, n)
	votes["1"] = testNominations(t, other)
	for _, tc := range []struct {
		depth     string
		agree     int
		confirmed bool
	}{{"standard", 1, false}, {"standard", 2, true}, {"deep", 2, false}, {"deep", 3, true}} {
		if tc.agree >= 2 {
			votes["2"] = testNominations(t, n)
		}
		if tc.agree >= 3 {
			votes["3"] = testNominations(t, n)
		}
		r, err := assemble(Config{Depth: tc.depth, Team: 8}, h.fork, h.head, d, votes)
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Confirms != tc.agree || (r.Counts.Confirmed == 1) != tc.confirmed {
			t.Fatalf("quorum %v failed", tc)
		}
	}
}
