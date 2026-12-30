package codemap

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompareTestLinksAcrossRevisions(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	base := r.commit(map[string]string{
		"checkout.test.ts": "import {total} from './cart'; total()",
		"cart.ts":          "import {value} from './price'; export function total(){return value}",
		"price.ts":         "export const value=42",
		"old.ts":           "export const sale=10",
		"old.test.ts":      "import {sale} from './old'; void sale",
		"unused.ts":        "export const temp=1",
		"removed.test.ts":  "import {temp} from './unused'; void temp",
		"added.ts":         "export const checkout=0",
	})
	r.git("rm", "--quiet", "removed.test.ts", "unused.ts", "old.test.ts")
	r.git("mv", "old.ts", "new.ts")
	head := r.commit(map[string]string{
		"cart.ts":       "export function total(){return 0}",
		"added.test.ts": "import {checkout} from './added'; void checkout",
	})
	maps, err := ScanRevisions(t.Context(), r.req.Dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	changes := maps.CompareTestLinks()
	if !slices.Equal(changes.Lost, []string{"new.ts", "price.ts"}) || !slices.Equal(changes.Gained, []string{"added.ts"}) {
		t.Fatal(changes)
	}
	edited := map[string]bool{"cart.ts": true, "new.ts": true, "old.ts": true, "old.test.ts": true, "removed.test.ts": true, "unused.ts": true, "added.test.ts": true}
	loss := changes.Summary(edited)
	want := &LostTestLinks{Base: base, Files: 2, Outside: 1, Examples: []EarlierTestPath{
		{Path: "price.ts", Route: []string{"checkout.test.ts", "cart.ts", "price.ts"}, Outside: true},
		{Path: "new.ts", Route: []string{"old.test.ts", "old.ts"}},
	}}
	if !reflect.DeepEqual(loss, want) {
		t.Fatalf("loss %+v, want %+v", loss, want)
	}
	if strings.Contains(fmt.Sprint(changes.EarlierSteps), "added.test.ts") {
		t.Fatal("included the current test in the old graph")
	}
	maps.Before.Partial = true
	if maps.CompareTestLinks().Summary(edited) != nil {
		t.Error("comparison trusted a partial base")
	}
	maps.Before.Partial = false
	maps.After.Partial = true
	if maps.CompareTestLinks().Summary(edited) != nil {
		t.Error("comparison trusted a partial head")
	}
}

func TestCompareTestLinksPreservesAlternateRoutes(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	base := r.commit(map[string]string{
		"test_total.py": "from total import count\nassert count == 3",
		"total.py":      "count=3",
		"bridge.py":     "from total import count",
	})
	r.git("rm", "--quiet", "test_total.py")
	head := r.commit(map[string]string{"test_other.py": "from bridge import count\nassert count>0"})
	maps, err := ScanRevisions(t.Context(), r.req.Dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	d := maps.CompareTestLinks()
	if len(d.Lost) != 0 || !slices.Equal(d.Gained, []string{"bridge.py"}) || d.Summary(nil) != nil {
		t.Fatal("a longer test path should still count", d)
	}
}

func TestCompareTestLinksBoundsLongChainsAndUsesDifferentTests(t *testing.T) {
	t.Parallel()
	var before, after []ScanFile
	for i := range maxFiles - 4 {
		p := fmt.Sprintf("f%05d", i)
		before = append(before, ScanFile{Path: p, TestDistance: i + 1, Callers: []int{max(0, i-1)}})
		after = append(after, ScanFile{Path: p})
	}
	before[0].Callers = []int{len(before)}
	before = append(before, ScanFile{Path: "all.test.ts", Test: true})
	before = append(before, ScanFile{Path: "z.ts", TestDistance: 2, Callers: []int{0}})
	after = append(after, ScanFile{Path: "z.ts"})
	before = append(before, ScanFile{Path: "other.ts", TestDistance: 1, Callers: []int{len(before) + 1}}, ScanFile{Path: "z.test.ts", Test: true})
	after = append(after, ScanFile{Path: "other.ts"})
	maps := Revisions{Before: ScanReport{Files: before}, After: ScanReport{Files: after}}
	d := maps.CompareTestLinks()
	got := d.Summary(map[string]bool{"all.test.ts": true, "z.test.ts": true})
	if got == nil || got.Files != len(after) || got.Outside != len(after) || len(got.Examples) != maxTestLinkExamples ||
		got.Examples[0].Route[0] != "all.test.ts" || got.Examples[1].Route[0] != "z.test.ts" {
		t.Fatalf("missing short examples of different tests %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil || len(raw) > 1400 || strings.Contains(string(raw), "f11990") {
		t.Fatal("unbounded sample", len(raw), err)
	}
}

func TestReviewTestLossesUseOnlyTheTwoPRTrees(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	fork := r.commit(map[string]string{
		"common.ts":    "export const cost=3",
		"cart.ts":      "import {cost} from './common'; export const total=cost",
		"cart.test.ts": "import {total} from './cart'; void total",
		"unused.ts":    "export const count=1",
	})
	r.git("rm", "-q", "cart.test.ts")
	head := r.commit(nil)
	r.git("checkout", "-q", "--detach", fork)
	advanced := r.commit(map[string]string{
		"extra.test.ts": "import {cost} from './common'; import {count} from './unused'; void cost; void count",
	})
	r.req.Head, r.req.MergeBase = head, fork
	var links ReviewLinks
	r.req.CaptureReviewLinks = func(g ReviewLinks) { links = g }
	want := &LostTestLinks{Base: fork, Files: 2, Outside: 2, Examples: []EarlierTestPath{
		{Path: "cart.ts", Route: []string{"cart.test.ts", "cart.ts"}, Outside: true},
		{Path: "common.ts", Route: []string{"cart.test.ts", "cart.ts", "common.ts"}, Outside: true},
	}}
	for _, tip := range []string{fork, advanced, advanced, fork} {
		r.req.Base = tip
		readReport(t, r.req)
		got := links.LostTests(fork, head)
		if !reflect.DeepEqual(got, want) || links.LostTests(head, fork) != nil || links.LostTests(advanced, head) != nil {
			t.Fatalf("wrong comparison on %s: %+v", tip, got)
		}
		if len(links.Routes(head, []string{"common.ts"}, func(string) bool { return true })) > 0 {
			t.Fatal("target test entered the PR")
		}
		b := r.req
		b.Head, b.MergeBase, b.Dir = "", "", "unused"
		scan, err := Scan(t.Context(), b, nil)
		if err != nil || scan.Base != tip || scan.Tests == 0 || (tip == advanced && scan.Tests != 2) {
			t.Fatal("optional PR scan modified the saved map", err, scan.Tests)
		}
	}
	for _, exclude := range []string{"cart.test.ts", "cart.ts"} {
		r.req.ExcludePattern = func(p string) bool { return p == exclude }
		readReport(t, r.req)
		if got := links.LostTests(fork, head); got != nil {
			t.Fatal("path through excluded file", got)
		}
	}
	r.req.ExcludePattern = nil
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := Analyze(ctx, r.req); err != nil || links.LostTests(fork, head) != nil {
		t.Fatal("optional comparison used the review's last seconds", err)
	}
}

func TestReviewTestLossDoesNotTrustPackagingAlone(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"theme.css":  "body{color:black}",
		"ui_test.go": "package ui\nimport _ \"embed\"\n//go:embed theme.css\nvar Content string\n",
	})
	r.req.Head = r.commit(map[string]string{"ui_test.go": "package ui\nvar Content string\n"})
	m, err := ScanRevisions(t.Context(), r.req.Dir, r.req.Base, r.req.Head)
	if err != nil || len(m.CompareTestLinks().Lost) != 1 {
		t.Fatal("invalid packaging fixture", err)
	}
	if got := m.CompareTestLinks().Summary(map[string]bool{"ui_test.go": true}); got != nil {
		t.Fatal("package contents were treated as test evidence", got)
	}
}

func BenchmarkLostTestsOnLargePR(b *testing.B) {
	const test = "all.test.ts"
	files := map[string]*file{test: {Size: 128}}
	names := []string{test}
	for i := 1; i < maxFiles; i++ {
		p := fmt.Sprintf("lib/file%05d.ts", i)
		names = append(names, p)
		files[p] = &file{OID: fmt.Sprintf("%040x", i), Size: 420}
	}
	links := []Link{{test, names[1], "imports"}}
	for i, p := range names[1:] {
		for d := range 8 {
			links = append(links, Link{p, names[(i+d+1)%(maxFiles-1)+1], "imports"})
		}
	}
	fork := &snapshot{Base: strings.Repeat("a", 40), Files: files, resolved: graph{paths: names, links: links}}
	head := &snapshot{Base: strings.Repeat("b", 40), Files: files, resolved: graph{paths: names, links: links[1:]}}
	delta := tree{files: []entry{{path: test}}}
	b.ReportAllocs()
	for b.Loop() {
		got := (git{}).lostTests(b.Context(), Request{}, fork, head, delta)
		if got == nil || got.Outside != maxFiles-1 {
			b.Fatal("incomplete comparison")
		}
	}
}
