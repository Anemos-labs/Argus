package codemap

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestReviewTestRoutesStayOnOneRevision(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"price.ts":       "export const price = 5",
		"tax.ts":         "export const tax = 10",
		"cart.ts":        "import {price} from './price'; export const total = price",
		"submit.ts":      "import {total} from './cart'; export const due = total",
		"submit.test.ts": "import {due} from './submit'; check(due)",
	})
	// No bindings changed, so the cached graph also describes HEAD.
	readReport(t, r.req)
	r.req.Head = r.commit(map[string]string{"price.ts": "export const price = 9"})
	var live ReviewLinks
	r.req.CaptureReviewLinks = func(g ReviewLinks) { live = g }
	readReport(t, r.req)
	local, err := ScanRevisions(t.Context(), r.req.Dir, r.req.Base, r.req.Head)
	if err != nil {
		t.Fatal(err)
	}
	allow := func(string) bool { return true }
	want := [][]string{{"submit.test.ts", "submit.ts", "cart.ts", "price.ts"}}
	edits := []string{"price.ts"}
	for _, g := range []ReviewLinks{live, local.After.ReviewLinks} {
		consumers := g.Consumers(r.req.Head, "price.ts")
		if !reflect.DeepEqual(consumers, []string{"cart.ts"}) || len(g.Consumers(r.req.Base, "price.ts")) != 0 {
			t.Fatal("expected direct consumers of this commit only", consumers)
		}
		consumers[0] = "mutated"
		if !g.Links(r.req.Head, "cart.ts", "price.ts") {
			t.Fatal("consumer list aliases the graph")
		}
		if got := g.Routes(r.req.Head, edits, allow); !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
		for _, excluded := range want[0] {
			if len(g.Routes(r.req.Head, edits, func(p string) bool { return p != excluded })) != 0 {
				t.Fatal("crossed a withheld path", excluded)
			}
		}
		if len(g.Routes(r.req.Base, edits, allow)) != 0 || len(g.Routes(r.req.Head, edits, nil)) != 0 ||
			len(g.Routes(r.req.Head, []string{"price.ts", "submit.test.ts"}, allow)) != 0 {
			t.Fatal("selected an unverified or already assigned test")
		}
	}
	if data, err := json.Marshal(local.After); err != nil || strings.Contains(string(data), "ReviewLinks") {
		t.Fatal("exposed the review index")
	}
	// An old caller can still be in the impact map after the import moves.
	// It must never be stitched to an edge from the new graph.
	r.req.Head = r.commit(map[string]string{"cart.ts": "import {tax} from './tax'; export const total = tax"})
	report := readReport(t, r.req)
	assertLink(t, report, "cart.ts", "price.ts", "imports")
	if len(live.Consumers(r.req.Head, "price.ts")) != 0 {
		t.Fatal("old edge was offered as a current consumer")
	}
	if got := live.Routes(r.req.Head, edits, allow); len(got) != 0 {
		t.Fatalf("stale route %v", got)
	}
	want[0][3] = "tax.ts"
	if got := live.Routes(r.req.Head, []string{"tax.ts"}, allow); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	r.req.MergeBase = r.req.Base
	r.git("checkout", "-q", "-b", "other", r.req.Base)
	r.req.Base = r.commit(map[string]string{
		"submit.test.ts": "import {price} from './price'; check(price)",
		"new.test.ts":    "import {tax} from './tax'; check(tax)",
	})
	live = ReviewLinks{}
	if overlay := readReport(t, r.req); !overlay.PRIndex.Overlay {
		t.Fatal("expected a newer base")
	}
	if got := live.Routes(r.req.Head, []string{"tax.ts", "price.ts"}, allow); !reflect.DeepEqual(got, want) {
		t.Fatalf("used a test or caller from the newer target branch %v", got)
	}
	// A warm load must keep the target's own graph, never the topic's.
	r.req.Head, r.req.MergeBase = "", ""
	r.req.CaptureReviewLinks = func(ReviewLinks) { t.Fatal("unexpected index on refresh") }
	base := readReport(t, r.req)
	assertLink(t, base, "new.test.ts", "tax.ts", "imports")
	assertLink(t, base, "submit.test.ts", "price.ts", "imports")
}

