package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/policy"
)

func testNominations(t *testing.T, suggestions ...observation) string {
	t.Helper()
	if suggestions == nil {
		suggestions = []observation{}
	}
	data, err := json.Marshal(ballot{Checked: []string{"dates.go", "quota.py"}, Findings: suggestions})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func teamBallots(t *testing.T) (Config, map[string]string) {
	t.Helper()
	cfg := Config{Team: 8, Depth: "standard", Models: []string{"heimdallm/example/alder", "heimdallm/example/linen", "heimdallm/example/indigo"}}
	limit := observation{Path: "quota.py", Line: 7, Severity: "medium", Category: "correctness", Title: "Drops orders at the quota boundary", Claim: "The quota calculation excludes orders exactly equal to the customer limit.", Fix: "Include equality."}
	date := observation{Path: "dates.go", Line: 2, Severity: "high", Category: "policy", Title: "Counts the expiry date as active", Claim: "Plans ending today must expire at midnight but the expiry date is still active.", Fix: "Compare dates strictly."}
	other := limit
	other.Title = "Minimum quota rejects equal orders"
	m := map[string]string{
		"m1/main": testNominations(t, limit, limit), "m2/main": testNominations(t, other), "m3/main": testNominations(t, date),
		"m1/w1": testNominations(t, limit), "m1/w2": testNominations(t, limit), "m1/w3": testNominations(t),
		"m2/w1": testNominations(t, other), "m2/w2": testNominations(t), "m2/w3": testNominations(t),
		"m3/w1": testNominations(t, date), "m3/w2": testNominations(t, date),
	}
	return cfg, m
}

func TestMixedCoordinatorsCannotVote(t *testing.T) {
	cfg, entries := teamBallots(t)
	votes, err := combineGroups(cfg, entries)
	if err != nil || len(votes) != 9 {
		t.Fatalf("expected eight individual ballots and one nominee list, got %d, %v", len(votes), err)
	}
	main, ok := decodeAnswer(votes["main"])
	if !ok || len(main.Findings) != 2 || len(main.Checked) != 2 || main.Findings[1].Path != "dates.go" {
		t.Fatal("lost minority report or counted a duplicate nomination")
	}
	for id := range votes {
		if strings.HasSuffix(id, "/main") {
			t.Fatal("coordinator leaked into worker list")
		}
	}
	for name, alter := range map[string]func(map[string]string){
		"invalid coordinator":          func(m map[string]string) { m["m3/main"] = "missing" },
		"missing response":             func(m map[string]string) { delete(m, "m1/w3") },
		"invalid response":             func(m map[string]string) { m["m2/w1"] = "unstructured" },
		"other team cannot substitute": func(m map[string]string) { m["m1/w4"] = m["m3/w2"]; delete(m, "m3/w2") },
		"empty worker name":            func(m map[string]string) { m["m3/"] = m["m3/w2"]; delete(m, "m3/w2") },
		"ambiguous namespace":          func(m map[string]string) { m["m3/m1/w1"] = m["m3/w2"]; delete(m, "m3/w2") },
	} {
		t.Run(name, func(t *testing.T) {
			m := maps.Clone(entries)
			alter(m)
			if _, err := combineGroups(cfg, m); err == nil {
				t.Error("accepted incomplete roster")
			}
		})
	}
	for _, bad := range []Config{{Team: 8}, {Team: 8, Models: []string{"any"}}, {Team: 8, Models: []string{cfg.Models[0], cfg.Models[0]}}, {Team: 1, Models: cfg.Models}} {
		if _, err := combineGroups(bad, entries); err == nil {
			t.Error("accepted invalid roster")
		}
	}
}

func TestTeamEvidenceAttribution(t *testing.T) {
	cfg, entries := teamBallots(t)
	stats := harness.Stats{Groups: &harness.GroupBreakdown{}}
	for i, workers := range []int{3, 3, 2} {
		stats.Groups.Items = append(stats.Groups.Items, harness.GroupUsage{Focus: fmt.Sprint("Check ", i), Usage: harness.Stats{Workers: workers, InputTokens: 100 + i, OutputTokens: 7 + i, CostUSD: 0.125}})
	}
	out := new(Outcome)
	out.recordTeams(cfg, stats, entries)
	if len(out.Teams) != 3 {
		t.Fatal("roster size")
	}
	for i, tally := range out.Teams {
		if tally.Model != cfg.Models[i] || tally.Nominated != 1 || tally.Usable != tally.Responded || tally.Usable != tally.Requested || tally.InputTokens != 100+i || tally.OutputTokens != 7+i || tally.CostUSD != 0.125 {
			t.Error("wrong model totals", i)
		}
	}
	f := Finding{Verdicts: []Verdict{{By: "m3/w2", Confirm: true}, {By: "m2/w1", Confirm: false}, {By: "m3/w1", Confirm: true}, {By: "m1/w3", Confirm: true}, {By: "m2/main", Confirm: true}}}
	if got := out.supportingModels(f); !slices.Equal(got, []string{cfg.Models[0], cfg.Models[2]}) {
		t.Error("wrong attribution", got)
	}
	if out.Teams[0].Corroborated != 1 || out.Teams[1].Corroborated != 0 || out.Teams[2].Corroborated != 1 {
		t.Fatal("multiple votes from a team inflated its contribution")
	}
	data, _ := json.Marshal(out)
	if strings.Contains(string(data), "orders") || strings.Contains(string(data), "quota.py") || strings.Contains(string(data), "m1/w") {
		t.Fatal("retained raw answer or worker name")
	}
	out.recordTeams(cfg, harness.Stats{Error: true}, nil)
	if len(out.Teams) != 3 || out.Teams[1].Responded != 0 || out.Teams[1].Requested != 3 {
		t.Fatal("missing accounting should be explicit")
	}
}

func TestGateOutcomes(t *testing.T) {
	cases := []struct {
		mode, status, severity string
		unresolved, high       int
		rule                   bool
		want                   string
	}{
		{"high", "completed", "", 0, 0, false, "success"},
		{"high", "completed", "medium", 0, 0, false, "success"},
		{"high", "completed", "critical", 0, 0, false, "failure"},
		{"high", "completed", "high", 0, 0, false, "failure"},
		{"all", "completed", "low", 0, 0, false, "failure"},
		{"high", "completed", "", 1, 0, false, "success"},
		{"high", "completed", "", 1, 1, false, "success"},
		{"all", "completed", "", 10, 1, false, "success"},
		{"high-strict", "completed", "", 1, 0, false, "success"},
		{"high-strict", "completed", "", 1, 1, false, "action_required"},
		{"all-strict", "completed", "", 1, 0, false, "action_required"},
		{"high-strict", "completed", "critical", 1, 1, false, "failure"},
		{"all-strict", "completed", "low", 1, 0, false, "failure"},
		{"off", "completed", "", 0, 0, false, "action_required"},
		{"high-strict-strict", "completed", "", 0, 0, false, "action_required"},
		{"all", "completed", "", 1, 0, true, "failure"},
		{"high", "completed", "", 0, 0, true, "failure"},
		{"high", "partial", "", 0, 0, false, "action_required"},
		{"all", "failed", "", 0, 0, false, "action_required"},
		{"unknown", "completed", "", 0, 0, false, "action_required"},
		{"high", "skipped", "high", 0, 0, false, "cancelled"},
		{"all", "canceled", "", 0, 0, true, "cancelled"},
	}
	for _, tc := range cases {
		out := Outcome{Status: tc.status, Unresolved: tc.unresolved, UnresolvedHigh: tc.high}
		if tc.rule {
			out.PolicyFailures = []policy.Failure{{}}
		}
		if tc.severity != "" {
			out.Findings = []Summary{{Severity: tc.severity, Title: "private content"}}
		}
		if conclusion, msg := gateResult(tc.mode, out); conclusion != tc.want || msg == "" || strings.Contains(msg, "private content") {
			t.Errorf("gate %v gave %q, %q", tc, conclusion, msg)
		}
	}
}

func TestSmallModelGroupReceivesAnIndependentTask(t *testing.T) {
	d := changes.Diff{Context: "+2|new line"}
	got := prompt(Config{Team: 1, Depth: "standard", Models: []string{"heimdallm/example/a"}}, strings.Repeat("1", 40), strings.Repeat("2", 40), d, "data only")
	for _, want := range []string{"exactly 1 distinct", "at least one child", "other model groups", "data only", "+2|new line"} {
		if !strings.Contains(strings.ToLower(got), want) {
			t.Error("prompt missing", want)
		}
	}
	if strings.Contains(got, "at least three independent") {
		t.Fatal("group asked to exceed its worker limit")
	}
}

func TestLargeRosterRetainsGroupQuotas(t *testing.T) {
	cfg := Config{Team: 256, Depth: "standard"}
	for i := range 5 {
		cfg.Models = append(cfg.Models, fmt.Sprintf("heimdallm/example/group%d", i))
	}
	votes := map[string]string{}
	for i, n := range []int{52, 51, 51, 51, 51} {
		votes[fmt.Sprintf("m%d/main", i+1)] = testNominations(t)
		for j := range n {
			votes[fmt.Sprintf("m%d/w%d", i+1, j)] = testNominations(t)
		}
	}
	combined, err := combineGroups(cfg, votes)
	if err != nil || len(combined) != 257 {
		t.Fatalf("lost ballots: %d %v", len(combined), err)
	}
	delete(votes, "m5/w50")
	votes["m1/extra"] = testNominations(t)
	if _, err := combineGroups(cfg, votes); err == nil {
		t.Fatal("unbalanced 256-worker roster accepted")
	}
}
