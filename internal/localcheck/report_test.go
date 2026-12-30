package localcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

func (r repo) report(scope Scope) Report {
	r.t.Helper()
	report, err := Run(r.t.Context(), Request{Dir: r.dir, Scope: scope})
	if err != nil {
		r.t.Fatal(err)
	}
	return report
}

func hasCheck(r Report, kind, name string) bool {
	return slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Kind == kind && c.Path == name })
}

func TestDeletedModuleFindsSurvivingCallerAndTest(t *testing.T) {
	r := newRepo(t)
	r.write("src/round.ts", "export const round = Math.round;\n")
	r.write("src/cart.ts", "import {round} from './round.js';\nexport const total = round(4.5);\n")
	r.write("tests/cart.test.ts", "import {total} from '../src/cart';\nconsole.log(total);\n")
	r.save()
	r.cmd("rm", "-q", "src/round.ts")
	p := r.report(Staged)
	if p.Gaps || p.Review == nil || p.Review.Paths != 1 || p.Review.StandardPasses != 1 || p.Review.ParallelPasses != 1 ||
		!hasCheck(p, "lost_import", "src/cart.ts") || len(p.Callers) != 1 || !p.Callers[0].Previous ||
		len(p.Tests) != 1 || !p.Tests[0].Previous ||
		!slices.Equal(p.Tests[0].Route, []string{"tests/cart.test.ts", "src/cart.ts", "src/round.ts"}) {
		t.Fatalf("lost dependency report %+v", p)
	}
	r.write("src/round.js", "export const round = Math.floor;\n")
	r.cmd("add", "src/round.js")
	p = r.report(Staged)
	if hasCheck(p, "lost_import", "src/cart.ts") || len(p.Tests) != 1 || p.Tests[0].Previous || p.Tests[0].Route[2] != "src/round.js" {
		t.Fatal("alternative target still resolves", p.Checks, p.Tests)
	}
}

func TestChangeFocusExcludesOldGroupsAndRetainsLostTestLinks(t *testing.T) {
	r := newRepo(t)
	r.write("old1.ts", "import './old2';\n")
	r.write("old2.ts", "import './old1';\n")
	r.write("alpha.ts", "export const alpha = 3;\n")
	r.write("beta.ts", "import './alpha';\n")
	r.write("price.py", "def total(): return 43\n")
	r.write("test_price.py", "from price import total\ndef test_price(): assert total()==43\n")
	const same = "export function original(){return 'example'}\n"
	content := same + strings.Repeat("// retained synthetic item\n", 12)
	r.write("copy1.ts", content)
	r.write("copy2.ts", content)
	r.save()
	r.write("alpha.ts", "import './beta';\n")
	r.cmd("rm", "-q", "test_price.py")
	r.cmd("add", "alpha.ts")
	p := r.report(Tracked)
	if !hasCheck(p, "import_cycle", "alpha.ts") || hasCheck(p, "import_cycle", "old1.ts") || hasCheck(p, "identical_files", "copy1.ts") ||
		!hasCheck(p, "removed_test", "test_price.py") || !hasCheck(p, "test_link_lost", "price.py") {
		t.Fatal("unexpected change checks", p.Checks)
	}
	p = r.report(Scan)
	if p.Review != nil || p.Map == nil || len(p.Files) != 8 || !hasCheck(p, "import_cycle", "old1.ts") ||
		hasCheck(p, "import_cycle", "alpha.ts") || !hasCheck(p, "identical_files", "copy1.ts") {
		t.Fatal("scan does not represent HEAD", p.Checks, p.Map)
	}
	r.write("copy3.ts", content)
	r.cmd("add", "copy3.ts")
	if p = r.report(Staged); !hasCheck(p, "identical_files", "copy1.ts") {
		t.Fatal("expanded duplicate group missing")
	}
}

func TestReviewPreviewReportsGapsWithoutSource(t *testing.T) {
	r := newRepo(t)
	r.write("first.ts", "export const n = 0;\n")
	r.save()
	sentinel := "EXAMPLE_ONLY_SHOULD_STAY_LOCAL"
	r.write("first.ts", "const "+"pass"+"word"+" = '"+sentinel+"';\n")
	r.write("binary.bin", "a\x00b")
	r.write("package.json", "{\"name\":\"sample\",\"dependencies\":{\"other\":\"1.0\"}}\n")
	r.cmd("add", "--all")
	p := r.report(Staged)
	c := p.Review
	if c == nil || !p.Gaps || !c.InventoryComplete || c.Paths != 3 || c.Excluded != 1 || c.Binary != 1 || len(c.Requirements) == 0 || len(c.Omissions) != 2 {
		t.Fatalf("expected two gaps and separate human requirement %+v", c)
	}
	found := false
	for _, o := range c.Omissions {
		if o.Path == "first.ts" && o.Line == 1 && o.Reason == "withheld" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing actionable line", c.Omissions)
	}
	data, err := json.Marshal(p)
	if err != nil || bytes.Contains(data, []byte(sentinel)) || bytes.Contains(data, []byte("dependencies\"")) || bytes.Contains(data, []byte(r.dir)) {
		t.Fatal("unexpected raw output")
	}
}

