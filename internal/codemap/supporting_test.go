package codemap

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	supportCaller = "from layer.view import render\r\nfrom layer.scale import convert\r\ndef build(row): return render(convert(row))\r\n"
	supportTarget = "from .units import unit\nfrom .limits import limit\ndef render(n): return n * unit + limit\n"
)

func supportingFixture() map[string]string {
	return map[string]string{
		"dashboard.py":    supportCaller,
		"layer/view.py":   supportTarget,
		"layer/scale.py":  "def convert(row): return row.count\n",
		"layer/units.py":  "unit = 6\n",
		"layer/limits.py": "limit = 9\n",
	}
}

func TestSupportingPathsOfflineOnly(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(supportingFixture())
	r.req.Head = r.commit(map[string]string{"layer/view.py": supportTarget + "# edit\n"})
	plain := readReport(t, r.req)
	if plain.supporting != nil || plain.SupportingPaths("", nil) != nil ||
		plain.SupportingPaths("dashboard.py", []byte(supportCaller)) != nil {
		t.Fatal("default request retained supporting paths")
	}
	marshal := func(v any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cacheData := func() []byte {
		t.Helper()
		matches, err := filepath.Glob(filepath.Join(r.req.CacheDir, "*.map"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("cache %v: %v", matches, err)
		}
		b, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cache, request := cacheData(), marshal(r.req)
	r.req.SupportingInputs = true
	if !bytes.Equal(request, marshal(r.req)) {
		t.Fatal("replay option entered request JSON")
	}
	r.req.Rebuild = true
	got := readReport(t, r.req)
	if !bytes.Equal(cache, cacheData()) || !bytes.Equal(marshal(plain), marshal(got)) ||
		plain.Context(8192) != got.Context(8192) || plain.BalancedPrompt(8192) != got.BalancedPrompt(8192) {
		t.Fatal("offline candidates changed persistent, serialized or prompt output")
	}
	var restored Report
	if err := json.Unmarshal(marshal(got), &restored); err != nil || restored.supporting != nil {
		t.Fatalf("round-tripped replay index: %v", err)
	}
	if slices.Contains(got.Paths, "layer/scale.py") {
		t.Fatal("unrelated sibling entered normal impact map")
	}
	r.req.MergeBase, r.req.Rebuild = r.req.Base, false
	for _, report := range []Report{got, readReport(t, r.req)} {
		for range 2 {
			direct := report.SupportingPaths("", nil)
			nested := report.SupportingPaths("dashboard.py", []byte(supportCaller))
			if !slices.Equal(direct, []string{"layer/limits.py", "layer/units.py"}) ||
				!slices.Equal(nested, []string{"layer/scale.py"}) {
				t.Fatalf("direct %q nested %q report %+v", direct, nested, report)
			}
			direct[0], nested[0] = "mutated", "mutated"
		}
	}
	r.req.SupportingInputs = false
	if again := readReport(t, r.req); again.supporting != nil {
		t.Fatal("offline index leaked across warm reads")
	}
}

func TestSupportingPathsCallerIdentity(t *testing.T) {
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte("blob 3\x00abc")))
	if !matchesCallerBlob(oid, []byte("abc")) || matchesCallerBlob(oid, []byte("xyz")) ||
		matchesCallerBlob(oid[:20], []byte("abc")) {
		t.Fatal("unexpected SHA-256 Git object comparison")
	}
	r := synthetic(t)
	r.req.SupportingInputs = true
	r.req.Base = r.commit(supportingFixture())
	if m := readReport(t, r.req); m.supporting != nil {
		t.Fatal("baseline-only map has no review targets")
	}
	r.req.Head = r.commit(map[string]string{"layer/view.py": supportTarget + "# edit\n"})
	report := readReport(t, r.req)
	for _, tc := range []struct {
		caller string
		src    []byte
	}{
		{"", []byte{}}, {"", []byte(supportCaller)}, {"dashboard.py", nil},
		{"dashboard.py", []byte(strings.TrimSpace(supportCaller))},
		{"dashboard.py", []byte(strings.ReplaceAll(supportCaller, "row", "obj"))},
		{"dashboard.py", []byte(strings.ReplaceAll(supportCaller, "\r\n", "\n"))},
		{"dashboard.py", []byte(supportCaller + strings.Repeat("#", maxNestedBytes))},
		{"./dashboard.py", []byte(supportCaller)}, {"layer/view.py", []byte(supportCaller)},
		{"unmapped.py", []byte(supportCaller)}, {"DASHBOARD.py", []byte(supportCaller)},
	} {
		if paths := report.SupportingPaths(tc.caller, tc.src); paths != nil {
			t.Errorf("accepted mismatched caller %q with %d bytes: %q", tc.caller, len(tc.src), paths)
		}
	}
	for _, change := range []func(*Report){
		func(m *Report) { m.Head = r.req.Base }, func(m *Report) { m.Base = r.req.Head },
		func(m *Report) { m.Partial = true }, func(m *Report) { m.Truncated = true },
	} {
		copy := report
		change(&copy)
		if copy.SupportingPaths("", nil) != nil || copy.SupportingPaths("dashboard.py", []byte(supportCaller)) != nil {
			t.Fatal("replayed hints survived a report scope or completeness change")
		}
	}
}

func TestSupportingPathsGoUses(t *testing.T) {
	r := synthetic(t)
	r.req.SupportingInputs = true
	r.req.Base = r.commit(map[string]string{
		"go.mod":   "module example.invalid/app\n",
		"types.go": "package app\ntype Count int\n",
		"input.go": "package app\nfunc read(n Count) Count { return n }\n",
	})
	r.req.Head = r.commit(map[string]string{"input.go": "package app\nfunc read(n Count) Count { return n + 1 }\n"})
	got := readReport(t, r.req)
	if paths := got.SupportingPaths("", nil); !slices.Equal(paths, []string{"types.go"}) {
		t.Fatalf("expected only the Go type dependency: %q", paths)
	}
}

func TestSupportingPathsSurvivingDirectEdges(t *testing.T) {
	r := synthetic(t)
	r.req.SupportingInputs = true
	r.req.Base = r.commit(map[string]string{
		"main.ts":       "import './common'; import './old';",
		"second.ts":     "import './common'; import './edited';",
		"tsconfig.json": "{}",
		"common.ts":     "import './transitive';", "transitive.ts": "export const n = 2;",
		"edited.ts": "export const n = 3;", "old.ts": "export const n = 4;", "new.ts": "export const n = 5;",
	})
	r.req.Head = r.commit(map[string]string{
		"main.ts": "import './new'; import './common';", "second.ts": "import './common'; import './edited'; // edit",
		"edited.ts": "export const n = 42;", "added.ts": "import './new';",
	})
	got := readReport(t, r.req)
	if direct := got.SupportingPaths("", nil); !slices.Equal(direct, []string{"common.ts"}) {
		t.Fatalf("expected only deduplicated unchanged surviving dependencies, got %q report %+v", direct, got)
	}
}

func TestSupportingPathsRequireTrustedPair(t *testing.T) {
	for _, tc := range []struct {
		name string
		from map[string]string
		to   map[string]string
	}{
		{"edited helper", nil, map[string]string{"layer/scale.py": "def convert(row): return row.units\n"}},
		{"edited caller", nil, map[string]string{"dashboard.py": supportCaller + "# edit\n"}},
		{"new caller", map[string]string{"dashboard.py": ""}, map[string]string{"dashboard.py": supportCaller}},
		{"new helper", map[string]string{"layer/scale.py": ""}, map[string]string{"layer/scale.py": "def convert(v): return v\n"}},
		{"new target", map[string]string{"layer/view.py": ""}, nil},
		{"deleted target", nil, map[string]string{"layer/view.py": ""}},
		{"deleted helper", nil, map[string]string{"layer/scale.py": ""}},
		{"extra member resolution", map[string]string{"layer/view/render.py": "x = 1\n"}, nil},
		{"new member resolution", nil, map[string]string{"layer/view/render.py": "x = 1\n"}},
		{"competing package", map[string]string{"layer/scale/__init__.py": "x = 1\n"}, nil},
		{"second source root", nil, map[string]string{"src/layer/view.py": "x = 1\n"}},
		{"incidental", map[string]string{"dashboard.py": strings.Replace(supportCaller, "render(convert(row))", "convert(row) + render(row)", 1)}, nil},
		{"oversize", map[string]string{"dashboard.py": supportCaller + strings.Repeat("#", maxNestedBytes)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := synthetic(t)
			r.req.SupportingInputs = true
			files := supportingFixture()
			for p, body := range tc.from {
				if body == "" {
					delete(files, p)
				} else {
					files[p] = body
				}
			}
			r.req.Base = r.commit(files)
			edits := map[string]string{"layer/view.py": supportTarget + "# edit\n"}
			for p, body := range tc.to {
				if body == "" {
					r.git("rm", "-q", "--", p)
					delete(edits, p)
				} else {
					edits[p] = body
				}
			}
			r.req.Head = r.commit(edits)
			caller := files["dashboard.py"]
			if body := edits["dashboard.py"]; body != "" {
				caller = body
			}
			report := readReport(t, r.req)
			if report.Partial || report.Truncated || report.SupportingPaths("dashboard.py", []byte(caller)) != nil {
				t.Fatalf("expected complete map without nested candidate %+v", report)
			}
		})
	}
}

func TestSupportingPathsExactScriptImports(t *testing.T) {
	const caller = "import {render} from './lib/view'; import {convert} from './lib/scale'; render(convert(row));"
	const explicit = "import {render} from './lib/view.ts'; import {convert} from './lib/scale.ts'; render(convert(row));"
	r := synthetic(t)
	r.req.SupportingInputs = true
	r.req.Base = r.commit(map[string]string{
		"client.ts": caller, "typed.ts": explicit,
		"lib/view.ts": "export function render(x) {return x;}", "lib/scale.ts": "export function convert(row) {return row.value;}",
	})
	r.req.Head = r.commit(map[string]string{"lib/view.ts": "export function render(x) {return x + 1;}"})
	got := readReport(t, r.req)
	if paths := got.SupportingPaths("client.ts", []byte(caller)); !slices.Equal(paths, []string{"lib/scale.ts"}) {
		t.Fatalf("lost direct script input %q", paths)
	}
	r.req.Head = r.commit(map[string]string{"lib/scale.js": "export function convert(row) {return row.size;}"})
	got = readReport(t, r.req)
	if got.SupportingPaths("client.ts", []byte(caller)) != nil ||
		!slices.Equal(got.SupportingPaths("typed.ts", []byte(explicit)), []string{"lib/scale.ts"}) {
		t.Fatal("extensionless and exact imports must differ when module names collide")
	}
}

func TestSupportingPathsRequireCompleteGraph(t *testing.T) {
	for _, mode := range []string{"partial", "truncated", "diverged"} {
		t.Run(mode, func(t *testing.T) {
			r := synthetic(t)
			r.req.SupportingInputs = true
			files := supportingFixture()
			switch mode {
			case "partial":
				files["binary.py"] = "\x00"
			case "truncated":
				for i := range maxPaths {
					files[fmt.Sprintf("client%d.py", i)] = supportCaller
				}
			}
			r.req.Base = r.commit(files)
			if mode == "diverged" {
				r.req.MergeBase = r.req.Base
				r.req.Base = r.commit(map[string]string{"unrelated.py": "x = 1\n"})
			}
			r.req.Head = r.commit(map[string]string{"layer/view.py": supportTarget + "# edit\n"})
			m := readReport(t, r.req)
			if m.Partial != (mode == "partial") || m.Truncated != (mode != "diverged") || m.supporting != nil {
				t.Fatalf("unexpected %s map %+v", mode, m)
			}
		})
	}
}
