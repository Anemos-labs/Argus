package review

import (
	"testing"

	"github.com/anemos-labs/argus/internal/github"
)

func TestReconsiderResolvedFinding(t *testing.T) {
	status := github.DiscussionStatus{Total: 3}
	root := github.ResolvedAnchor{Commit: "head", Path: "cart.go", Line: 8, OriginalLine: 8, Title: "Round tax"}
	run := Outcome{Head: "head", Status: "partial", GateConclusion: "failure", Posted: 1, CheckDecision: &CheckDecision{Mode: "all", Reason: github.CheckFinding}, DiscussionGate: &DiscussionGate{DiscussionStatus: status}, Findings: []Summary{{Severity: "medium", Path: "cart.go", Line: 8, Title: "Round tax"}}}
	expect := func(o Outcome, s github.DiscussionStatus, want github.CheckReason, anchors ...github.ResolvedAnchor) {
		t.Helper()
		reason, _, ok := o.Reconsider(s, anchors)
		if reason != want || ok != (want != "") {
			t.Fatalf("got %s changed=%t want %s", reason, ok, want)
		}
	}
	expect(run, status, github.CheckIncomplete, root)
	expect(run, status, "")
	for _, edit := range []func(*github.ResolvedAnchor){
		func(a *github.ResolvedAnchor) { a.Path = "other.go" }, func(a *github.ResolvedAnchor) { a.Title = "Other issue" },
		func(a *github.ResolvedAnchor) { a.OriginalLine = 7 }, func(a *github.ResolvedAnchor) { a.Line = 7 }, func(a *github.ResolvedAnchor) { a.Commit = "old" },
	} {
		bad := root
		edit(&bad)
		expect(run, status, "", bad)
	}
	expect(run, github.DiscussionStatus{Total: 2}, "", root)
	expect(run, github.DiscussionStatus{Total: 3, MissingReasons: 1}, "", root)
	expect(run, github.DiscussionStatus{Total: 3, Open: 1}, "", root)
	run.Status = "completed"
	expect(run, status, github.CheckPassed, root)
	run.CheckDecision.Mode = "all-strict"
	run.Unresolved = 1
	expect(run, status, "", root)
	run.Unresolved = 0
	run.Findings = append(run.Findings, run.Findings[0])
	expect(run, status, "", root)
	run.Findings = run.Findings[:1]
	run.CheckDecision = &CheckDecision{Mode: "all", Reason: github.CheckPassed, Refreshed: true}
	expect(run, github.DiscussionStatus{Total: 3, Open: 1}, github.CheckFinding)
	if len(run.Findings) != 1 || run.Findings[0].Title != root.Title {
		t.Fatal("overwrote history")
	}
}
