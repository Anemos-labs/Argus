package codemap

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEditedLinksSurviveReusedBindingsButNotDeletedFiles(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	revision := func(n int) string {
		return r.commit(map[string]string{
			"caller.ts": fmt.Sprintf("import {read} from './lib';\nexport const x = read(%d)\n", n),
			"lib.ts":    fmt.Sprintf("export function read(n) { return n * %d }\n", n),
		})
	}
	r.req.Base, r.req.Head = revision(1), revision(2)
	link := Link{From: "caller.ts", To: "lib.ts", Kind: "imports"}
	for range 2 {
		m := readReport(t, r.req)
		if !slices.Equal(m.EditLinks(), []Link{link}) || !slices.Contains(m.Links, link) {
			t.Error("reused graph lost a current link")
		}
	}
	r.git("rm", "caller.ts", "lib.ts")
	r.req.Head = r.commit(nil)
	m := readReport(t, r.req)
	if len(m.EditLinks()) != 0 || !slices.Contains(m.Links, link) {
		t.Error("old link should appear only in the impact report")
	}
}

func TestChangedPairsSurviveCallerSamplingOnlyInMemory(t *testing.T) {
	delta := tree{files: []entry{{path: "src.ts"}, {path: "api.ts"}, {path: "old.ts"}}, total: 3}
	var before, after graph
	for i := range maxLinks + 1 {
		after.links = append(after.links, Link{fmt.Sprintf("consumer%d.ts", i), "src.ts", "imports"})
	}
	want := Link{"src.ts", "api.ts", "imports"}
	before.links = []Link{{"old.ts", "api.ts", "uses"}}
	after.links = append(after.links, want, want, Link{"api.ts", "api.ts", "uses"},
		Link{"api.ts", "src.ts", "candidate"}, Link{"api.ts", "old.ts", "config"})
	var report Report
	report.impact(delta, before, after)
	if !report.Truncated || len(report.Links) != maxLinks || slices.Contains(report.Links, want) ||
		!slices.Equal(report.EditLinks(), []Link{want}) {
		t.Fatal("wrong links after sampling unmodified callers")
	}
	raw, err := json.Marshal(report)
	var copy Report
	if err != nil || json.Unmarshal(raw, &copy) != nil || len(copy.EditLinks()) != 0 {
		t.Fatal("transient edit graph persisted in report")
	}
	var wide graph
	for i := range MaxEditLinks + 1 {
		path := fmt.Sprintf("case%d.ts", i)
		delta.files = append(delta.files, entry{path: path})
		wide.links = append(wide.links, Link{path, "api.ts", "embeds"})
	}
	delta.total = len(delta.files)
	var large Report
	large.impact(delta, graph{}, wide)
	if !slices.Equal(large.EditLinks(), wide.links[:MaxEditLinks]) {
		t.Fatal("edit link cap")
	}
}

func TestAliasChangesRebindUnmodifiedConsumers(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"tsconfig.json": "{\"compilerOptions\":{\"baseUrl\":\"v1\"}}",
		"v1/api.ts":     "export const version=1;",
		"v2/api.ts":     "export const version=2;",
		"main.ts":       "import { version } from 'api';",
	})
	old := readReport(t, r.req)
	assertLink(t, old, "main.ts", "v1/api.ts", "imports")
	r.req.Base = r.commit(map[string]string{"tsconfig.json": "{\"compilerOptions\":{\"baseUrl\":\"v2\"}}"})
	next := readReport(t, r.req)
	assertLink(t, next, "main.ts", "v2/api.ts", "imports")
	if next.Parsed != 1 || next.Reused != 3 || slices.Contains(next.Links, Link{"main.ts", "v1/api.ts", "imports"}) {
		t.Fatalf("unmodified consumer retained stale config %+v", next)
	}
	r.req.Head = r.commit(map[string]string{"v2/api.ts": "export const version=3;"})
	changed := readReport(t, r.req)
	if !slices.Equal(changed.ImpactedPaths, []string{"main.ts"}) || changed.HeadParsed != 1 {
		t.Fatalf("body-only change lost callers %+v", changed)
	}
}

