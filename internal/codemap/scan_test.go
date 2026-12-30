package codemap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestScanFollowsEvidence(t *testing.T) {
	req := traceSource(t, map[string]string{
		"alpha.js":     "import {Beta} from './beta'; export function Alpha(){return Beta()}",
		"beta.js":      "import {Gamma} from './gamma'; export function Beta(){return Gamma()}",
		"gamma.js":     "import {Alpha} from './alpha'; export function Gamma(){return Alpha()}",
		"page.js":      "import {Alpha} from './alpha'; export function Page(){return Alpha()}",
		"page.test.js": "import {Page} from './page'; Page()",
		"more.test.js": "import {Alpha} from './alpha'; Alpha()",
		"other.go":     "package other\nfunc Independent() int {return 3}\n",
	})
	req.Dir = "absent"
	r, err := Scan(t.Context(), req, nil)
	if err != nil || r.Base != req.Base || len(r.Files) != 7 || r.Tests != 2 || r.Links != 6 ||
		r.Indexed != 7 || r.Partial || len(r.Copies) != 0 {
		t.Fatalf("scan: %+v %v", r, err)
	}
	if !reflect.DeepEqual(r.Cycles, []ScanCycle{{Members: []int{0, 1, 2}, Route: []int{0, 1, 2, 0}}}) {
		t.Fatal(r.Cycles)
	}
	for i, want := range []int{1, 2, 3, 0, 0, 1, 0} {
		if r.Files[i].TestDistance != want {
			t.Errorf("%s has distance %d, want %d", r.Files[i].Path, r.Files[i].TestDistance, want)
		}
	}
	if f := r.Files[0]; f.Consumers != 2 || f.Dependencies != 1 || !slices.Equal(f.Callers, []int{2, 3, 5}) {
		t.Fatal(f)
	}
	// A project exclusion removes the vertex and every route through it.
	r, err = Scan(t.Context(), req, func(p string) bool { return p == "alpha.js" })
	if err != nil || r.Links != 2 || len(r.Files) != 6 || r.Excluded != 1 ||
		len(r.Cycles) != 0 || r.Files[0].TestDistance != 0 || r.Files[1].TestDistance != 0 {
		t.Fatalf("excluded result: %+v %v", r, err)
	}
}

func TestScanExactCopiesAndExclusions(t *testing.T) {
	files := map[string]*file{}
	g := graph{partial: true, unresolved: 8}
	add := func(name string, size, oid int) {
		files[name] = &file{OID: fmt.Sprintf("%040x", oid), Size: size, Defs: []string{"SymbolMustStayLocal"}}
		g.paths = append(g.paths, name)
	}
	for _, p := range []string{"a.ts", "b.ts", "c.ts", "a.test.ts", "testdata/source.ts", ".hidden/x.go", "private/x.js", "generated/g.ts", "go.mod", "sub/package.json", "index.min.js", "data.pb.go", "app/credentials.py", "custom/demo.ts"} {
		add(p, minCopySize, 1)
	}
	add("d.go", 700, 2)
	add("e.go", 700, 2)
	add("f.go", 255, 3)
	add("g.go", 255, 3)
	add("only.go", 700, 4)
	files["only.go"].Partial = true
	slices.Sort(g.paths)
	g.links = []Link{
		{"a.ts", "b.ts", "imports"}, {"b.ts", "a.ts", "uses"}, {"b.ts", "c.ts", "candidate"},
		{"c.ts", "a.test.ts", "imports"}, {"c.ts", "d.go", "module"}, {"d.go", "b.ts", "config"},
		{"private/x.js", "c.ts", "imports"},
	}
	req := traceCache(t, g, files)
	exclude := func(p string) bool { return strings.HasPrefix(p, "custom/") }
	r, err := Scan(t.Context(), req, exclude)
	if err != nil || r.Indexed != 19 || len(r.Files) != 9 || r.Excluded != 10 || r.Tests != 1 || !r.Partial || r.Unresolved != 8 || r.Links != 3 ||
		r.Tentative != 1 || r.ParseGaps != 1 || len(r.Cycles) != 0 || !reflect.DeepEqual(r.Copies, [][]int{{4, 5}, {1, 2, 3}}) {
		t.Fatalf("scan: %+v %v", r, err)
	}
	data, _ := json.Marshal(r)
	for _, item := range []string{"private/", "custom/", "SymbolMustStayLocal", files["a.ts"].OID, "go.mod", "app/credentials", "testdata", "generated/", "app/", "package.json", ".hidden/"} {
		if strings.Contains(string(data), item) {
			t.Fatalf("scan exposed %s", item)
		}
	}
	for range 5 {
		again, err := Scan(t.Context(), req, exclude)
		if err != nil || !reflect.DeepEqual(r, again) {
			t.Fatal("inconsistent scan results", err)
		}
	}
}