func TestImpactNeverJoinsTwoRevisionsOrReturnsDeletedTests(t *testing.T) {
	before := codemap.ScanReport{Files: []codemap.ScanFile{
		{Path: "x", Callers: []int{1, 3}}, {Path: "a"}, {Path: "test", Test: true}, {Path: "removed", Test: true},
	}}
	after := codemap.ScanReport{Files: []codemap.ScanFile{
		{Path: "x"}, {Path: "a", Callers: []int{2}}, {Path: "test", Test: true},
	}}
	p := Report{Depth: 3}
	p.impact(before, after, index(after), map[string]bool{"x": true})
	if len(p.Tests) != 0 || len(p.Callers) != 1 || !p.Callers[0].Previous {
		t.Fatal("invented a mixed revision route")
	}
}

func TestRunsCleanUpPrivateState(t *testing.T) {
	r := newRepo(t)
	r.write("src/start.js", "export const n = 1;\n")
	r.save()
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	if result := r.report(Tracked); result.Review != nil || result.Map != nil || result.Gaps {
		t.Fatal("empty check", result)
	}
	for _, ref := range []string{"--help", "not-present", "branch:file", "..", ""} {
		if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: Base, Ref: ref}); !errors.Is(err, errRef) {
			t.Fatal("invalid ref", ref, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, Request{Dir: r.dir}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation", err)
	}
	paths, err := os.ReadDir(filepath.Clean(scratch))
	if err != nil || len(paths) != 0 {
		t.Fatal("temporary data remained")
	}
}

func TestPreviewChoosesScreenedReferencesFromSelectedRevision(t *testing.T) {
	r := newRepo(t)
	r.write("shop/price.ts", "export function EstimatePrice(){return 15}\n")
	r.write("shop/total.ts", "import {EstimatePrice} from './price';\nexport const total = EstimatePrice();\n")
	r.write("shop/price.test.ts", "import {EstimatePrice} from './price';\nexpect(EstimatePrice()).toEqual(15);\n")
	r.write("docs/price.md", "EstimatePrice includes shipping.\n")
	r.write("shop/AGENTS.md", "Price policy applies to all customers.\n")
	r.write("shop/cart/REVIEW.md", "EstimatePrice should never leak between carts.\n")
	r.write("REVIEW.md", "Previous rule.\n")
	r.save()
	r.write("shop/price.ts", "export function EstimatePrice(){return 25}\n")
	r.write("REVIEW.md", "Pending rule.\n")
	r.cmd("add", "shop/price.ts")
	r.write("shop/AGENTS.md", "Working copy changes.\n")
	staged := r.report(Staged)
	if staged.Review == nil || staged.Review.Context == nil || staged.Review.Context.Unavailable || len(staged.Review.Context.Passes) != 1 {
		t.Fatal("unavailable preview")
	}
	paths := map[string]string{}
	for _, s := range staged.Review.Context.Passes[0].Excerpts {
		paths[s.Path] = s.Kind
		if s.Start < 1 || s.End < s.Start || s.Revision != "" {
			t.Fatal("invalid line range", s)
		}
	}
	want := map[string]string{"shop/price.ts": "changed", "shop/total.ts": "source", "shop/price.test.ts": "test", "docs/price.md": "docs", "shop/AGENTS.md": "guidance", "REVIEW.md": "guidance"}
	if !maps.Equal(paths, want) {
		t.Fatal(paths)
	}
	body, err := json.Marshal(staged)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"EstimatePrice", "includes shipping", "applies to", "Previous rule", "Pending rule", "Working copy", "shop/cart/REVIEW.md"} {
		if bytes.Contains(body, []byte(item)) {
			t.Fatal("unexpected material in local report", item)
		}
	}
	all := r.report(Tracked)
	for _, p := range all.Review.Context.Passes {
		for _, s := range p.Excerpts {
			if s.Kind == "guidance" {
				t.Fatalf("changed or sibling guide in local sample: %v", s)
			}
		}
	}
}

func TestPreviewCapsSampleAndSkipsWithheldContent(t *testing.T) {
	r := newRepo(t)
	r.write("CONTRIBUTING.md", "Check the behavior of other consumers.\n")
	r.save()
	for i := range 5 {
		r.write(fmt.Sprintf("src/a%d.ts", i), strings.Repeat("// New testing logic belongs in another file.\n", 335))
	}
	r.write("skip.ts", "const "+"pass"+"word"+" = 'synthetic';\n")
	r.cmd("add", "--all")
	out := r.report(Staged)
	p := out.Review
	if !out.Gaps || p == nil || p.Excluded != 1 || p.ParallelPasses < 4 || p.Context == nil || len(p.Context.Passes) != 3 {
		t.Fatalf("unexpected review sample %+v", p)
	}
	for i, pass := range p.Context.Passes {
		if pass.Number != i+1 || pass.Files < 1 || len(pass.Excerpts) == 0 {
			t.Error(pass)
		}
		for _, span := range pass.Excerpts {
			if span.Path == "skip.ts" {
				t.Fatalf("withheld source in pass %d", pass.Number)
			}
		}
	}
}

