package codemap

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPatternsUsePriorEditsWithoutInventingCoverage(t *testing.T) {
	r := synthetic(t)
	r.commit(map[string]string{"init.md": "hello"})
	const changed = "shop/checkout.ts"
	const test = "tests/ui/purchase.cjs"
	for i := range 4 {
		files := map[string]string{changed: fmt.Sprintf("export const total=%d", i), "ignored/helper.ts": fmt.Sprint(i), "generated/body.js": fmt.Sprint(i)}
		if i != 1 {
			files[test] = fmt.Sprintf("const {test}=require('node:test'); test('visit %d',()=>{});", i)
		}
		r.req.Base = r.commit(files)
	}
	// A snapshot made before the PR has no history. A PR can enrich it
	// without invalidating the exact base, even when every blob is reused.
	readReport(t, r.req)
	r.req.Head = r.commit(map[string]string{changed: "export const total=10", "tests/added.cjs": "const suite=require('node:test'); suite('new',()=>{});"})
	r.req.RecentChanges = true
	r.req.ExcludePattern = func(p string) bool { return strings.HasPrefix(p, "ignored/") }
	result := readReport(t, r.req)
	want := EditedPair{EditedPath{changed, 4, false}, EditedPath{test, 3, true}, 3}
	p := result.Patterns
	if p == nil || p.Compared != 4 || p.Broad != 0 || !slices.Equal(p.Together, []EditedPair{want}) ||
		!slices.Equal(p.Often, []EditedPath{want.File}) || result.Parsed != 0 {
		t.Fatalf("patterns %+v", p)
	}
	if slices.Contains(result.TestPaths, test) || strings.Contains(result.Context(12000), test) ||
		len(result.TestPaths) != 1 || result.TestPaths[0] != "tests/added.cjs" {
		t.Fatal("static report mixed with history", result.TestPaths)
	}
	if again := readReport(t, r.req); !reflect.DeepEqual(again.Patterns, p) {
		t.Fatal("warm results changed")
	}
	req := r.req
	req.Head, req.Dir = "", "missing"
	scan, err := Scan(t.Context(), req, r.req.ExcludePattern)
	if err != nil || scan.Patterns == nil || !slices.Equal(scan.Patterns.Together, []EditedPair{want}) || scan.Tests != 1 || scan.Links != 0 {
		t.Fatal(scan, err)
	}
	if len(scan.TestPriorities) != 1 || scan.Files[scan.TestPriorities[0]].Path != changed || scan.Files[scan.TestPriorities[0]].RecentEdits != 4 {
		t.Fatal("priority should use only the current baseline and eligible source", scan.TestPriorities)
	}
	for _, f := range scan.Files {
		if f.TestDistance != 0 || f.Path == "tests/added.cjs" {
			t.Fatal("PR tainted saved baseline")
		}
	}
	raw, _ := json.Marshal(scan.Patterns)
	for _, bad := range []string{"ignored", "generated", "visit", r.req.Base, r.req.Head, "added.cjs"} {
		if strings.Contains(string(raw), bad) {
			t.Fatal("unexpected detail in history")
		}
	}
	restricted, err := Scan(t.Context(), req, func(p string) bool { return p == test || req.ExcludePattern(p) })
	if err != nil || restricted.Patterns == nil || len(restricted.Patterns.Together) != 0 || len(restricted.Patterns.Often) != 1 {
		t.Fatal("exclusion changed", err)
	}
	r.req.Head = r.commit(map[string]string{test: "const {test}=require('node:test'); test('update',()=>{})"})
	if next := readReport(t, r.req); next.Patterns == nil || len(next.Patterns.Together) != 0 {
		t.Fatal("suggested an already edited neighbor")
	}
	r.req.MergeBase = r.git("rev-parse", r.req.Base+"~1")
	if next := readReport(t, r.req); next.Patterns != nil {
		t.Fatal("used intervening commits in an overlay")
	}
}

