package localcheck

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

func TestGoTestRoutesAndFilteredSource(t *testing.T) {
	r := newRepo(t)
	r.write("reader.go", "package parse\ntype reader struct{}\n")
	r.write("python.go", "package parse\nfunc (*reader) python() bool { return false }\n")
	r.write("snapshot.go", "package parse\nfunc old() {}\n")
	r.write("binary.bin", "data")
	r.write("parse_test.go", "package parse\nfunc TestInput() { r := reader{}; r.python() }\n")
	r.save()
	r.write("python.go", "package parse\nfunc (*reader) python() bool { return true }\n")
	r.write("snapshot.go", "package parse\nfunc changed() {}\n")
	r.write("binary.bin", "changed")
	out := r.report(Tracked)
	want := &TestPlan{
		First: []TestPick{{"parse_test.go", [][]string{{"parse_test.go", "python.go"}}}},
		Steps: map[string][]string{"python.go": {"uses"}},
		Unlinked: []TestGap{
			{Path: "binary.bin", Reason: "outside_map"},
			{Path: "snapshot.go", Reason: "path_filter"},
		},
	}
	if !reflect.DeepEqual(out.TestPlan, want) {
		t.Fatalf("lost method or wrong filter reason: %+v", out.TestPlan)
	}
}

func TestTestsToRunFirst(t *testing.T) {
	r := newRepo(t)
	for _, name := range []string{"amount", "qty", "total", "unit", "unknown"} {
		r.write(name+".ts", "export const n = 12;\n")
	}
	r.write("a.test.ts", "import './amount';\nimport './qty';\n")
	r.write("b.test.ts", "import './amount';\nimport './qty';\nimport './total';\n")
	r.write("c.test.ts", "import './total';\nimport './unit';\n")
	r.write("z.test.ts", "import './amount';\n")
	r.save()
	for _, name := range []string{"amount", "qty", "total", "unit", "unknown"} {
		r.write(name+".ts", "export const n = 3;\n")
	}
	index := r.cmd("write-tree")
	out := r.report(Tracked)
	want := &TestPlan{First: []TestPick{
		{"b.test.ts", [][]string{{"b.test.ts", "amount.ts"}, {"b.test.ts", "qty.ts"}, {"b.test.ts", "total.ts"}}},
		{"c.test.ts", [][]string{{"c.test.ts", "unit.ts"}}},
	}, Steps: map[string][]string{
		"amount.ts": {"imports"}, "qty.ts": {"imports"}, "total.ts": {"imports"}, "unit.ts": {"imports"},
	}, Unlinked: []TestGap{{Path: "unknown.ts", Reason: "no_link"}}}
	if !reflect.DeepEqual(out.TestPlan, want) || len(out.Tests) != 4 || out.Tests[0].Path != "a.test.ts" || out.Gaps {
		t.Fatalf("first round or full candidate list changed unexpectedly: %#v %v", out.TestPlan, out.Tests)
	}
	focused, err := Run(t.Context(), Request{Dir: r.dir, Scope: Tracked, TestsOnly: true})
	if err != nil || !reflect.DeepEqual(focused.TestPlan, want) || focused.Review == nil || focused.Review.Context != nil ||
		focused.Review.Groups != nil || focused.Patterns != nil || focused.Gaps != out.Gaps {
		t.Fatal("focused check should preserve test choices while skipping optional history and excerpts", err)
	}
	for _, f := range out.Changes {
		if !slices.Equal(f.TestRoute, want.byTarget()[f.Path]) {
			t.Errorf("inconsistent nearest test for %s: %v", f.Path, f.TestRoute)
		}
	}
	r.write("z.test.ts", "import './amount';\n// changing only this test\n")
	out = r.report(Tracked)
	want.First[0].Routes = want.First[0].Routes[1:]
	want.First = append([]TestPick{{"z.test.ts", [][]string{{"z.test.ts", "amount.ts"}, {"z.test.ts"}}}}, want.First...)
	if !reflect.DeepEqual(out.TestPlan, want) || len(out.Tests) != 4 || r.cmd("write-tree") != index {
		t.Fatalf("changed test should rank first: %#v", out.TestPlan)
	}
	if r.report(Scan).TestPlan != nil || r.report(Staged).TestPlan != nil {
		t.Fatal("inventory-only or empty comparison suggested a test run")
	}
}

