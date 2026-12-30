package localcheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/review"
)

func samplePlan(rev string) *review.FixPlan {
	return &review.FixPlan{Format: "argus-plan-v1", Repo: "example/cart", Number: 27, Head: rev,
		Findings: []review.PlanItem{{Position: changes.Position{Path: "price.ts", Line: 2}, Severity: "high"}}}
}

func TestPlanKeepsReviewedCommitAndCurrentWorkSeparate(t *testing.T) {
	r := newRepo(t)
	r.write("price.ts", "// amounts\nexport const subtotal = 15;\n")
	r.write("price.test.ts", "import {subtotal} from './price'\nexpect(subtotal).toEqual(15)\n")
	r.write("cart.ts", "import {subtotal} from './price'\nconsole.log(subtotal)\n")
	r.save()
	head := r.cmd("rev-parse", "HEAD")
	req := Request{Dir: r.dir, Scope: FollowUp, Plan: samplePlan(head)}
	check := func(status string, line, changed int) Report {
		t.Helper()
		p, err := Run(t.Context(), req)
		if err != nil || p.FollowUp == nil || p.FollowUp.Head != head || p.Gaps || len(p.Changes) != changed || len(p.FollowUp.Findings) != 1 {
			t.Fatalf("unexpected report %+v %v", p, err)
		}
		if item := p.FollowUp.Findings[0]; item.Status != status || item.Line != 2 || item.Current != line {
			t.Fatal(item)
		}
		if len(p.Tests) != 1 || p.Tests[0].Path != "price.test.ts" || len(p.Callers) != 1 || p.Callers[0].Path != "cart.ts" {
			t.Fatal("lost route from plan", p.Tests, p.Callers)
		}
		return p
	}
	check("unchanged", 2, 0)
	r.write("price.ts", "// updated\n// amounts\nexport const subtotal = 15;\n")
	r.save()
	check("shifted", 3, 1)
	r.write("cart.ts", "import {subtotal} from './price'\nexport const total = subtotal\n")
	r.cmd("add", "cart.ts")
	r.write("price.ts", "// updated\n// amounts\nexport const subtotal = 20;\n")
	index := r.cmd("write-tree")
	body, _ := json.Marshal(check("edited", 0, 2))
	if bytes.Contains(body, []byte("subtotal")) || r.cmd("write-tree") != index {
		t.Fatal("report contains source or changed the index")
	}
	if err := os.Remove(filepath.Join(r.dir, "price.ts")); err != nil {
		t.Fatal(err)
	}
	if p := check("path_removed", 0, 2); !p.Tests[0].Previous {
		t.Fatal("deleted path treated as current")
	}
}

func TestPlanDoesNotSubstituteAnotherForkPoint(t *testing.T) {
	r := newRepo(t)
	r.write("price.ts", "// one\nexport const subtotal = 12;\n")
	r.save()
	r.cmd("switch", "-qc", "review")
	r.write("price.ts", "// shared\nexport const subtotal = 12;\n")
	r.save()
	head := r.cmd("rev-parse", "HEAD")
	r.cmd("switch", "-q", "main")
	r.write("price.ts", "// other\nexport const subtotal = 12;\n")
	r.save()
	for _, rev := range []string{head, strings.Repeat("d", 40), r.cmd("rev-parse", "HEAD^{tree}")} {
		req := Request{Dir: r.dir, Scope: FollowUp, Plan: samplePlan(rev)}
		if _, err := Run(t.Context(), req); !errors.Is(err, errPlanBase) {
			t.Fatal("accepted unrelated history", err)
		}
	}
	p := samplePlan(r.cmd("rev-parse", "HEAD"))
	p.Findings[0].Line = 100
	out, err := Run(t.Context(), Request{Dir: r.dir, Scope: FollowUp, Plan: p})
	if err != nil || !out.Gaps || out.FollowUp.Findings[0].Status != "unknown" || len(out.Tests) != 0 {
		t.Fatal("unavailable line", err)
	}
	for _, req := range []Request{{Scope: FollowUp}, {Scope: Tracked, Plan: p}, {Scope: FollowUp, Plan: p, Ref: "main"}} {
		if _, err := Run(t.Context(), req); !errors.Is(err, errPlan) {
			t.Fatal("accepted inconsistent scope", err)
		}
	}
}

