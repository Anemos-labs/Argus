package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
)

func TestInputChangesNeverReplaceTheReviewDecision(t *testing.T) {
	categories := policy.SupplyChainWithGitlinks([]string{".github/workflows/build.yml", "package-lock.json", ".npmrc", "vendor/parser.go"}, nil)
	if len(categories) != 4 {
		t.Fatal("expected four change categories")
	}
	for _, restricted := range []bool{true, false} {
		for _, tc := range []struct {
			status         string
			finding        string
			concern        bool
			rule           bool
			open           bool
			normal, strict string
		}{
			{"completed", "", false, false, false, "success", "success"},
			{"completed", "critical", false, false, false, "failure", "failure"},
			{"completed", "", true, false, false, "success", "action_required"},
			{"completed", "", false, true, false, "failure", "failure"},
			{"completed", "", false, false, true, "action_required", "action_required"},
			{"partial", "", false, false, false, "neutral", "neutral"},
			{"failed", "", false, false, false, "neutral", "neutral"},
			{"canceled", "", false, false, false, "cancelled", "cancelled"},
		} {
			o := Outcome{Status: tc.status, Restricted: restricted, GateConclusion: tc.normal, DiscussionGate: &DiscussionGate{}, SupplyChain: categories}
			if tc.finding != "" {
				o.Findings = []Summary{{Severity: tc.finding}}
			}
			if tc.concern {
				o.Unresolved, o.UnresolvedHigh = 1, 1
			}
			if tc.rule {
				o.PolicyFailures = []policy.Failure{{Name: "Tests"}}
			}
			if tc.open {
				o.DiscussionGate.DiscussionStatus = github.DiscussionStatus{Total: 1, Open: 1}
			}
			comparison := o.CompareChecks()
			for _, mode := range []string{"high", "all", "high-strict", "all-strict"} {
				want := tc.normal
				if strings.HasSuffix(mode, "-strict") {
					want = tc.strict
				}
				got, detail := gateResult(mode, o)
				if got != want || (tc.status == "completed" && comparison[mode] != got) ||
					(tc.status != "completed" && comparison != nil) {
					t.Fatalf("restricted=%t %+v %s: got %s (%s) comparison %v", restricted, tc, mode, got, detail, comparison)
				}
			}
		}
	}
}

func TestBuildGuidanceFollowsTheAssignedChanges(t *testing.T) {
	for _, path := range []string{".github/workflows/check.yml", "go.mod", "tools/Makefile", "src/main.go"} {
		dir, base, head := replayHistory(t, replaySnapshot{path: "one\n"}, replaySnapshot{path: "two\n"})
		d, err := changes.ReadReview(t.Context(), dir, base, head)
		if err != nil {
			t.Fatal(err)
		}
		for _, panel := range []bool{false, true} {
			for _, restricted := range []bool{false, true} {
				out := Outcome{Base: base, Head: head, Restricted: restricted, SupplyChain: policy.SupplyChainWithGitlinks([]string{"go.mod"}, nil)}
				cfg := Config{FileOnly: true, Restricted: restricted, Team: 8, Depth: "standard", Panel: panel}
				cfg = cfg.forReview(&out)
				for _, omit := range []bool{false, true} {
					d.OmitExcerpts = omit
					source, err := cfg.buildEvidence(t.Context(), dir, base, head, d, &out)
					if err != nil {
						t.Fatal(err)
					}
					goal := delegatedPrompt(cfg, base, head, source)
					if panel {
						goal = panelAssignment(cfg, source, 0)
					}
					want := path != "src/main.go"
					if text := strings.Count(goal, buildGuide); (text == 1) != want || text > 1 || !strings.Contains(goal, d.Context) || len(goal) > maxEvidencePrompt {
						t.Fatalf("path %s panel=%t restricted=%t omit=%t guidance=%d", path, panel, restricted, omit, text)
					}
				}
			}
		}
	}
}