func TestReviewTestRoutesIgnoreCyclesPackagingAndGuesses(t *testing.T) {
	t.Parallel()
	index := graph{paths: []string{"real_test.go", "far_test.go", "a", "b", "c", "target"},
		links: []Link{
			{"a", "target", "uses"}, {"b", "a", "imports"}, {"a", "b", "uses"},
			{"c", "b", "imports"}, {"far_test.go", "c", "uses"}, {"real_test.go", "b", "uses"},
			{"real_test.go", "target", "candidate"}, {"real_test.go", "target", "embeds"},
			{"far_test.go", "target", "config"}, {"far_test.go", "target", "module"},
		}}
	g := reviewLinks("head", index, map[string]*file{"real_test.go": {}, "far_test.go": {}}, nil)
	routes := g.Routes("head", []string{"target"}, func(string) bool { return true })
	if !reflect.DeepEqual(routes, [][]string{{"real_test.go", "b", "a", "target"}}) {
		t.Fatal(routes)
	}
}

func TestReviewTestRoutesShareLimitsAcrossEdits(t *testing.T) {
	t.Parallel()
	g := ReviewLinks{head: "head", callers: map[string][]string{}, tests: map[string]bool{}}
	var edits []string
	for i := range 10 {
		edit := fmt.Sprint(i)
		edits = append(edits, edit)
		for j := range 20 {
			test := fmt.Sprintf("check%d_%d", i, j)
			g.tests[test] = true
			g.callers[edit] = append(g.callers[edit], test)
		}
	}
	routes := g.Routes("head", edits, func(string) bool { return true })
	if len(routes) != 48 || routes[9][0] != "check9_0" || routes[10][0] != "check0_1" {
		t.Fatal("a busy caller took all the slots", len(routes))
	}
}

func TestReviewTestRoutesReserveWorkForLaterFiles(t *testing.T) {
	t.Parallel()
	g := ReviewLinks{head: "a", callers: map[string][]string{"other": {"second.test.ts"}}, tests: map[string]bool{"second.test.ts": true}}
	for i := range 20_000 {
		g.callers["busy"] = append(g.callers["busy"], fmt.Sprint(i))
	}
	visits := 0
	got := g.Routes("a", []string{"busy", "busy", "other"}, func(path string) bool { visits++; return true })
	if visits > 16_384+2 || !reflect.DeepEqual(got, [][]string{{"second.test.ts", "other"}}) {
		t.Fatal("busy dependency exhausted the whole search", visits, got)
	}
}

func TestReviewTestRoutesReachBeyondReportSample(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	files := map[string]string{
		"price.ts":          "export const item=5",
		"zz-cart.ts":        "import {item} from './price'; export const total=item",
		"zz-basket.test.ts": "import {total} from './zz-cart'; check(total)",
	}
	for i := range 600 {
		files[fmt.Sprintf("item%03d.ts", i)] = "import {item} from './price'; use(item)"
	}
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{"price.ts": "export const item=8"})
	for range 2 {
		var live ReviewLinks
		r.req.CaptureReviewLinks = func(g ReviewLinks) { live = g }
		report := readReport(t, r.req)
		if !report.Truncated || len(report.Links) >= 600 {
			t.Fatal("expected sampled report", len(report.Links))
		}
		if !live.Links(r.req.Head, "zz-cart.ts", "price.ts") || live.Links(r.req.Base, "zz-cart.ts", "price.ts") || live.Links(r.req.Head, "price.ts", "zz-cart.ts") {
			t.Fatal("incorrect link direction or revision")
		}
		report.Links = nil
		got := live.Routes(r.req.Head, []string{"price.ts"}, func(string) bool { return true })
		if !reflect.DeepEqual(got, [][]string{{"zz-basket.test.ts", "zz-cart.ts", "price.ts"}}) {
			t.Fatal("lost downstream test", got)
		}
	}
}
