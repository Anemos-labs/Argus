package localcheck

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/testcoverage"
)

func (r repo) covered(scope Scope, ref, filename string) Report {
	r.t.Helper()
	x, err := Run(r.t.Context(), Request{Dir: r.dir, Scope: scope, Ref: ref, Coverage: []testcoverage.Input{{File: filepath.Join(r.dir, filename)}}})
	if err != nil || x.Coverage == nil {
		r.t.Fatal("coverage", err)
	}
	return x
}

func TestCoverageUsesSelectedTreeAndSkipsDeletionAnchors(t *testing.T) {
	r := newRepo(t)
	r.write("app.py", "gone = 1\nunchanged = 2\nbefore = 3\nnext = 4\n")
	r.write("test_app.py", "assert True\n")
	r.save()
	r.write("app.py", "unchanged = 2\nstaged = 3\nnext = 4\n")
	r.write("test_app.py", "assert False\n")
	r.cmd("add", "--all")
	r.write("app.py", "unchanged = 2\nstaged = 3\nworking = 4\n")
	r.write("input.info", "SF:app.py\nDA:1,0\nDA:2,1\nDA:3,0\nend_of_record\nSF:test_app.py\nDA:1,0\nend_of_record\n")
	for _, tc := range []struct {
		scope Scope
		count testcoverage.Counts
		lines int
	}{
		{Staged, testcoverage.Counts{Hit: 1}, 1},
		{Unstaged, testcoverage.Counts{Missed: 1}, 1},
		{Tracked, testcoverage.Counts{Hit: 1, Missed: 1}, 2},
		{Scan, testcoverage.Counts{Hit: 1, Missed: 2}, 0},
	} {
		x := r.covered(tc.scope, "", "input.info")
		c := x.Coverage
		if c.Lines != tc.count || len(c.Files) != 1 || c.Files[0].Path != "app.py" || c.Files[0].Edited != tc.lines || x.Gaps != r.report(tc.scope).Gaps {
			t.Fatalf("scope %s: %+v", tc.scope, c)
		}
	}
	r.cmd("commit", "-qm", "staged edit")
	if x := r.covered(Base, "HEAD^", "input.info"); x.Coverage.Lines != (testcoverage.Counts{Hit: 1}) {
		t.Fatal(x.Coverage)
	}
}

func TestNestedGoCoverageKeepsModulePathsPrivate(t *testing.T) {
	r := newRepo(t)
	r.write("go.mod", "module example.invalid/root\ngo 1.22\n")
	r.write("main.go", "package main\nfunc main(){}\n")
	r.write("third/go.mod", "module example.invalid/private-package\ngo 1.22\n")
	r.write("third/a.go", "package demo\nfunc Add() int {return 4}\n")
	r.write("third/a_test.go", "package demo\nfunc TestAdd(){_=Add()}\n")
	r.save()
	r.write("third/a.go", "package demo\nfunc Add() int {return 8}\n")
	r.write("stats.out", "mode: atomic\nexample.invalid/private-package/a.go:2.16,2.26 1 0\n")
	for _, scope := range []Scope{Scan, Tracked} {
		x := r.covered(scope, "", "stats.out")
		c := x.Coverage
		data, _ := json.Marshal(x)
		if c.Blocks.Missed != 1 || c.Unmatched != 0 || strings.Contains(string(data), "private-package") || strings.Contains(string(data), "stats.out") || strings.Contains(string(data), r.dir) {
			t.Fatalf("scope %s: %+v", scope, c)
		}
		if scope == Tracked && (len(x.Changes) != 1 || !slices.Equal(x.Changes[0].TestRoute, []string{"third/a_test.go", "third/a.go"})) {
			t.Fatal("static route was lost", x.Changes)
		}
	}
}

func TestCoverageOmitsUnchangedMovedAndDeletedFiles(t *testing.T) {
	r := newRepo(t)
	r.write("remove.ts", "export const x = 1;\n")
	r.write("move.ts", "export const y = 2;\n")
	r.write("shorten.ts", "a();\nb();\n")
	r.save()
	r.cmd("mv", "move.ts", "renamed.ts")
	r.cmd("rm", "remove.ts")
	r.write("shorten.ts", "a();\n")
	r.write("report.info", "SF:renamed.ts\nDA:1,1\nend_of_record\nSF:shorten.ts\nDA:1,1\nend_of_record\n")
	if x := r.covered(Tracked, "", "report.info"); len(x.Coverage.Files) != 0 {
		t.Fatal("counted a deletion or move", x.Coverage)
	}
}

