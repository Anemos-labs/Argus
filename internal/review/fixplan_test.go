package review

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestWalkthroughFixPlanMirrorsVisibleConfirmedFindings(t *testing.T) {
	r := &Report{Phase: "done", Commit: strings.Repeat("a", 40), Base: strings.Repeat("b", 40)}
	r.Counts = Counts{Shards: 1, Mapped: 1, Hunted: 1}
	for i := range 7 {
		r.Findings = append(r.Findings, Finding{Status: "confirmed", Severity: "medium", Title: "Example finding",
			Claim: "Example local claim", Confirms: 2, Anchor: &Cite{File: fmt.Sprintf("path%d.go", i), Line: 10 + i, Quote: "Example quote"}})
	}
	r.Findings = append(r.Findings, Finding{Status: "unproven", Severity: "high", Anchor: &Cite{File: "advice.go", Line: 5}})
	body := Walkthrough("sample/project", 45, r, "")
	_, rest, ok := strings.Cut(body, "```\n")
	raw, _, complete := strings.Cut(rest, "\n```")
	var plan FixPlan
	if !ok || !complete || json.Unmarshal([]byte(raw), &plan) != nil || !plan.Valid() || len(plan.Findings) != 5 ||
		plan.Number != 45 || plan.Repo != "sample/project" || plan.Head != r.Commit {
		t.Fatal("missing or invalid plan")
	}
	for i, item := range plan.Findings {
		if item.Path != fmt.Sprintf("path%d.go", i) || item.Line != 10+i || item.Severity != "medium" {
			t.Fatal(item)
		}
	}
	for _, phrase := range []string{"path5.go", "advice.go", "Example", "claim", "quote"} {
		if strings.Contains(raw, phrase) {
			t.Fatal("additional disclosure", phrase)
		}
	}
	r.Phase = "scanning"
	if strings.Contains(Walkthrough("sample/project", 45, r, ""), "argus-plan-v1") {
		t.Fatal("unfinished run offered a plan")
	}
	r.Phase = "done"
	r.Counts.Confirmed = 8
	if strings.Contains(Walkthrough("sample/project", 45, r, ""), "argus-plan-v1") {
		t.Fatal("run with missing evidence offered a plan")
	}
	r.Counts.Confirmed = 7
	r.Findings = r.Findings[:7]
	for i := range r.Findings {
		r.Findings[i].Anchor.File = strings.Repeat("界", 86) + ".go"
	}
	if strings.Contains(Walkthrough("sample/project", 45, r, ""), "argus-plan-v1") {
		t.Fatal("long URLs without visible paths offered a plan")
	}
}

func TestPlanDisclosureAndBudget(t *testing.T) {
	out := savedReportExample()
	if p, err := GitHubThreadPlan("o/r", 8, out); err != nil || strings.Contains(p.Body, "argus-plan-v1") {
		t.Fatal("partial threads", err)
	}
	if b, _, _, err := GitHubReportBody("o/r", 8, out, "findings"); err != nil || strings.Contains(b, "argus-plan-v1") {
		t.Fatal("partial findings", err)
	}
	out.Status = "completed"
	if b, _, _, err := GitHubReportBody("o/r", 8, out, "summary"); err != nil || strings.Contains(b, "argus-plan-v1") {
		t.Fatal("summary included locations", err)
	}
	items := []PlanItem{locationItem("src/item.go", 1, "high")}
	section := planSection("o/r", 8, out.Head, items, 2000)
	if section == "" || planSection("o/r", 8, out.Head, items, len(section)-1) != "" || planSection("o/r", 8, out.Head, items, len(section)) != section {
		t.Fatal("plan was clipped or displaced a finding")
	}
	for _, bad := range []string{"src/`notes`.go", "../notes.go", "src/x\nfile", "src/.git/HEAD", "@example/notes.md", "Sensitive text omitted", "<notes>"} {
		if planSection("o/r", 8, out.Head, []PlanItem{locationItem(bad, 1, "high")}, 2000) != "" {
			t.Fatal("invalid coordinate in plan")
		}
	}
	for _, n := range []int{2, 40, 100} {
		out.Findings = nil
		for i := range n {
			name := strings.Repeat("subdir/", 21) + fmt.Sprintf("total%d.go", i)
			out.Findings = append(out.Findings, Summary{Title: "Wrong total", Path: name, Line: i + 1, Severity: "medium", Confirms: 2})
		}
		p, err := GitHubThreadPlan("o/r", 8, out)
		if err != nil || p.Shown == 0 {
			t.Fatal(err)
		}
		links := map[int]string{}
		for i, d := range p.Threads {
			if i == 0 {
				continue
			}
			links[d.Index] = fmt.Sprintf("https://github.com/o/r/pull/8#discussion_r%d", math.MaxInt64-int64(i))
		}
		if body := p.linkedBody(links); len(body) > githubReportLimit || strings.Contains(body, "<!-- argus:link:") || strings.Contains(body, "argus-plan-v1") {
			t.Fatal("plan did not leave room for discussion URLs or delivery warnings", len(body))
		}
		links[p.Threads[0].Index] = "https://github.com/o/r/pull/8#discussion_r1"
		if n == 2 && (!strings.Contains(p.linkedBody(links), "argus-plan-v1") || p.Shown != n) {
			t.Fatal("small complete plan missing")
		}
		if n == 100 && (strings.Contains(p.Body, "argus-plan-v1") || p.Shown < 90) {
			t.Fatal("large plan should yield to the finding index", p.Shown)
		}
	}
}