func TestScanRequiresExactBaseline(t *testing.T) {
	req := traceSource(t, map[string]string{"main.go": "package main\n"})
	for i, edit := range []func(*Request){
		func(r *Request) { r.Base = strings.Repeat("a", 40) },
		func(r *Request) { r.Head = req.Base },
		func(r *Request) { r.MergeBase = req.Base },
		func(r *Request) { r.RepositoryID++ },
		func(r *Request) { r.RepositoryID = 0 },
		func(r *Request) { r.Installation++ },
		func(r *Request) { r.Rebuild = true },
		func(r *Request) { r.SupportingInputs = true },
	} {
		q := req
		edit(&q)
		if r, err := Scan(t.Context(), q, nil); !errors.Is(err, ErrNoMap) || r.Base != "" {
			t.Errorf("case %d returned %v %v", i, r, err)
		}
	}
	req.Repo = "sample/renamed"
	if r, err := Scan(t.Context(), req, nil); err != nil || len(r.Files) != 1 {
		t.Fatal("stable repository ID should survive a rename", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if r, err := Scan(ctx, req, func(string) bool { cancel(); return true }); !errors.Is(err, context.Canceled) || r.Base != "" {
		t.Fatal(r, err)
	}
	if _, err := Scan(ctx, req, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Compare with independent transitive closure on small, seeded graphs.
// Several cycles can share an edge. Every group should appear exactly once,
// and every step in the example must be a real directed import.
func TestScanCyclesAgainstReachability(t *testing.T) {
	random := rand.New(rand.NewPCG(27, 61))
	for size := 1; size <= 28; size++ {
		for range 12 {
			links := make([][]int, size)
			reach := make([][]bool, size)
			for i := range links {
				reach[i] = make([]bool, size)
				for j := range links {
					if i != j && random.IntN(size+1) < 2 {
						links[i] = append(links[i], j)
						reach[i][j] = true
					}
				}
			}
			for k := range links {
				for i := range links {
					for j := range links {
						reach[i][j] = reach[i][j] || reach[i][k] && reach[k][j]
					}
				}
			}
			seen := make([]bool, size)
			for _, c := range scanCycles(t.Context(), links) {
				if !slices.IsSorted(c.Members) || len(c.Members) < 2 || len(c.Route) < 3 || c.Route[0] != c.Members[0] || c.Route[len(c.Route)-1] != c.Route[0] {
					t.Fatal(c)
				}
				start := c.Members[0]
				for j := range links {
					if slices.Contains(c.Members, j) != (reach[start][j] && reach[j][start]) {
						t.Fatal("bad component", links, c)
					}
				}
				for _, i := range c.Members {
					if seen[i] {
						t.Fatal("repeated component", c)
					}
					seen[i] = true
				}
				for k, j := range c.Route[1:] {
					if !slices.Contains(links[c.Route[k]], j) || !slices.Contains(c.Members, j) {
						t.Fatal("bad route", links, c)
					}
				}
			}
			for i := range seen {
				if reach[i][i] != seen[i] {
					t.Fatal("missed loop", i, links)
				}
			}
		}
	}
}

func TestScanLargeGraph(t *testing.T) {
	g := graph{}
	for i := range maxFiles {
		g.paths = append(g.paths, fmt.Sprintf("app/file%05d.ts", i))
	}
	for i, p := range g.paths {
		g.links = append(g.links, Link{p, g.paths[(i+1)%len(g.paths)], "imports"})
	}
	req := traceCache(t, g, nil)
	r, err := Scan(t.Context(), req, nil)
	if err != nil || r.Indexed != maxFiles || len(r.Files) != maxFiles || len(r.Cycles) != 1 || len(r.Cycles[0].Route) != maxFiles+1 || r.Links != maxFiles {
		t.Fatal("failed full-size import loop", err, r.Indexed, len(r.Files), len(r.Cycles), r.Links)
	}
}

func TestScanSeparatesGoPackagingFromOtherTestPaths(t *testing.T) {
	req := traceSource(t, map[string]string{
		"assets.go": `package site
import "embed"
//go:embed web
var Site embed.FS
`,
		"assets_test.go":   "package site\nfunc TestAssets(){_,_=Site.ReadFile(\"web/main.js\")}\n",
		"web/main.js":      "import {detail} from '../ui/detail.js'; export const main=()=>detail();",
		"ui/detail.js":     "import {main} from '../web/main.js'; export const detail=()=>main();",
		"web/other.js":     "export const other=()=>1;",
		"test/nav.test.js": "import {visit} from './visit.js';visit()",
		"test/visit.js":    "import {item} from '../links.js'; export const visit=()=>item();",
		"links.js":         "import {main} from './web/main.js';export const item=()=>main();",
	})
	scan := func(exclude func(string) bool) map[string]ScanFile {
		t.Helper()
		r, err := Scan(t.Context(), req, exclude)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]ScanFile{}
		for _, f := range r.Files {
			out[f.Path] = f
		}
		return out
	}
	all := scan(nil)
	// The JS path is longer than the two-hop packaging link and includes
	// a cycle. It still disproves the packaging-only label.
	if f := all["web/main.js"]; f.TestDistance != 2 || f.TestViaEmbed || all["ui/detail.js"].TestViaEmbed || !all["web/other.js"].TestViaEmbed {
		t.Fatalf("did not account for longer path: %+v", all)
	}
	only := scan(func(path string) bool { return path == "links.js" })
	if !only["web/main.js"].TestViaEmbed || !only["ui/detail.js"].TestViaEmbed || only["assets.go"].TestViaEmbed {
		t.Fatalf("wrong downstream packaging label: %+v", only)
	}
	none := scan(func(path string) bool { return strings.HasSuffix(path, "_test.go") })
	if f := none["web/other.js"]; f.TestDistance != 0 || f.TestViaEmbed {
		t.Fatal("no path is different from an embed path")
	}
	if idx := TestPriorities([]ScanFile{{Path: "some.js", TestDistance: 2, TestViaEmbed: true, Consumers: 4}}, nil); !slices.Equal(idx, []int{0}) {
		t.Fatal(idx)
	}
}