func TestTestPlanDoesNotCombineRevisions(t *testing.T) {
	r := newRepo(t)
	r.write("price.ts", "// price\nexport const n = 2;\n")
	r.write("helper.ts", "import './price';\n")
	r.write("old.test.ts", "import './price';\n")
	r.write("other.ts", "export const n = 2;\n")
	r.write("other.test.ts", "import './other';\n")
	r.save()
	req := Request{Dir: r.dir, Scope: FollowUp, Plan: samplePlan(r.cmd("rev-parse", "HEAD"))}
	req.Plan.Findings = append(req.Plan.Findings, req.Plan.Findings[0])
	r.write("other.ts", "export const n = 4;\n")
	out, err := Run(t.Context(), req)
	if err != nil || out.TestPlan == nil || len(out.TestPlan.First) != 1 || out.TestPlan.First[0].Path != "old.test.ts" ||
		len(out.TestPlan.First[0].Routes) != 1 || len(out.TestPlan.Unlinked) > 0 {
		t.Fatal("expected one route to the unchanged plan file alone", out.TestPlan, err)
	}
	r.cmd("rm", "-q", "price.ts")
	r.write("new.test.ts", "import './helper';\n")
	r.cmd("add", "new.test.ts")
	out, err = Run(t.Context(), req)
	if err != nil || out.TestPlan == nil || len(out.TestPlan.First) != 0 || !slices.Equal(out.TestPlan.Unlinked, []TestGap{{Path: "price.ts", Reason: "removed"}}) ||
		len(out.Tests) != 1 || !out.Tests[0].Previous || out.Tests[0].Path != "old.test.ts" {
		t.Fatal("historical route must remain an alternative only", out.TestPlan, out.Tests, err)
	}
	r.cmd("rm", "-q", "old.test.ts")
	out = r.report(Staged)
	if len(out.Tests) != 1 || len(out.TestPlan.First) != 1 || out.TestPlan.First[0].Path != "new.test.ts" ||
		!slices.Equal(out.TestPlan.Unlinked, []TestGap{{Path: "old.test.ts", Reason: "removed"}, {Path: "price.ts", Reason: "removed"}}) {
		t.Fatal("removed test should never be suggested", out.TestPlan, out.Tests)
	}
}

func TestTestPlanShortestRoutesAndLimits(t *testing.T) {
	files := []codemap.ScanFile{
		{Path: "a", Test: true},
		{Path: "b", Test: true},
		{Path: "c", TestDistance: 1, Callers: []int{0, 0, 3}},
		{Path: "d", TestDistance: 1, Callers: []int{0, 2}},
		{Path: "e", TestDistance: 2, Callers: []int{2, 3}},
		{Path: "f", TestDistance: 3, Callers: []int{4}},
		{Path: "g", TestDistance: 4, Callers: []int{5}},
		{Path: "h", TestDistance: 1, Callers: []int{2, 1}},
	}
	targets := map[string]bool{"a": true, "e": true, "f": true, "g": true, "h": true, "missing": true}
	for budget := 0; budget <= 24; budget++ {
		plan := planTests(files, targets, nil, 3, budget)
		if budget == 0 && !plan.Limited || budget == 24 && plan.Limited {
			t.Errorf("budget %d, limited %v", budget, plan.Limited)
		}
		first := []TestPick{
			{"a", [][]string{{"a"}, {"a", "c", "e"}, {"a", "c", "e", "f"}}},
			{"b", [][]string{{"b", "h"}}},
		}
		if !reflect.DeepEqual(plan.First, first) || !slices.Equal(plan.Unlinked, []TestGap{{"g", "too_far", 4}, {"missing", "outside_map", 0}}) {
			t.Fatalf("budget %d, cycle, tie or depth error: %#v", budget, plan)
		}
	}
}

