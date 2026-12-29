package review

import (
	"fmt"
	"testing"

	"github.com/anemos-labs/argus/internal/webhook"
)

func TestMixedGateIndependentOfCoordinatorOrder(t *testing.T) {
	h, diff, _ := evidenceHistory(t)
	base := observation{Path: "quota.py", Line: 2, Severity: "low", Category: "correctness",
		Title: "Quota excludes two items", Claim: "The quota excludes exactly two items.", Fix: "Include equality."}
	for _, tc := range []struct{ severity, want, gate string }{
		{"HIGH", "high", "failure"},
		{"critical", "critical", "failure"},
		{"medium", "medium", "success"},
		{"low", "low", "success"},
	} {
		t.Run(tc.severity, func(t *testing.T) {
			other := base
			other.Severity, other.Title = tc.severity, "Boundary excludes two items"
			for _, reversed := range []bool{false, true} {
				models := []string{"heimdallm/example/alder", "heimdallm/example/linen"}
				leads := []observation{base, other}
				if reversed {
					models[0], models[1] = models[1], models[0]
					leads[0], leads[1] = leads[1], leads[0]
				}
				cfg := Config{Team: 8, Depth: "standard", Models: models}
				answers := map[string]string{}
				for i, lead := range leads {
					prefix := fmt.Sprintf("m%d/", i+1)
					answers[prefix+"main"] = testNominations(t, lead)
					answers[prefix+"w1"] = testNominations(t, base)
					for j := 2; j <= 4; j++ {
						answers[fmt.Sprintf("%sw%d", prefix, j)] = testNominations(t)
					}
				}
				votes, err := combineGroups(cfg, answers)
				if err != nil {
					t.Fatal(err)
				}
				rep, err := assemble(cfg, h.fork, h.head, diff, votes)
				if err != nil || !complete(rep) {
					t.Fatalf("incomplete mixed review, reversed=%t, err=%v", reversed, err)
				}
				items, withheld := rep.actionable()
				if withheld != 0 || len(items) != 1 || items[0].Confirms != 2 ||
					items[0].Severity != tc.want || items[0].Title != other.Title {
					t.Fatalf("inconsistent nomination or worker count, reversed=%t", reversed)
				}
				out := Outcome{Status: "completed"}
				out.recordSummaries(webhook.Job{}, items, withheld)
				if got, _ := gateResult("high", out); got != tc.gate {
					t.Errorf("reversed=%t, gate=%s, want %s", reversed, got, tc.gate)
				}
			}
		})
	}
}