func TestHistoryCountsOneMergeAndStopsAtRecreation(t *testing.T) {
	r := synthetic(t)
	r.commit(map[string]string{"start": "root"})
	const a = "src/total with space.ts"
	b := strings.Repeat("b", 40)
	paths := []string{a, b, "old.js"}
	for i := range 3 {
		r.commit(map[string]string{a: fmt.Sprint(i), b: fmt.Sprint(i), "old.js": fmt.Sprint(i)})
	}
	r.git("rm", "-q", "old.js")
	r.git("commit", "-qm", "remove")
	r.git("switch", "-qc", "side")
	for i := range 4 {
		r.commit(map[string]string{a: fmt.Sprint(i + 10), b: fmt.Sprint(i + 10)})
	}
	r.git("switch", "-q", "main")
	r.git("merge", "--no-ff", "-qm", "integrate", "side")
	r.git("commit", "--allow-empty", "-qm", "empty")
	broad := map[string]string{a: "large", b: "large", "old.js": "created"}
	for i := range broadLimit {
		broad[fmt.Sprintf("docs/%d.md", i)] = "text"
	}
	r.commit(broad)
	head := r.commit(map[string]string{"old.js": "changed"})
	g, err := openGit(r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	w := g.recent(t.Context(), head, paths)
	if !w.valid(3) || w.Compared != 8 || w.Broad != 1 || !slices.Equal(w.Edits, []int{4, 4, 1}) ||
		!slices.Equal(w.Pairs, [][3]int{{0, 1, 4}}) {
		t.Fatalf("bad window %+v", w)
	}
	if g.recent(t.Context(), strings.Repeat("0", 40), paths) != nil {
		t.Fatal("unavailable history")
	}
}

func TestWindowRejectsIncompleteOrChangedMetadata(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	entry := ":100644 100644 " + b + " " + a + " M\x00"
	for _, raw := range []string{"", a, b + "\x00", a + "\x00" + b + "\x00", a + "\x00" + entry, a + "\x00" + entry + "file.go", a + "\x00:bad\x00file.go\x00"} {
		if w, err := readWindow(t.Context(), bufio.NewReader(strings.NewReader(raw)), []string{a}, []string{"file.go"}); err == nil || w != nil {
			t.Fatal("accepted invalid input")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readWindow(ctx, bufio.NewReader(strings.NewReader(a+"\x00")), []string{a}, nil); err != context.Canceled {
		t.Fatal(err)
	}
	for _, w := range []changeWindow{
		{Compared: 65, Edits: []int{3, 3}}, {Compared: 5, Broad: 2, Edits: []int{3, 4}},
		{Compared: 4, Edits: []int{4, 4}, Pairs: [][3]int{{0, 2, 4}}},
		{Compared: 4, Edits: []int{4, 4}, Pairs: [][3]int{{0, 1, 5}}},
		{Compared: 4, Edits: []int{4, 4}, Pairs: [][3]int{{0, 1, 3}, {0, 1, 4}}},
	} {
		if w.valid(2) {
			t.Fatal(w)
		}
	}
}

func TestRunnerNamesRequireBothLocationAndImport(t *testing.T) {
	for p, src := range map[string]string{
		"tests/ui/smoke.cjs": "const {test}=require('node:test');test('page',()=>{})",
		"e2e/shipping.ts":    "import {test} from '@playwright/test'; test('cart',()=>{})",
		"lib/test-cart.js":   "import {it} from 'vitest'; it('orders',()=>{})",
	} {
		if !candidateTest(p, parseFile(p, "", []byte(src))) {
			t.Fatal(p)
		}
	}
	for p, src := range map[string]string{
		"tests/ui/common.cjs": "// require('node:test')\nconst {session}=require('./browser.cjs')",
		"test/app.d.ts":       "import {test} from 'vitest'",
		"tools/bench.mjs":     "import test from 'node:test'",
		"test/helpers.js":     "export const test=1;",
		"test/runner.js":      "import {test} from '@playwright/test'; const helper=test.extend({});",
		"tests/assert.js":     "const t=require('node:test'); /hello/.test('page')",
		"tests/math.ts":       "export {test} from 'vitest'; test('example',()=>{});",
	} {
		if candidateTest(p, parseFile(p, "", []byte(src))) {
			t.Fatal(p)
		}
	}
}

func TestPatternThresholdsDeduplicationAndBounds(t *testing.T) {
	paths := []string{"source.ts", "Test.ts", "helper.ts", "churn.ts", "rare.ts", "another.ts", "page.ts", "service.ts"}
	// 3 of 6 qualifies, 3 of 7 does not. A ubiquitous helper needs
	// a quarter of its own edits to involve the source.
	w := changeWindow{Compared: 24, Edits: []int{6, 5, 12, 13, 7, 6, 5, 6}, Pairs: [][3]int{
		{0, 1, 3}, {0, 2, 3}, {0, 3, 3}, {1, 4, 3}, {1, 5, 3}, {5, 6, 5}, {5, 7, 5},
	}}
	eligible := func(p string) (bool, bool) { return p == paths[1], true }
	focus := map[string]bool{paths[0]: true, paths[4]: true, paths[5]: true}
	got := w.selectPatterns(paths, eligible, focus, focus)
	if got == nil || len(got.Together) != 4 || !got.Limited {
		t.Fatal(got)
	}
	var peers []string
	for _, p := range got.Together {
		peers = append(peers, p.Other.Path)
	}
	if !slices.Equal(peers, []string{paths[6], paths[7], paths[1], paths[2]}) {
		t.Fatal(peers)
	}
	for i := 1; i < len(paths); i++ {
		w.Edits[i] = 6
	}
	w.Pairs = nil
	for i := 1; i < len(paths); i++ {
		w.Pairs = append(w.Pairs, [3]int{0, i, 6})
	}
	only := map[string]bool{paths[0]: true}
	single := w.selectPatterns(paths, eligible, only, only)
	if len(single.Together) != 3 || !single.Limited {
		t.Fatal("unbounded file suggestions", single)
	}
	all := w.selectPatterns(paths, eligible, nil, nil)
	if len(all.Together) != len(paths)-1 || all.Limited {
		t.Fatal("scan lost pairs", all)
	}
}