// Check the heap against a fresh count on every step for all 4,096 ways
// that three test files could import four source files.
func TestTestPlanRecountsRemainingTargets(t *testing.T) {
	for pattern := 0; pattern < 1<<12; pattern++ {
		files := []codemap.ScanFile{{Path: "a", Test: true}, {Path: "b", Test: true}, {Path: "c", Test: true}}
		targets := make(map[string]bool)
		for i, name := range []string{"d", "e", "f", "g"} {
			f := codemap.ScanFile{Path: name}
			targets[name] = true
			for _, id := range []int{2, 0, 1} {
				if pattern&(1<<(3*i+id)) != 0 {
					f.Callers = append(f.Callers, id)
					f.TestDistance = 1
				}
			}
			files = append(files, f)
		}
		got := planTests(files, targets, nil, 3, 12)
		var want []TestPick
		for {
			var best TestPick
			for id, test := range files[:3] {
				item := TestPick{Path: test.Path}
				for _, file := range files[3:] {
					if targets[file.Path] && slices.Contains(file.Callers, id) {
						item.Routes = append(item.Routes, []string{test.Path, file.Path})
					}
				}
				if len(item.Routes) > len(best.Routes) {
					best = item
				}
			}
			if best.Path == "" {
				break
			}
			want = append(want, best)
			for _, route := range best.Routes {
				delete(targets, route[1])
			}
		}
		if got.Limited || len(got.Unlinked) != len(targets) || !slices.EqualFunc(got.First, want, func(a, b TestPick) bool { return reflect.DeepEqual(a, b) }) {
			t.Fatalf("connections %012b: got %#v, want %#v", pattern, got, want)
		}
	}
}

func BenchmarkSharedTestPlan(b *testing.B) {
	files := make([]codemap.ScanFile, 12000)
	targets := map[string]bool{}
	for i := range files {
		f := &files[i]
		f.Path = fmt.Sprintf("%05d", i)
		switch {
		case i < 6000:
			f.Test = true
		case i == 6000:
			f.TestDistance = 1
			for j := 0; j < i; j++ {
				f.Callers = append(f.Callers, j)
			}
		default:
			targets[f.Path] = true
			f.TestDistance = 2
			f.Callers = []int{6000}
		}
	}
	for b.Loop() {
		p := planTests(files, targets, nil, 3, maxTestChoices)
		if !p.Limited || len(p.First) != 1 || len(p.First[0].Routes) != len(targets) {
			b.Fatal("missing assignments")
		}
	}
}

func TestTestPlanNodeLaunchFollowsOnlySelectedContents(t *testing.T) {
	r := newRepo(t)
	const helper, launcher, test = "lib/format.mjs", "cmd/cli.mjs", "test/command.test.cjs"
	const injected = `const cp=require("node:child_process");
      const output=cp.execFileSync(process.execPath,["../cmd/cli.mjs"],{cwd:__dirname});
      assert.equal(output.toString(), "4");`
	r.write(helper, "export const format=String;\n")
	r.write(launcher, "import {format} from '../lib/format.mjs';\nconsole.log(format(4));\n")
	r.write(test, injected)
	r.save()
	r.write(helper, "export function format(value) {return value.toFixed(2)}\n")
	r.cmd("add", helper)
	r.write(test, "// Unstaged replacement\n")
	staged := r.report(Staged)
	want := []string{test, launcher, helper}
	if staged.TestPlan == nil || !slices.Equal(staged.TestPlan.Steps[helper], []string{"launches", "imports"}) ||
		len(staged.Changes) != 1 || !slices.Equal(staged.Changes[0].TestRoute, want) || len(staged.Tests) != 1 ||
		staged.Tests[0].Previous || staged.Gaps {
		t.Fatal("staged link missing", staged.TestPlan)
	}
	if staged.Review == nil || staged.Review.Context == nil || len(staged.Review.Context.Passes) != 1 {
		t.Fatal("missing context")
	}
	var sawTest bool
	for _, span := range staged.Review.Context.Passes[0].Excerpts {
		if span.Path == test && span.Kind == "test" && span.Reason == "test_link" && slices.Equal(span.TestRoute, want) {
			sawTest = true
		}
	}
	if !sawTest {
		t.Fatal("preview missed current test")
	}
	tracked := r.report(Tracked)
	if tracked.TestPlan == nil || len(tracked.TestPlan.Steps) != 0 || !slices.Contains(tracked.TestPlan.Unlinked, TestGap{Path: helper, Reason: "no_link"}) {
		t.Fatal("unselected launch influenced working tree", tracked.TestPlan)
	}
	r.write(test, injected)
	r.cmd("rm", launcher)
	removed := r.report(Staged)
	if len(removed.Tests) != 1 || !removed.Tests[0].Previous || len(removed.TestPlan.Steps) != 0 || hasCheck(removed, "lost_import", test) {
		t.Fatal("removed script turned into a recommendation or import warning", removed)
	}
}
