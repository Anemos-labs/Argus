package codemap

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCompletedActivityUsesCurrentOverlay(t *testing.T) {
	r := synthetic(t)
	base := map[string]string{
		"lib.ts":      "export const value = 1;",
		"obsolete.ts": "import './lib';",
	}
	for i := range 180 {
		base[fmt.Sprintf("clients/client%03d.ts", i)] = "import '../lib';"
	}
	r.req.Base = r.commit(base)
	var final Activity
	r.req.Progress = func(a Activity) {
		if a.Phase == "complete" {
			final = a
		} else if len(a.Paths) > maxPaths || len(a.Links) > maxLinks || len(a.ChangedPaths) > maxActivityChanges {
			t.Fatal("intermediate event used the completion budget")
		}
	}
	initial := readReport(t, r.req)
	if initial.PRIndex != nil || !initial.Truncated || len(initial.Paths) != maxPaths || len(initial.Links) != maxLinks ||
		final.NodesTotal != len(base) || final.LinksTotal != len(base)-1 ||
		len(final.Paths) != final.NodesTotal || len(final.Links) != final.LinksTotal {
		t.Fatal("completion was clipped to the persisted baseline preview")
	}
	r.git("rm", "-q", "--", "obsolete.ts")
	added := make(map[string]string)
	for i := range 107 {
		added[fmt.Sprintf("services/service%03d.ts", i)] = "import '../lib';"
	}
	r.req.Head = r.commit(added)
	report := readReport(t, r.req)
	if report.PRIndex == nil || *report.PRIndex != (IndexTotals{Files: final.NodesTotal, Edges: final.LinksTotal}) {
		t.Fatal("PR index totals differ from the resolved head graph")
	}
	if final.Files != len(base) || final.Edges != len(base)-1 ||
		final.NodesTotal != len(base)-1+len(added) || final.LinksTotal != final.NodesTotal-1 ||
		len(final.Paths) != final.NodesTotal || len(final.Links) != final.LinksTotal ||
		len(final.ChangedPaths) != len(added) || slices.Contains(final.Paths, "obsolete.ts") {
		t.Fatal("overlay mixed old and new graph totals or lost current nodes")
	}
	for path := range added {
		if !slices.Contains(final.ChangedPaths, path) || !slices.Contains(final.Links, Link{path, "lib.ts", "imports"}) {
			t.Fatal("a changed path outside the report sample lost its dependency")
		}
	}
	for _, l := range final.Links {
		if l.From == "obsolete.ts" || l.To == "obsolete.ts" {
			t.Fatal("deleted edge surfaced in the current graph")
		}
	}
	r.req.Progress = nil
	if !reflect.DeepEqual(report, readReport(t, r.req)) || len(report.ChangedPaths) != maxPaths {
		t.Fatal("live completion changed the review report")
	}
	wire, err := json.Marshal(report)
	if err != nil || strings.Contains(string(wire), "nodesTotal") || strings.Contains(string(wire), "linksTotal") {
		t.Fatal("live counts escaped into the report")
	}
}

func TestCompletedActivityEmptyOverlay(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"lib.ts": "export const x=1", "entry.ts": "import './lib';"})
	r.git("rm", "-q", "--", "lib.ts", "entry.ts")
	r.req.Head = r.commit(nil)
	var last Activity
	r.req.Progress = func(a Activity) { last = a }
	report := readReport(t, r.req)
	if report.PRIndex == nil || *report.PRIndex != (IndexTotals{}) {
		t.Fatal("empty head index must be distinct from missing totals")
	}
	if report.Files != 2 || report.Edges != 1 || report.Changed != 2 ||
		last.Phase != "complete" || last.NodesTotal != 0 || last.LinksTotal != 0 ||
		last.Paths == nil || last.Links == nil || last.ChangedPaths == nil ||
		len(last.Paths)+len(last.Links)+len(last.ChangedPaths) != 0 {
		t.Fatal("an empty overlay fell back to the stale baseline")
	}
}