func TestScanPrioritiesCombineMissesLostLinksAndHistory(t *testing.T) {
	r := newRepo(t)
	r.write("price.ts", "export const price=5\n")
	r.write("checkout.ts", "import './price'\n")
	r.write("checkout.test.ts", "import './checkout'\n")
	r.write("tax.test.ts", "import './tax'\n")
	r.write("tax.ts", "export const tax=0\n")
	r.write("currency.ts", "export const currency='CAD'\n")
	r.write("welcome.ts", "export const text='welcome'\n")
	for _, p := range []string{"basket", "order", "preview"} {
		r.write(p+".ts", "import './currency'\nimport './welcome'\n")
	}
	r.save()
	for _, n := range []string{"1", "2", "3"} {
		r.write("tax.ts", "export const tax="+n+"\n")
		r.write("currency.ts", "export const currency="+n+"\n")
		r.write("flags.ts", "export const disabled="+n+"\n")
		r.save()
	}
	r.cmd("switch", "-qc", "feature")
	r.cmd("rm", "checkout.test.ts")
	r.save()
	r.write("suite.info", "SF:tax.ts\nDA:1,0\nend_of_record\nSF:welcome.ts\nDA:1,1\nend_of_record\nSF:price.ts\nDA:1,0\nend_of_record\n")
	paths := func(p Report) []string {
		var names []string
		for _, i := range p.TestPriorities {
			names = append(names, p.Files[i].Path)
		}
		return names
	}
	p := r.covered(Scan, "main", "suite.info")
	if got := paths(p); !slices.Equal(got, []string{"tax.ts", "price.ts", "checkout.ts", "currency.ts", "flags.ts"}) {
		t.Fatalf("unexpected test priorities %v", got)
	}
	if p.Files[p.TestPriorities[0]].TestDistance != 1 || p.Files[p.TestPriorities[4]].RecentEdits != 3 ||
		!slices.Equal(p.Comparison.Lost, []string{"checkout.ts", "price.ts"}) {
		t.Fatal("missing or invented test evidence")
	}
	q, err := Run(t.Context(), Request{Dir: r.dir, Scope: Scan, Ref: "main", TestsOnly: true, Coverage: []testcoverage.Input{{File: filepath.Join(r.dir, "suite.info")}}})
	if err != nil || !slices.Equal(paths(p), paths(q)) || q.Patterns == nil {
		t.Fatal("focused scan must retain history and matching priorities", err)
	}
	if got := paths(r.report(Scan)); !slices.Equal(got, []string{"currency.ts", "flags.ts", "welcome.ts"}) {
		t.Fatalf("unexpected static order %v", got)
	}
	r.write("flags.ts", "export const disabled=4\n")
	if changed := r.report(Tracked); len(changed.TestPriorities) > 0 {
		t.Fatal("check inherited a repository-wide list")
	}
}

func TestCoverageDistinguishesLostTestLinksFromUnmeasuredCode(t *testing.T) {
	r := newRepo(t)
	r.write("cart.ts", "export const cart = 1;\n")
	r.write("cart.test.ts", "import './cart';\n")
	r.write("cost.ts", "export const cost = 1;\n")
	r.save()
	r.write("cart.ts", "export const cart = 2;\n")
	r.write("cart.test.ts", "runBrowserTest();\n")
	r.write("cost.ts", "export const cost = 2;\n")
	for _, count := range []string{"0", "1"} {
		r.write("result.info", "SF:cart.ts\nDA:1,"+count+"\nend_of_record\nSF:cost.ts\nDA:1,"+count+"\nend_of_record\n")
		x := r.covered(Tracked, "", "result.info")
		if !hasCheck(x, "test_link_lost", "cart.ts") || !hasCheck(x, "check_tests", "cost.ts") {
			t.Fatal("a measurement changed the static map")
		}
		for _, c := range x.Checks {
			if (c.Kind == "test_link_lost" || c.Kind == "check_tests") && strings.Contains(c.Message, "reached edits") != (count == "1") {
				t.Fatalf("wrong execution advice for %s hit(s): %s", count, c.Message)
			}
		}
	}
}
