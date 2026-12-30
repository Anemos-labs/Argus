package codemap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Cache generated metadata directly. No checkout, Git or provider is needed.
func traceCache(t testing.TB, g graph, files map[string]*file) Request {
	t.Helper()
	req := Request{Base: strings.Repeat("b", 40), Repo: "sample/explorer", Installation: 17, RepositoryID: 91, CacheDir: t.TempDir()}
	if files == nil {
		files = make(map[string]*file, len(g.paths))
		for i, p := range g.paths {
			files[p] = &file{OID: fmt.Sprintf("%040x", i+1)}
		}
	}
	store, err := openCache(req, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.write(&snapshot{Version: cacheVersion, Base: req.Base, Scope: store.key, Files: files, resolved: g, parser: parserRevision}); err != nil {
		t.Fatal(err)
	}
	return req
}

func traceSource(t testing.TB, sources map[string]string) Request {
	t.Helper()
	files := make(map[string]*file, len(sources))
	for p, src := range sources {
		files[p] = parseFile(p, fmt.Sprintf("%040x", len(files)+1), []byte(src))
		if files[p] == nil || files[p].Partial {
			t.Fatalf("incomplete synthetic parser fixture %s", p)
		}
	}
	g, err := resolve(t.Context(), files)
	if err != nil || g.partial {
		t.Fatalf("incomplete synthetic graph: %v", err)
	}
	return traceCache(t, g, files)
}

func mustTrace(t testing.TB, req Request, query TraceQuery) TraceResult {
	t.Helper()
	got, err := Trace(t.Context(), req, query)
	if err != nil {
		t.Fatal(err)
	}
	if got.Nodes == nil || got.Links == nil || got.Route == nil || len(got.Nodes) > maxPaths || len(got.Links) > maxLinks ||
		len(got.Route) > got.Depth || len(got.Nodes) > got.TotalNodes || len(got.Links) > got.TotalLinks {
		t.Fatal("missing array or invalid count")
	}
	nodes := make(map[string]int)
	for _, node := range got.Nodes {
		if _, ok := nodes[node.Path]; ok || node.Depth < 0 || node.Depth > got.Depth {
			t.Fatal("repeated or out-of-range node")
		}
		nodes[node.Path] = node.Depth
	}
	seen := make(map[Link]bool)
	for _, l := range got.Links {
		_, from := nodes[l.From]
		_, to := nodes[l.To]
		if !from || !to || seen[l] {
			t.Fatal("duplicate or disconnected edge")
		}
		seen[l] = true
	}
	p := got.From
	for _, l := range got.Route {
		from, to := l.From, l.To
		if got.Direction == "callers" {
			from, to = to, from
		}
		if !seen[l] || p != from || nodes[to] != nodes[from]+1 {
			t.Fatal("route omitted from display or in wrong order")
		}
		p = to
	}
	if got.Reached && (got.Target == "" || p != got.Target) || !got.Reached && len(got.Route) != 0 {
		t.Fatal("route does not match result")
	}
	return got
}

func TestTraceParsedLanguagesAndMetadataOnly(t *testing.T) {
	req := traceSource(t, map[string]string{
		"go.mod":           "module example.invalid/demo\n",
		"lib/reader.go":    "package lib\nfunc Read() int {return cachedValue()}",
		"lib/value.go":     "package lib\nfunc cachedValue() int {return 42}",
		"app/main.go":      "package app\nimport \"example.invalid/demo/lib\"\nfunc main(){lib.Read()}",
		"ui/tsconfig.json": "{}",
		"ui/leaf.ts":       "export const hiddenSymbol = 'omitted-body';",
		"ui/bridge.ts":     "export * from './leaf';",
		"ui/page.js":       "import './bridge';",
		"pkg/db.py":        "def get(): return 3",
		"pkg/quota.py":     "from .db import get",
		"pkg/view.py":      "from .quota import get",
	})
	t.Setenv("PATH", "")
	req.Dir = filepath.Join(t.TempDir(), "no-checkout")
	req.Head = strings.Repeat("c", 40)
	goResult := mustTrace(t, req, TraceQuery{From: "lib/value.go", Target: "app/main.go"})
	if goResult.Base != req.Base || goResult.Depth != 3 || goResult.Direction != "callers" ||
		goResult.Partial || goResult.Truncated || goResult.TotalLinks != 2 || goResult.TotalNodes != 3 ||
		!slices.Equal(goResult.Route, []Link{{"lib/reader.go", "lib/value.go", "uses"}, {"app/main.go", "lib/reader.go", "imports"}}) ||
		!slices.Equal(goResult.Nodes, []TraceNode{{"lib/value.go", 0, 1, 1}, {"lib/reader.go", 1, 1, 2}, {"app/main.go", 2, 0, 2}}) {
		t.Fatalf("unexpected Go callers %+v", goResult)
	}
	module := mustTrace(t, req, TraceQuery{From: "app/main.go", Target: "go.mod", Direction: "dependencies"})
	if !slices.Equal(module.Route, []Link{{"app/main.go", "go.mod", "module"}}) {
		t.Fatal("missing module edge")
	}
	js := mustTrace(t, req, TraceQuery{From: "ui/page.js", Target: "ui/leaf.ts", Direction: "dependencies", Depth: 2})
	if !slices.Equal(js.Route, []Link{{"ui/page.js", "ui/bridge.ts", "imports"}, {"ui/bridge.ts", "ui/leaf.ts", "imports"}}) ||
		!slices.Contains(js.Links, Link{"ui/leaf.ts", "ui/tsconfig.json", "config"}) || js.TotalLinks != 5 || js.Truncated {
		t.Fatalf("unexpected script dependencies %+v", js)
	}
	py := mustTrace(t, req, TraceQuery{From: "pkg/db.py", Target: "pkg/view.py"})
	if !slices.Equal(py.Route, []Link{{"pkg/quota.py", "pkg/db.py", "imports"}, {"pkg/view.py", "pkg/quota.py", "imports"}}) {
		t.Fatalf("unexpected Python callers %+v", py)
	}
	encoded, err := json.Marshal([]TraceResult{goResult, module, js, py})
	if err != nil || strings.Contains(string(encoded), "cachedValue") || strings.Contains(string(encoded), "hiddenSymbol") ||
		strings.Contains(string(encoded), "omitted-body") || strings.Contains(string(encoded), req.Head) {
		t.Fatal("source, symbols or proposed revision leaked")
	}
}

func traceDiamond() graph {
	return graph{
		paths: []string{"a.ts", "b.ts", "c.ts", "d.ts", "unrelated.py"},
		links: []Link{{"a.ts", "b.ts", "imports"}, {"a.ts", "c.ts", "imports"}, {"b.ts", "d.ts", "imports"},
			{"c.ts", "d.ts", "imports"}, {"d.ts", "a.ts", "imports"}},
	}
}

func TestTraceScopePathsAndCancellation(t *testing.T) {
	req := traceCache(t, traceDiamond(), nil)
	q := TraceQuery{From: "a.ts"}
	for _, change := range []func(*Request){
		func(r *Request) { r.Base = strings.Repeat("a", 40) },
		func(r *Request) { r.Base = "main" },
		func(r *Request) { r.Installation++ },
		func(r *Request) { r.RepositoryID++ },
		func(r *Request) { r.RepositoryID = 0 },
		func(r *Request) { r.CacheDir = filepath.Join(req.CacheDir, "absent") },
	} {
		other := req
		change(&other)
		if _, err := Trace(t.Context(), other, q); !errors.Is(err, ErrNoMap) {
			t.Fatalf("wrong snapshot accepted: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(req.CacheDir, "absent")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache-only request created storage")
	}
	req.Base = strings.ToUpper(req.Base)
	req.Repo = "new/name"
	if got := mustTrace(t, req, q); got.Base != strings.ToLower(req.Base) {
		t.Fatal("verified ID did not survive repository rename")
	}
	for _, bad := range []TraceQuery{
		{}, {From: "."}, {From: "../a.ts"}, {From: "/a.ts"}, {From: " 	 "}, {From: "a.ts", Target: "b\n.ts"},
		{From: "a.ts", Target: strings.Repeat("x", maxPathBytes+1)}, {From: "x\\y"}, {From: "x\xff"},
		{From: "a.ts", Direction: "any"}, {From: "a.ts", Depth: -1}, {From: "a.ts", Depth: maxTraceDepth + 1},
	} {
		if _, err := Trace(t.Context(), req, bad); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("invalid query accepted: %+v %v", bad, err)
		}
	}
	for _, missing := range []TraceQuery{{From: "a"}, {From: "A.ts"}, {From: "a.ts", Target: "missing.ts"}} {
		if _, err := Trace(t.Context(), req, missing); !errors.Is(err, ErrPathNotMapped) {
			t.Fatalf("non-exact endpoint accepted: %+v %v", missing, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Trace(ctx, req, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored: %v", err)
	}
}

func TestTraceShortestRouteCyclesAndDepth(t *testing.T) {
	g := traceDiamond()
	req := traceCache(t, g, nil)
	q := TraceQuery{From: "a.ts", Target: "d.ts", Direction: "dependencies", Depth: 1}
	one := mustTrace(t, req, q)
	if one.Reached || !one.DepthLimited || !one.Truncated || one.Partial || one.TotalNodes != 3 || one.TotalLinks != 2 {
		t.Fatalf("one hop exceeded or missed depth boundary %+v", one)
	}
	q.Depth = 2
	two := mustTrace(t, req, q)
	if !two.Reached || two.Truncated || two.DepthLimited || two.TotalNodes != 4 || two.TotalLinks != 5 ||
		!slices.Equal(two.Route, []Link{g.links[0], g.links[2]}) || !reflect.DeepEqual(two, mustTrace(t, req, q)) {
		t.Fatalf("unstable shortest path or cycle duplicated %+v", two)
	}
	reverse := mustTrace(t, req, TraceQuery{From: "d.ts", Target: "a.ts", Depth: 2})
	if !slices.Equal(reverse.Route, []Link{g.links[2], g.links[0]}) || reverse.Truncated {
		t.Fatalf("unexpected reverse route %+v", reverse)
	}
	q.Target = "unrelated.py"
	if disconnected := mustTrace(t, req, q); disconnected.Reached || disconnected.Truncated {
		t.Fatal("inferred a route to an unrelated module")
	}
	q.Target = q.From
	if self := mustTrace(t, req, q); !self.Reached || len(self.Route) > 0 || self.TotalNodes != 4 {
		t.Fatal("self route affected full neighborhood")
	}
	g.partial = true
	isolated := mustTrace(t, traceCache(t, g, nil), TraceQuery{From: "unrelated.py"})
	if !isolated.Partial || !isolated.Truncated || isolated.DepthLimited || isolated.Reached ||
		isolated.TotalNodes != 1 || isolated.TotalLinks != 0 {
		t.Fatal("partial baseline or isolated path mislabeled")
	}
}

// A wide caller graph with dense cycles among early paths. The route
// through z1 is deliberately beyond the ordinary breadth-first display.
func traceFanout(width, cross int) graph {
	g := graph{links: make([]Link, 0, width+cross+3)}
	for i := range width {
		g.paths = append(g.paths, fmt.Sprintf("caller/%05d.ts", i))
	}
	g.paths = append(g.paths, "root.ts", "z1.ts", "z2.ts", "z3.ts")
	for i := range width {
		room := maxFileEdges - 1
		for j := 0; j < width && room > 0 && cross > 0; j++ {
			if i != j {
				g.links = append(g.links, Link{g.paths[i], g.paths[j], "imports"})
				room--
				cross--
			}
		}
		g.links = append(g.links, Link{g.paths[i], "root.ts", "imports"})
	}
	g.links = append(g.links, Link{"z1.ts", "root.ts", "imports"}, Link{"z2.ts", "z1.ts", "imports"}, Link{"z3.ts", "z2.ts", "imports"})
	return g
}

func TestTraceReservesDistantRouteAndCountsHiddenEdges(t *testing.T) {
	const width, cross = 400, 1800
	req := traceCache(t, traceFanout(width, cross), nil)
	q := TraceQuery{From: "root.ts", Target: "z2.ts", Depth: 2}
	got := mustTrace(t, req, q)
	if got.TotalNodes != width+3 || got.TotalLinks != width+cross+2 || got.Nodes[0].Incoming != width+1 ||
		!got.DepthLimited || got.Partial || !got.Truncated || len(got.Nodes) != maxPaths || len(got.Links) != maxLinks ||
		!slices.Equal(got.Route, []Link{{"z1.ts", "root.ts", "imports"}, {"z2.ts", "z1.ts", "imports"}}) {
		t.Fatalf("sampling changed counts, status or route: nodes=%d links=%d reached=%v", got.TotalNodes, got.TotalLinks, got.Reached)
	}
	if again := mustTrace(t, req, q); !reflect.DeepEqual(got, again) {
		t.Fatal("identical requests produced different samples")
	}
	q.Depth = 3
	full := mustTrace(t, req, q)
	if full.TotalNodes != got.TotalNodes+1 || full.TotalLinks != got.TotalLinks+1 || full.DepthLimited || !full.Truncated {
		t.Fatal("depth limit and display truncation conflated")
	}
	q.Target = ""
	untargeted := mustTrace(t, req, q)
	if untargeted.TotalNodes != full.TotalNodes || untargeted.TotalLinks != full.TotalLinks || untargeted.Reached ||
		slices.ContainsFunc(untargeted.Nodes, func(n TraceNode) bool { return n.Path == "z1.ts" }) {
		t.Fatal("route reservation changed the underlying search or untargeted sample")
	}
}

func TestTraceRejectsForeignDamagedAndInvalidIndexes(t *testing.T) {
	req := traceCache(t, traceDiamond(), nil)
	cache, err := openCache(req, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	pristine, err := cache.ReadFile(cache.filename())
	if err != nil {
		t.Fatal(err)
	}
	deny := func(r Request) {
		t.Helper()
		got, err := Trace(t.Context(), r, TraceQuery{From: "a.ts"})
		if !errors.Is(err, ErrNoMap) || len(got.Nodes)+len(got.Links) != 0 || got.Base != "" {
			t.Fatalf("served invalid index: %v", err)
		}
	}
	other := req
	other.RepositoryID++
	dest, err := openCache(other, "")
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Close()
	if err := dest.WriteFile(dest.filename(), pristine, 0600); err != nil {
		t.Fatal(err)
	}
	deny(other)
	// A damaged metadata tail must also invalidate the compact search index.
	pristine[len(pristine)-1] ^= 1
	if err := cache.WriteFile(cache.filename(), pristine, 0600); err != nil {
		t.Fatal(err)
	}
	deny(req)
	g := traceDiamond()
	g.links[1] = g.links[0]
	deny(traceCache(t, g, nil))
	g = traceDiamond()
	g.links[0], g.links[1] = g.links[1], g.links[0]
	deny(traceCache(t, g, nil))
}

func TestTraceAgainstAllPairsDistances(t *testing.T) {
	// A directed ring with shortcuts and one isolated path. Compute exact
	// distances independently using Floyd-Warshall, without a search queue.
	const n = 13
	var g graph
	var distance [n][n]int
	for i := range n {
		g.paths = append(g.paths, fmt.Sprintf("path%02d.py", i))
	}
	for i := range n {
		for j := range n {
			if i == j {
				continue
			}
			distance[i][j] = n
			if i < n-1 && j < n-1 && (j == (i+1)%(n-1) || i%5 == 0 && j == (i+3)%(n-1)) {
				distance[i][j] = 1
				g.links = append(g.links, Link{g.paths[i], g.paths[j], "imports"})
			}
		}
	}
	for k := range n {
		for i := range n {
			for j := range n {
				distance[i][j] = min(distance[i][j], distance[i][k]+distance[k][j])
			}
		}
	}
	for _, direction := range []string{"callers", "dependencies"} {
		for i, from := range g.paths {
			hops := func(j int) int {
				if direction == "callers" {
					return distance[j][i]
				}
				return distance[i][j]
			}
			for depth := 1; depth <= maxTraceDepth; depth++ {
				count, limited := 0, false
				for j := range n {
					if hops(j) <= depth {
						count++
					} else if hops(j) < n {
						limited = true
					}
				}
				for j, target := range g.paths {
					q := TraceQuery{From: from, Target: target, Depth: depth, Direction: direction}
					got, err := traceGraph(t.Context(), "test", g, q)
					if err != nil || got.TotalNodes != count || got.DepthLimited != limited || got.Truncated != limited ||
						got.Reached != (hops(j) <= depth) || got.Reached && len(got.Route) != hops(j) {
						t.Fatalf("distance mismatch for %+v, want %d hops and %d nodes, got %+v, err=%v", q, hops(j), count, got, err)
					}
				}
			}
		}
	}
}

func BenchmarkTraceFullIndex(b *testing.B) {
	const width = maxFiles - 4
	req := traceCache(b, traceFanout(width, maxEdges-width-3), nil)
	q := TraceQuery{From: "root.ts", Target: "z3.ts", Depth: 3}
	var got TraceResult
	var err error
	b.ReportAllocs()
	for b.Loop() {
		got, err = Trace(b.Context(), req, q)
		if err != nil {
			b.Fatal(err)
		}
	}
	if got.TotalNodes != maxFiles || got.TotalLinks != maxEdges || !got.Reached || len(got.Route) != 3 || got.DepthLimited {
		b.Fatal("full-index benchmark did not traverse all reachable links")
	}
	b.ReportMetric(float64(got.TotalNodes), "nodes/op")
	b.ReportMetric(float64(got.TotalLinks), "edges/op")
}