func TestCompletedActivitySpansDenseGraph(t *testing.T) {
	const count = 1100
	var g graph
	for i := range count {
		g.paths = append(g.paths, fmt.Sprintf("store/item%04d.ts", i))
	}
	for i, p := range g.paths {
		for hop := 1; hop <= 3; hop++ {
			g.links = append(g.links, Link{p, g.paths[(i+hop)%count], "imports"})
		}
	}
	start := g.paths[count-1]
	edits := []entry{{path: start}}
	got := completedActivity(Report{}, g, edits)
	if got.NodesTotal != count || got.LinksTotal != len(g.links) || len(got.Paths) != 900 || len(got.Links) != 2000 ||
		got.Paths[0] != start || !slices.Equal(got.ChangedPaths, []string{start}) ||
		!slices.Contains(got.Links, Link{start, g.paths[0], "imports"}) || !reflect.DeepEqual(got, completedActivity(Report{}, g, edits)) {
		t.Fatal("dense graph lost changed-first selection, coverage or determinism")
	}
	connected := map[string]bool{start: true}
	seen := map[Link]bool{}
	for _, l := range got.Links {
		if seen[l] || !connected[l.From] && !connected[l.To] {
			t.Fatal("an edge was repeated or disconnected from the changed component")
		}
		seen[l], connected[l.From], connected[l.To] = true, true, true
	}
	if len(connected) != len(got.Paths) {
		t.Fatal("path budget and edge budget disagreed")
	}
	for _, p := range got.Paths {
		if !connected[p] {
			t.Fatal("a sampled path was stranded")
		}
	}
}

func TestCompletedActivityByteBudgetAndSafety(t *testing.T) {
	var g graph
	var edits []entry
	for i := range 900 {
		p := fmt.Sprintf("source/%03d/", i) + strings.Repeat("<&>\"", 75) + ".ts"
		g.paths = append(g.paths, p)
		edits = append(edits, entry{path: p})
		if i > 0 {
			g.links = append(g.links, Link{g.paths[i-1], p, "uses"})
		}
	}
	got := completedActivity(Report{}, g, edits)
	data, err := json.Marshal(got)
	if err != nil || len(data) > 512<<10 || len(data) < 256<<10 || len(got.Paths) >= len(g.paths) ||
		!slices.Equal(got.ChangedPaths, got.Paths) || len(got.Links) == 0 {
		t.Fatalf("improper escaped JSON budget or incomplete changed markers, bytes=%d", len(data))
	}
	for _, l := range got.Links {
		if !slices.Contains(got.Paths, l.From) || !slices.Contains(got.Paths, l.To) {
			t.Fatal("JSON budget stranded a link endpoint")
		}
	}
	bad := graph{
		paths: []string{"../escape", "/outside", "line\nfeed", "a.ts", "b.ts"},
		links: []Link{{"a.ts", "../escape", "imports"}, {"a.ts", "b.ts", "unknown"}, {"a.ts", "a.ts", "uses"}},
	}
	safe := completedActivity(Report{}, bad, []entry{{path: "/outside"}, {path: "missing.ts"}})
	if len(safe.Links) != 0 || len(safe.ChangedPaths) != 0 || !slices.Equal(safe.Paths, []string{"a.ts", "b.ts"}) {
		t.Fatal("unsafe, unknown or removed paths leaked into live activity")
	}
}

func TestActivityPrioritizesConnectedChangesBeyondFirstPage(t *testing.T) {
	var g graph
	var edits []entry
	for i := range maxActivityPaths + 10 {
		path := fmt.Sprintf("benchmarks/fixture%04d/go.mod", i)
		g.paths = append(g.paths, path)
		edits = append(edits, entry{path: path})
	}
	const main, core = "src/main.go", "src/core.go"
	g.paths = append(g.paths, core, main)
	g.links = []Link{{main, core, "uses"}}
	edits = append(edits, entry{path: core})
	got := completedActivity(Report{}, g, edits)
	if len(got.Paths) != maxActivityPaths || got.Paths[0] != core || got.Paths[1] != main || !slices.Equal(got.Links, g.links) {
		t.Fatal("the changed file and caller were hidden by unrelated fixtures")
	}
}