func TestLocalHistorySuggestsARealTestWithNoSharedSymbols(t *testing.T) {
	r := newRepo(t)
	r.write("README.md", "Sample shop")
	r.save()
	const source = "src/checkout.ts"
	const browser = "tests/ui/purchase.cjs"
	for i := range 5 {
		r.write(source, fmt.Sprintf("export function CalculateOutstandingBill(){return %d}\n", i))
		if i != 4 {
			r.write(browser, fmt.Sprintf("const {test}=require('node:test');test('order',()=>visit('/buy/%d'))\n", i))
		}
		r.save()
	}
	anchor := r.cmd("rev-parse", "HEAD")
	r.write(source, "export function CalculateOutstandingBill(){return 6}\n")
	assertPattern := func(p Report) {
		t.Helper()
		if len(p.Tests) != 0 || p.Gaps || p.Map.Tests != 1 || p.Map.Links != 0 || p.Patterns == nil ||
			len(p.Patterns.Together) != 1 || p.Patterns.Compared != 5 {
			t.Fatalf("scope %s: %+v", p.Scope, p.Patterns)
		}
		got := p.Patterns.Together[0]
		if got.Shared != 4 || got.File.Path != source || got.File.Edits != 5 || !got.Other.Test || got.Other.Path != browser {
			t.Fatal(got)
		}
		if p.Scope != Scan {
			if p.Review.Context == nil || len(p.Review.Context.Passes) != 1 {
				t.Fatal("missing local context")
			}
			for _, s := range p.Review.Context.Passes[0].Excerpts {
				if s.Kind == "test" && s.Path == browser {
					return
				}
			}
			t.Fatal("current browser test did not make the context preview")
		}
	}
	assertPattern(r.report(Scan))
	assertPattern(r.report(Tracked))
	assertPattern(r.report(Unstaged))
	r.cmd("add", source)
	assertPattern(r.report(Staged))
	r.save()
	report, err := Run(t.Context(), Request{Dir: r.dir, Scope: Base, Ref: anchor})
	if err != nil {
		t.Fatal(err)
	}
	assertPattern(report)
	plan := samplePlan(anchor)
	plan.Findings[0].Path, plan.Findings[0].Line = source, 1
	report, err = Run(t.Context(), Request{Dir: r.dir, Scope: FollowUp, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	assertPattern(report)
}

func TestPartialCheckoutOnlyCountsVisibleCommits(t *testing.T) {
	r := newRepo(t)
	var commits []string
	for i := range 7 {
		r.write("a.js", fmt.Sprintf("const n=%d", i))
		r.write("b.js", fmt.Sprintf("const k=%d", i))
		r.save()
		commits = append(commits, r.cmd("rev-parse", "HEAD"))
	}
	if p := r.report(Scan).Patterns; p == nil || p.Compared != 6 {
		t.Fatal("complete history", p)
	}
	// Keep every Git object but give the checkout a shallow boundary.
	if err := os.WriteFile(filepath.Join(r.dir, ".git", "shallow"), []byte(commits[4]+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if p := r.report(Scan).Patterns; p == nil || p.Compared != 2 || len(p.Together) != 0 || len(p.Often) != 0 {
		t.Fatal("shallow history", p)
	}
	req := Request{Dir: r.dir, Scope: FollowUp, Plan: samplePlan(commits[2])}
	if _, err := Run(t.Context(), req); !errors.Is(err, errPlanBase) {
		t.Fatal("plan followed an invisible ancestor", err)
	}
}

func TestNearestTestForEveryEditedFileEvenWhenTheTestAlsoChanged(t *testing.T) {
	r := newRepo(t)
	for _, name := range []string{"one", "two"} {
		r.write(name+".ts", "export const n = 1;\n")
	}
	r.write("price.ts", "import './one';\nimport './two';\n")
	r.write("total.ts", "import './price';\n")
	r.write("cart.test.ts", "import './total';\n")
	r.save()
	for _, name := range []string{"one", "two"} {
		r.write(name+".ts", "export const n = 2;\n")
	}
	r.write("cart.test.ts", "import './total';\n// Check both\n")
	out := r.report(Tracked)
	if len(out.Tests) != 1 || len(out.Changes) != 3 || len(out.Tests[0].Route) != 1 {
		t.Fatal("expected one changed test and two edited dependencies")
	}
	for _, f := range out.Changes {
		if f.Test {
			if f.TestDistance != 0 || f.TestRoute != nil {
				t.Fatal("test linked to itself")
			}
		} else if f.TestDistance != 3 || f.Consumers != 1 ||
			!slices.Equal(f.TestRoute, []string{"cart.test.ts", "total.ts", "price.ts", f.Path}) {
			t.Fatal("missing route for shared test", f)
		}
	}
	r.write("extra.ts", "import './total';\n")
	r.write("cart.test.ts", "import './extra';\n")
	r.cmd("add", "extra.ts")
	for _, f := range r.report(Tracked).Changes {
		if f.Path == "one.ts" && (f.TestDistance != 4 || f.TestRoute != nil) {
			t.Fatal("crossed the impact depth limit")
		}
	}
}
