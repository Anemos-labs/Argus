package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
)

func TestReconsiderResolvedFinding(t *testing.T) {
	status := github.DiscussionStatus{Total: 3}
	root := github.ResolvedAnchor{Commit: "head", Path: "cart.go", Line: 8, OriginalLine: 8, Title: "Round tax"}
	run := Outcome{Head: "head", Status: "partial", GateConclusion: "failure", Posted: 1, CheckDecision: &CheckDecision{Mode: "all", Reason: github.CheckFinding}, DiscussionGate: &DiscussionGate{DiscussionStatus: status}, Findings: []Summary{{Severity: "medium", Path: "cart.go", Line: 8, Title: "Round tax"}}}
	expect := func(o Outcome, s github.DiscussionStatus, want github.CheckReason, anchors ...github.ResolvedAnchor) {
		t.Helper()
		reason, _, ok := o.Reconsider("team/project", 7, s, anchors)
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

func TestResolveExactlyPublishedTitles(t *testing.T) {
	t.Parallel()
	const repo = "team/project"
	status := github.DiscussionStatus{Total: 1}
	out := savedReportExample()
	out.PolicyFailures = nil
	out.SupplyChain = nil
	out.CheckDecision = &CheckDecision{Mode: "all", Reason: github.CheckFinding}
	out.DiscussionGate = &DiscussionGate{DiscussionStatus: status}
	out.Findings = out.Findings[:1]
	check := func(a github.ResolvedAnchor, n int, ok bool) {
		t.Helper()
		reason, _, changed := out.Reconsider(repo, n, status, []github.ResolvedAnchor{a})
		if changed != ok || ok && reason != github.CheckIncomplete {
			t.Fatalf("changed=%v reason=%v want change=%v", changed, reason, ok)
		}
	}
	for _, title := range []string{"focus skipped when team > len(focus)", "retry_count & batch[0] fail!", "Compare #7 with ＃7"} {
		f := &out.Findings[0]
		f.Title = title
		plan, err := GitHubThreadPlan(repo, 7, out)
		if err != nil || len(plan.Threads) != 1 {
			t.Fatalf("plan %q %v", title, err)
		}
		row := plan.Threads[0]
		heading := strings.Split(row.Body, "\n")[1]
		_, raw, _ := strings.Cut(heading, " · ")
		a := github.ResolvedAnchor{Commit: out.Head, Path: f.Path, Line: f.Line, OriginalLine: f.Line, Title: strings.TrimSuffix(raw, "**"), DiscussionKey: row.Key}
		check(a, 7, true)
		check(a, 8, false)
		bad := a
		bad.Title = title
		check(bad, 7, false)
		bad = a
		bad.DiscussionKey = ""
		check(bad, 7, false)
		bad = a
		bad.Title += " extra"
		check(bad, 7, false)
		bad = a
		bad.Line++
		check(bad, 7, false)
	}
	out.Restricted = false
	f := &out.Findings[0]
	a := github.ResolvedAnchor{Commit: out.Head, Path: f.Path, Line: f.Line, OriginalLine: f.Line}
	f.Title = "count_total > stop && a[1] < limit"
	a.Title = `count\_total &gt; stop &amp;&amp; a\[1\] &lt; limit`
	check(a, 7, true)
	f.Title = "count_total &gt; stop && a[1] < limit"
	check(a, 7, false)
	a.Title = `count\_total &amp;gt; stop &amp;&amp; a\[1\] &lt; limit`
	check(a, 7, true)
	for _, title := range []string{"Sensitive text omitted", "two  spaces", "see https://example.com", "notify @name", strings.Repeat("x", 226)} {
		f.Title = title
		a.Title = markdown(title, 220)
		check(a, 7, false)
	}
}
