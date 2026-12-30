package review

import (
	"maps"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
)

func TestIncompleteCheckGuidanceKeepsCoverageLocal(t *testing.T) {
	const detail = "private-diagnostic"
	partial := Outcome{Status: "partial", Restricted: true, Message: detail, Coverage: &ReviewCoverage{
		Paths: 4, Verified: 3, Excluded: 1, Stop: detail,
		Omissions: []ReviewOmission{{Path: detail, Reason: "withheld"}},
	}}
	for _, mode := range []string{"high", "all", "high-strict", "all-strict"} {
		status, message := gateResult(mode, partial)
		_, plain := gateResult(mode, Outcome{Status: "partial"})
		if status != "neutral" || message != plain || !strings.Contains(message, "coverage in Argus") ||
			strings.Contains(message, detail) || strings.Contains(message, "withheld") {
			t.Fatal("incomplete review needs generic coverage guidance")
		}
		failed, explanation := gateResult(mode, Outcome{Status: "failed", Message: detail})
		if failed != "neutral" || explanation == message || strings.Contains(explanation, detail) {
			t.Fatal("a failed review needs separate guidance without its private error")
		}
	}
}

func TestCompareChecksPreservesTheOriginalVerdict(t *testing.T) {
	out := Outcome{Status: "completed", GateConclusion: "action_required", DiscussionGate: &DiscussionGate{},
		Unresolved: 10, UnresolvedHigh: 1}
	want := map[string]string{"all": "success", "high": "success", "all-strict": "action_required", "high-strict": "action_required"}
	if got := out.CompareChecks(); !maps.Equal(got, want) || out.GateConclusion != "action_required" {
		t.Fatal("comparison rewrote or misread the historical check", got)
	}
	out.UnresolvedHigh = 0
	want["high-strict"] = "success"
	if got := out.CompareChecks(); !maps.Equal(got, want) {
		t.Fatal("strict high included lower-severity concerns", got)
	}
	out.DiscussionGate.Total, out.DiscussionGate.Open = 1, 1
	for mode := range want {
		want[mode] = "action_required"
	}
	if got := out.CompareChecks(); !maps.Equal(got, want) {
		t.Fatal("comparison ignored open discussions", got)
	}
	for _, change := range []func(*Outcome){
		func(o *Outcome) { o.Status = "partial" },
		func(o *Outcome) { o.GateConclusion = "" },
		func(o *Outcome) { o.DiscussionGate = nil },
		func(o *Outcome) { o.UnresolvedHigh = 11 },
		func(o *Outcome) { o.UnsavedFindings = 1 },
		func(o *Outcome) { o.Findings = []Summary{{Severity: "unknown"}} },
		func(o *Outcome) { o.Findings = make([]Summary, MaxFindingSummaries) },
	} {
		invalid := out
		change(&invalid)
		if invalid.CompareChecks() != nil {
			t.Fatal("incomplete records cannot be compared")
		}
	}
}

func TestCheckPolicySurvivesReportPublication(t *testing.T) {
	for _, mode := range []string{"all", "high", "all-strict", "high-strict"} {
		prefix := policyNotice(mode)
		out := Outcome{Message: prefix + " Restricted review complete. Findings remain in Argus."}
		out.RecordGitHubReport(GitHubReport{})
		out.RecordGitHubReport(GitHubReport{Failed: true})
		if prefix == "" || out.Message != prefix+" Restricted review complete. Could not confirm the GitHub report. Check the pull request before retrying." {
			t.Fatal("posting a saved report must preserve the local policy and update the delivery message")
		}
	}
}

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

func TestPublicCheckReasonTracksTheFirstUnmetRequirement(t *testing.T) {
	out := Outcome{Status: "completed", Restricted: true, DiscussionGate: &DiscussionGate{}, Unresolved: 10}
	expect := func(mode string, want github.CheckReason, conclusion string) {
		t.Helper()
		reason, summary := gateDecision(mode, out)
		if reason != want || reason.Conclusion() != conclusion || summary == "" {
			t.Fatalf("%s: reason %q, conclusion %q (want %q, %q)", mode, reason, reason.Conclusion(), want, conclusion)
		}
	}
	expect("all", github.CheckPassed, "success")
	expect("all-strict", github.CheckStrict, "action_required")
	out.DiscussionGate.Total, out.DiscussionGate.MissingReasons = 1, 1
	expect("all", github.CheckDiscussions, "action_required")
	expect("all-strict", github.CheckStrict, "action_required")
	out.DiscussionGate.Unavailable = true
	expect("all", github.CheckDiscussionAccess, "action_required")
	out.Findings = []Summary{{Severity: "medium"}}
	expect("all", github.CheckFinding, "failure")
	expect("high", github.CheckDiscussionAccess, "action_required")
	expect("off", github.CheckPolicy, "action_required")
	out.Status = "partial"
	expect("all", github.CheckFinding, "failure")
	out.Findings, out.DiscussionGate = nil, &DiscussionGate{}
	expect("all-strict", github.CheckStrict, "action_required")
	expect("all", github.CheckIncomplete, "neutral")
	out.Status = "failed"
	expect("all", github.CheckInterrupted, "neutral")
	out.Status = "canceled"
	expect("all", github.CheckCanceled, "cancelled")
}