func TestPlanRoundTripAndInvalidInput(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plan.json")
	body, _ := json.Marshal(samplePlan(strings.Repeat("c", 40)))
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := string(body)
	write(src)
	if p, err := LoadPlan(file); err != nil || p.Number != 27 || len(p.Findings) != 1 || p.Findings[0].Path != "price.ts" {
		t.Fatal(err)
	}
	if _, err := LoadPlan(dir); !errors.Is(err, errPlan) {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "redirect.json")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlan(link); !errors.Is(err, errPlan) {
		t.Fatal(err)
	}
	change := func(a, b string) string { return strings.Replace(src, a, b, 1) }
	for i, raw := range []string{"", src + " {}", strings.Repeat(" ", maxPlanBytes+1), change("argus-plan-v1", "argus-plan-v2"),
		change("price.ts", "../price.ts"), change("price.ts", "/tmp/price.ts"), change("price.ts", "src/.git/index"),
		change("price.ts", `a\nb`), change("price.ts", "abc\u202eb"), change("price.ts", "bad\xff"), change("price.ts", `a\ud800b`),
		change("high", "unsupported"), change(`"line":2`, `"line":0`), change(`"line":2`, `"line":2,"line":3`),
		change(`"repo"`, `"Repo"`), change(`"head":`, `"head":null,"head":`), change(`"line":`, `"title":"synthetic","line":`),
		change("example/cart", "example/.."), change(strings.Repeat("c", 40), strings.Repeat("0", 40)), change(strings.Repeat("c", 40), "main"),
	} {
		write(raw)
		if _, err := LoadPlan(file); !errors.Is(err, errPlan) {
			t.Fatalf("invalid plan %d accepted", i)
		}
	}
}

func TestGitHubPlanRoundTrip(t *testing.T) {
	r := newRepo(t)
	r.write("item.go", "func Item() int { return 7 }\n")
	r.write("price.ts", "// notes\nexport const amount = 12;\n")
	r.save()
	head := r.cmd("rev-parse", "HEAD")
	out := review.Outcome{
		Status: "completed", Head: head, Base: strings.Repeat("b", 40), Restricted: true,
		Findings: []review.Summary{
			{Path: "item.go", Line: 1, Severity: "low", Title: "Missed item", Confirms: 2},
			{Path: "price.ts", Line: 2, Severity: "high", Title: "Wrong amount", Confirms: 3, AnchorKey: "private key"},
			{Path: "withheld.go", Line: 2, Severity: "critical", Title: "@hidden", Confirms: 3},
		},
	}
	r.write("price.ts", "// notes\nexport const amount = 14;\n")
	body, n, withheld, err := review.GitHubReportBody("example/cart", 27, out, "findings")
	if err != nil || n != 2 || withheld != 1 {
		t.Fatal(err, n, withheld)
	}
	threads, err := review.GitHubThreadPlan("example/cart", 27, out)
	if err != nil || threads.Shown != n {
		t.Fatal(err)
	}
	for _, rendered := range []string{body, threads.Body} {
		_, raw, ok := strings.Cut(rendered, "```\n")
		data, _, end := strings.Cut(raw, "\n```")
		if !ok || !end || strings.Contains(rendered, "withheld.go") || strings.Contains(data, "Wrong amount") || strings.Contains(data, "private") || strings.Contains(data, "Missed item") {
			t.Fatal("incorrect GitHub disclosure")
		}
		name := filepath.Join(t.TempDir(), "fix.json")
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := LoadPlan(name)
		if err != nil || p.Number != 27 || len(p.Findings) != 2 || p.Findings[0].Severity != "high" || p.Head != head {
			t.Fatal("invalid plan", err)
		}
		result, err := Run(t.Context(), Request{Dir: r.dir, Scope: FollowUp, Plan: p})
		if err != nil || result.FollowUp.Findings[0].Status != "edited" || result.FollowUp.Findings[1].Status != "unchanged" {
			t.Fatal("wrong line status", err)
		}
	}
}