func TestCachePlacementAndIntegrity(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"lib.ts": "export const x=1;"})
	parent := t.TempDir()
	link := filepath.Join(parent, "link")
	if err := os.Symlink(r.req.Dir, link); err != nil {
		t.Fatal(err)
	}
	req := r.req
	req.CacheDir = filepath.Join(link, "nested")
	if _, err := Analyze(t.Context(), req); err == nil {
		t.Fatal("cache symlink into checkout accepted")
	}
	if _, err := os.Stat(filepath.Join(r.req.Dir, "nested")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache check modified checkout")
	}
	readReport(t, r.req)
	store, err := openCache(r.req, r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	name := store.filename()
	bytes, err := store.ReadFile(name)
	if err != nil || len(bytes) < 64 {
		t.Fatalf("snapshot: %v", err)
	}
	bytes[len(bytes)-2] ^= 1
	if err := store.WriteFile(name, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(t.Context(), r.req, "lib"); !errors.Is(err, ErrNoMap) {
		t.Fatalf("damaged snapshot unexpectedly available: %v", err)
	}
	if out := readReport(t, r.req); out.Parsed != 1 {
		t.Fatal("did not rebuild damaged snapshot")
	}
	if err := store.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := store.Symlink(filepath.Join(r.req.Dir, "lib.ts"), name); err != nil {
		t.Fatal(err)
	}
	if _, err := Analyze(t.Context(), r.req); err == nil {
		t.Fatal("nonregular cache entry accepted")
	}
}

// Compare the optimized reverse traversal against an independent, fixed-point
// distance calculation over both graph revisions. The seed is deterministic.
func TestImpactMatchesDistanceOracle(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 123))
	for trial := range 100 {
		var before, after graph
		names := make([]string, 5+rng.IntN(25))
		for i := range names {
			names[i] = fmt.Sprintf("m%02d.py", i)
		}
		for _, g := range []*graph{&before, &after} {
			for range len(names) * 2 {
				a, b := rng.IntN(len(names)), rng.IntN(len(names))
				if a != b {
					g.links = append(g.links, Link{names[a], names[b], "imports"})
				}
			}
		}
		delta := tree{files: []entry{{path: names[0]}, {path: names[2]}}, total: 2}
		report := Report{}
		report.impact(delta, before, after)
		dist := map[string]int{names[0]: 0, names[2]: 0}
		for i := 1; i <= maxHops; i++ {
			for _, g := range []graph{before, after} {
				for _, l := range g.links {
					d, reached := dist[l.To]
					_, already := dist[l.From]
					if reached && d < i && !already {
						dist[l.From] = i
					}
				}
			}
		}
		var want []string
		for i := 1; i <= maxHops; i++ {
			for _, name := range names {
				if dist[name] == i {
					want = append(want, name)
				}
			}
		}
		if !slices.Equal(report.ImpactedPaths, want) || report.Impacted != len(want) {
			t.Fatalf("trial %d got %v, want %v", trial, report.ImpactedPaths, want)
		}
	}
}

func TestParserAndResolutionLimits(t *testing.T) {
	f := parseFile("main.ts", "", []byte(strings.Repeat("import './a';\n", maxFileFacts+2)))
	if !f.Partial || len(f.Imports) != 1 {
		t.Fatalf("oversize duplicate import list %+v", f)
	}
	r := resolver{scriptTargets: maxScriptTargets}
	if got := r.scriptTarget("lib"); got != "" || !r.partial {
		t.Fatalf("script resolver limit ignored %q", got)
	}
	files := map[string]*file{"app.ts": {}}
	for i := range maxFileEdges + 2 {
		name := fmt.Sprintf("m%d.ts", i)
		files[name] = &file{}
		files["app.ts"].addImport("./"+name, "")
	}
	g, err := resolve(t.Context(), files)
	if err != nil || !g.partial || len(g.links) != maxFileEdges {
		t.Fatalf("per-file dependency bound failed %d %v", len(g.links), err)
	}
}

func TestNestedWorkspaceEntries(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"package.json":                 "{\"name\":\"example\",\"private\":true,\"type\":\"module\"}",
		"packages/view/package.json":   "{\"name\":\"@ui/view\",\"exports\":{\".\":{\"import\":\"./src/index.js\"},\"./fmt\":\"./src/format.ts\"}}",
		"packages/view/src/index.ts":   "export const view=1;",
		"packages/view/src/format.ts":  "export const fmt=1;",
		"packages/legacy/package.json": "{\"name\":\"legacy\",\"main\":\"index.js\"}",
		"packages/legacy/index.js":     "module.exports={};",
		"site.ts":                      "import '@ui/view'; import '@ui/view/fmt'; require('legacy');",
	})
	out := readReport(t, r.req)
	if out.Partial || out.Files != 6 || slices.Contains(out.Paths, "package.json") {
		t.Fatalf("unexpected package coverage %+v", out)
	}
	for _, to := range []string{"packages/view/src/index.ts", "packages/view/src/format.ts", "packages/legacy/index.js"} {
		assertLink(t, out, "site.ts", to, "imports")
	}
	assertLink(t, out, "site.ts", "packages/view/package.json", "config")
	r.req.Head = r.commit(map[string]string{"packages/view/src/format.ts": "export const fmt=2;"})
	out = readReport(t, r.req)
	if !slices.Equal(out.ImpactedPaths, []string{"site.ts"}) {
		t.Fatalf("missing workspace consumer %+v", out)
	}
}
