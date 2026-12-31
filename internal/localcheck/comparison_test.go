package localcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func (r repo) scanFrom(ref string) Report {
	r.t.Helper()
	p, err := Run(r.t.Context(), Request{Dir: r.dir, Scope: Scan, Ref: ref})
	if err != nil || p.Comparison == nil || p.MergeBase == "" || p.Review != nil {
		r.t.Fatal("expected a branch scan", err, p)
	}
	return p
}

func TestScanBranchUsesForkAndBothGraphs(t *testing.T) {
	r := newRepo(t)
	r.write("app.ts", "import './money'\n")
	r.write("money.ts", "export const cents=2\n")
	r.write("app.test.ts", "import './app'\n")
	r.write("box.ts", "export const units=1\n")
	r.write("unused.ts", "export const n=9\n")
	r.save()
	common := r.cmd("rev-parse", "HEAD")
	r.cmd("branch", "topic")
	r.cmd("rm", "app.test.ts")
	r.write("unrelated.ts", "import './app'\n")
	r.save()
	r.cmd("switch", "topic")
	r.cmd("mv", "money.ts", "price.ts")
	r.cmd("rm", "app.test.ts", "unused.ts")
	r.write("app.ts", "import './price'\n")
	r.write("box.test.ts", "import './box'\nimport './fresh'\n")
	r.write("fresh.ts", "export const value=13\n")
	r.save()
	r.write("staged.test.ts", "import './app'\n")
	r.cmd("add", "staged.test.ts")
	r.write("box.test.ts", "")
	p := r.scanFrom("main")
	c := p.Comparison
	if p.MergeBase != common || p.Head != r.cmd("rev-parse", "HEAD") || p.BeforeTree != r.cmd("rev-parse", common+"^{tree}") ||
		c.Before.Files != 5 || c.Before.Tests != 1 || p.Map.Files != 5 || p.Map.Tests != 1 || p.Map.Links != 3 {
		t.Fatal("unexpected baseline or checkout in comparison", c.Before, p.Map)
	}
	if !maps.Equal(c.Moves, map[string]string{"price.ts": "money.ts"}) ||
		!slices.Equal(p.ScanTestRoute("box.ts"), []string{"box.test.ts", "box.ts"}) ||
		p.ScanTestRoute("price.ts") != nil || p.ScanTestRoute("missing.ts") != nil ||
		!slices.Equal(c.Lost, []string{"app.ts", "price.ts"}) || !slices.Equal(c.Gained, []string{"box.ts"}) ||
		!maps.Equal(c.EarlierSteps, map[string]string{"money.ts": "app.ts", "app.ts": "app.test.ts"}) {
		t.Fatal("routes must stay in their own revision", c)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"staged.test.ts", "unused.ts", "unrelated.ts", "export const", "import './", "main", r.dir, r.cmd("rev-parse", "HEAD:price.ts")} {
		if strings.Contains(string(data), s) {
			t.Fatalf("unexpected information in report %q", s)
		}
	}
	equal := r.scanFrom("HEAD")
	if equal.BeforeTree != equal.AfterTree || len(equal.Comparison.Lost)+len(equal.Comparison.Gained)+len(equal.Comparison.Moves) != 0 {
		t.Fatal("comparing one commit produced changes", equal.Comparison)
	}
	if plain := r.report(Scan); plain.Comparison != nil || plain.MergeBase != "" || len(plain.Files) != len(p.Files) {
		t.Fatal("plain scan changed", plain)
	}
}

func TestScanGroupClassificationAndMoves(t *testing.T) {
	r := newRepo(t)
	r.write("a.ts", "import './b'\nimport './c'\n")
	r.write("b.ts", "import './a'\n")
	r.write("c.ts", "import './a'\n")
	r.write("x.ts", "import './y'\n")
	r.write("y.ts", "import './x'\n")
	same := "export const tag = '" + strings.Repeat("y", 300) + "'\n"
	for _, name := range []string{"copy1.ts", "copy2.ts", "copy3.ts"} {
		r.write(name, same)
	}
	r.write("hub.ts", "export const shared=34\n")
	for i := range 3 {
		r.write(fmt.Sprintf("caller%d.ts", i), "import './hub'\n")
	}
	r.save()
	r.cmd("mv", "copy2.ts", "moved.ts")
	r.cmd("rm", "y.ts")
	r.write("x.ts", "export const x=7\n")
	r.write("z.ts", "import './a'\n")
	r.write("a.ts", "import './b'\nimport './c'\nimport './z'\n")
	r.write("u.ts", "import './v'\n")
	r.write("v.ts", "import './u'\n")
	r.write("hub.test.ts", "import './hub'\n")
	r.save()
	p := r.scanFrom("HEAD~1")
	c := p.Comparison
	if len(p.Checks) != 4 || len(c.Earlier) != 3 {
		t.Fatal(p.Checks, c.Earlier)
	}
	loop, fresh, copies := p.Checks[0], p.Checks[1], p.Checks[2]
	if loop.Kind != "import_cycle" || loop.Status != "changed" || !slices.Equal(loop.Related, []string{"b.ts", "a.ts"}) ||
		!slices.Equal(paths(p.Files, loop.Members), []string{"a.ts", "b.ts", "c.ts", "z.ts"}) ||
		fresh.Path != "u.ts" || fresh.Status != "new" || copies.Kind != "identical_files" || copies.Status != "same" ||
		c.Moves["moved.ts"] != "copy2.ts" || p.Checks[3].Kind != "shared_path" || p.Checks[3].Status != "new" {
		t.Fatal("wrong group classification", p.Checks, c.Moves)
	}
	if !slices.Equal(c.Earlier[0].Current, []int{0}) || !slices.Equal(c.Earlier[0].Paths, []string{"a.ts", "b.ts", "c.ts"}) ||
		len(c.Earlier[1].Current)+len(c.Earlier[2].Current) != 0 || c.Earlier[1].Paths[0] != "x.ts" || c.Earlier[2].Kind != "shared_path" ||
		!slices.Equal(c.Gained, []string{"hub.ts"}) {
		t.Fatal("missing previous membership", c)
	}
	s := r.report(Scan)
	if s.Checks[0].Status != "" || !slices.Equal(s.Checks[0].Members, loop.Members) {
		t.Fatal("ordinary scan should show every loop member", s.Checks)
	}
	r.cmd("mv", "copy1.ts", "next.ts")
	r.cmd("mv", "copy3.ts", "later.ts")
	r.save()
	p = r.scanFrom("HEAD^")
	if len(p.Comparison.Moves) > 0 || p.Checks[2].Status != "changed" {
		t.Fatal("do not guess between identical moves", p.Comparison, p.Checks)
	}
}

