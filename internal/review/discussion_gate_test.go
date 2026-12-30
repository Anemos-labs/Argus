package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
)

func TestRequiredDiscussionGate(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		total, open, missing int
		unavailable          bool
		want                 string
	}{
		{"no threads", 0, 0, 0, false, "success"},
		{"closed with reasons", 2, 0, 0, false, "success"},
		{"answered and open", 1, 1, 0, false, "action_required"},
		{"closed without a reason", 2, 0, 1, false, "action_required"},
		{"overlap", 2, 2, 2, false, "action_required"},
		{"unavailable", 0, 0, 0, true, "action_required"},
		{"inconsistent", 0, 0, 1, false, "action_required"},
		{"negative", 1, -1, 0, false, "action_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &DiscussionGate{
				DiscussionStatus: github.DiscussionStatus{Total: tc.total, Open: tc.open, MissingReasons: tc.missing},
				Unavailable:      tc.unavailable,
			}
			out := Outcome{Status: "completed", DiscussionGate: g}
			for _, mode := range []string{"high", "all", "high-strict", "all-strict"} {
				got, message := gateResult(mode, out)
				if got != tc.want || len(message) > 320 || message == "" {
					t.Fatalf("mode %s returned %s, %q", mode, got, message)
				}
				if tc.open == 2 && !strings.Contains(message, "2 open, 2 missing a reason") {
					t.Error("check did not describe the two requirements")
				}
				// Advisory concerns must never mask another reason for a block.
				if mode == "high" || mode == "all" {
					advisory := out
					advisory.Unresolved, advisory.UnresolvedHigh = 10, 1
					if result, text := gateResult(mode, advisory); result != got || text != message {
						t.Error("advisory concerns changed the discussion check")
					}
				}
			}
		})
	}
}