func TestComparedGroupsHandleSplitsMergesAndMissingFiles(t *testing.T) {
	parts := func(groups ...[]int) codemap.ScanReport {
		s := codemap.ScanReport{Copies: groups}
		for i := range 7 {
			s.Files = append(s.Files, codemap.ScanFile{Path: fmt.Sprintf("%d.ts", i)})
		}
		return s
	}
	one := parts([]int{0, 1, 2, 3}, []int{4, 5})
	many := parts([]int{0, 1}, []int{2, 3}, []int{4, 5})
	one.Partial = true
	for _, pair := range []codemap.Revisions{{Before: one, After: many}, {Before: many, After: one}} {
		p := Report{Scope: Scan, MergeBase: "earlier"}
		p.populate(pair, changes.Diff{}, nil, nil)
		c := p.Comparison
		if p.Map.PreviousPartial != pair.Before.Partial || c.Before.Partial != pair.Before.Partial || p.Map.Partial != pair.After.Partial ||
			len(c.Earlier) != len(pair.Before.Copies)-1 || p.Checks[0].Status != "changed" || p.Checks[len(p.Checks)-1].Status != "same" {
			t.Fatal("wrong split or merge", p.Checks, c)
		}
		for _, g := range c.Earlier {
			want := []int{0}
			if len(pair.After.Copies) == 3 {
				want = append(want, 1)
			}
			if !slices.Equal(g.Current, want) {
				t.Fatal("earlier membership", g)
			}
		}
		check := Report{Scope: Base}
		check.groups(pair)
		if (len(check.Checks) == 0) != (len(pair.After.Copies) == 3) {
			t.Fatal("surviving subsets should stay out of change checks", check.Checks)
		}
	}
}

func TestScanLostTestChainStoresOneStepPerFile(t *testing.T) {
	const length = 12000
	files := make([]codemap.ScanFile, length)
	for i := range files {
		files[i] = codemap.ScanFile{Path: fmt.Sprintf("f%d", i), TestDistance: length - i - 1, Callers: []int{i + 1}}
	}
	files[length-1] = codemap.ScanFile{Path: "suite.test.ts", Test: true}
	current := make([]codemap.ScanFile, length-1)
	for i := range current {
		current[i].Path = files[i].Path
	}
	c := compareTests(codemap.Revisions{Before: codemap.ScanReport{Files: files}, After: codemap.ScanReport{Files: current}})
	if len(c.Lost) != length-1 || len(c.EarlierSteps) != length-1 || c.EarlierSteps["f0"] != "f1" || c.EarlierSteps["f11998"] != "suite.test.ts" {
		t.Fatal("incomplete prior route data")
	}
}

func TestScanRequiresOneLocalMergeBase(t *testing.T) {
	r := newRepo(t)
	r.write("a.ts", "export const a=2\n")
	r.save()
	base := r.cmd("rev-parse", "HEAD")
	tree := r.cmd("rev-parse", "HEAD^{tree}")
	a := r.cmd("commit-tree", tree, "-p", base, "-m", "a")
	b := r.cmd("commit-tree", tree, "-p", base, "-m", "b")
	r.cmd("update-ref", "HEAD", r.cmd("commit-tree", tree, "-p", a, "-p", b, "-m", "left"))
	other := r.cmd("commit-tree", tree, "-p", b, "-p", a, "-m", "right")
	for _, ref := range []string{other, r.cmd("commit-tree", tree, "-m", "unrelated")} {
		if _, err := Run(t.Context(), Request{Scope: Scan, Dir: r.dir, Ref: ref}); !errors.Is(err, errHistory) {
			t.Fatalf("expected a branch point error for %s, got %v", ref, err)
		}
	}
	for _, ref := range []string{"--all", "missing", "HEAD^{tree}", "unsafe value"} {
		if _, err := Run(t.Context(), Request{Scope: Scan, Dir: r.dir, Ref: ref}); !errors.Is(err, errRef) {
			t.Fatalf("expected an invalid revision error for %s, got %v", ref, err)
		}
	}
}
