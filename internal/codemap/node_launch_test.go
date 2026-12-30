package codemap

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const nodeRunner = `const {spawnSync} = require('node:child_process');
  function run(selection, env) {
    return spawnSync(process.execPath, ['suites.mjs', selection, '--list'], {
      cwd: __dirname, env, encoding: 'utf8', timeout: 10000
    });
  }`

func TestNodeLaunchConnectsUnchangedTestToEdits(t *testing.T) {
	r := synthetic(t)
	const test, script, dep = "ui/suites.test.cjs", "ui/suites.mjs", "lib/list.mjs"
	r.req.Base = r.commit(map[string]string{
		test:         nodeRunner,
		script:       `import {list} from '../lib/list.mjs'; list()`,
		dep:          `export function list() {}`,
		"suites.mjs": `throw Error("wrong directory")`,
	})
	cold := readReport(t, r.req)
	want := Link{test, script, "launches"}
	if cold.Partial || cold.Edges != 2 || !slices.Contains(cold.Links, want) {
		t.Fatalf("cold links: %v", cold.Links)
	}
	warm := readReport(t, r.req)
	if warm.Parsed != 0 || warm.Reused != 4 || !slices.Equal(cold.Links, warm.Links) {
		t.Fatal(warm)
	}
	lookup, err := Lookup(t.Context(), r.req, script)
	if err != nil || !slices.Contains(lookup.Incoming, want) {
		t.Fatalf("lookup: %v %v", lookup, err)
	}
	scan, err := Scan(t.Context(), r.req, nil)
	if err != nil || scan.Tests != 1 || scan.Links != 2 || len(scan.Cycles) != 0 {
		t.Fatalf("scan: %v %v", scan, err)
	}
	for _, src := range scan.Files {
		if want := map[string]int{dep: 2, script: 1}[src.Path]; src.TestDistance != want || src.TestViaEmbed {
			t.Fatalf("wrong test route: %+v", src)
		}
	}
	r.req.Head = r.commit(map[string]string{dep: `export function list() {return []}`})
	var live ReviewLinks
	r.req.CaptureReviewLinks = func(g ReviewLinks) { live = g }
	report := readReport(t, r.req)
	if !slices.Contains(report.TestPaths, test) || !slices.Contains(report.Links, want) {
		t.Fatal(report)
	}
	local, err := ScanRevisions(t.Context(), r.req.Dir, r.req.Base, r.req.Head)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []ReviewLinks{live, local.After.ReviewLinks} {
		got := g.Routes(r.req.Head, []string{dep}, func(string) bool { return true })
		if !reflect.DeepEqual(got, [][]string{{test, script, dep}}) || !g.Links(r.req.Head, test, script) {
			t.Fatal("bad review context", got)
		}
		if len(g.Routes(r.req.Head, []string{dep}, func(p string) bool { return p != script })) != 0 {
			t.Fatal("crossed excluded script")
		}
	}
	r.git("rm", script)
	r.req.Head = r.commit(map[string]string{"ui/suites.ts": "export {}"})
	local, err = ScanRevisions(t.Context(), r.req.Dir, r.req.Base, r.req.Head)
	if err != nil || len(local.LostImports) != 0 || local.After.Links != 0 {
		t.Fatalf("launch turned into an import or guessed an alternative: %v %v", local, err)
	}
	readReport(t, r.req)
	if live.Links(r.req.Head, test, script) || live.Links(r.req.Head, test, "ui/suites.ts") {
		t.Fatal("stale launch")
	}
}

func TestNodeLaunchUsesExactLocalScript(t *testing.T) {
	const fork = `import {fork} from 'node:child_process'; `
	const worker = `import {Worker} from 'node:worker_threads'; `
	cases := map[string]string{
		"commonjs": nodeRunner,
		"alias": `const {execFile: run} = require('child_process');
          run(process.execPath, ['./suites.mjs'], {cwd:__dirname}, done)`,
		"namespace": `import * as tasks from 'node:child_process'
          tasks.spawn(process.execPath, ['suites.mjs'], {cwd: import.meta.dirname})`,
		"default": `import child from 'node:child_process'
          import path from 'node:path'
          child.execFileSync(process.execPath, [path.join(import.meta.dirname, 'suites.mjs')])`,
		"fork":     fork + `fork('./suites.mjs', [], {cwd:import.meta.dirname})`,
		"fork-url": fork + `fork(new URL('./suites.mjs',import.meta.url))`,
		"worker":   worker + `new Worker(new URL('suites.mjs',import.meta.url), {workerData: [1,2]})`,
		"worker-path": `const wt = require('node:worker_threads');
          const {resolve} = require('node:path');
          new wt.Worker(resolve(__dirname,'suites.mjs'))`,
		"url": `import {spawn as run} from 'child_process';
          import {fileURLToPath} from 'node:url';
          run(process.execPath,[fileURLToPath(new URL('./suites.mjs',import.meta.url)), x]);`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			f := parseFile("task.js", "", []byte(src))
			got, err := json.Marshal(f)
			if err != nil || f.Partial || !strings.Contains(string(got), "./suites.mjs") || strings.Contains(string(got), "--list") {
				t.Fatalf("unexpected facts: %s %v", got, err)
			}
			g, err := resolve(t.Context(), map[string]*file{"dir/task.js": f, "dir/suites.mjs": {}, "suites.mjs": {}})
			if err != nil || g.partial || !slices.Equal(g.links, []Link{{"dir/task.js", "dir/suites.mjs", "launches"}}) {
				t.Fatalf("%v %v", g, err)
			}
		})
	}
}

func TestNodeLaunchRequiresExplicitBindingAndLocation(t *testing.T) {
	const binding = `const {spawnSync} = require('node:child_process'); `
	const call = `spawnSync(process.execPath, ['suites.mjs'], {cwd:__dirname})`
	const worker = `import {Worker} from 'node:worker_threads'; `
	const fork = `import {fork} from 'node:child_process'; `
	const full = binding + call
	cases := map[string]string{
		"no import":                        call,
		"same export from another package": `const {spawnSync} = require('other'); ` + call,
		"wrapped import":                   `const {spawnSync} = require('child_process').mock; ` + call,
		"reexport":                         `export {spawnSync} from 'child_process'; ` + call,
		"binding out of scope":             "{" + binding + "} " + call,
		"reassigned":                       binding + `spawnSync = replacement; ` + call,
		"shadowed require":                 `const require=standIn; ` + full,
		"shadowed call":                    binding + `function check(spawnSync){` + call + "}",
		"shadowed process":                 binding + `function check(process){` + call + "}",
		"shadowed directory":               binding + `function check(__dirname){` + call + "}",
		"shadowed directory arrow":         binding + `const check = (__dirname)=> ` + call,
		"shadowed async parameter":         binding + `const check = async (__dirname)=> ` + call,
		"shadowed via options":             binding + `function check({cwd:__dirname}) {` + call + "}",
		"shadowed via destructuring":       binding + `const {dir:__dirname}=user; ` + call,
		"shadowed method parameter":        binding + `const obj = {check(__dirname, other){` + call + "}}",
		"require fallback":                 `const {spawnSync}=require('child_process') || other; ` + call,
		"fork computed options":            fork + `fork(new URL('./suites.mjs',import.meta.url), [].length ? opts : alt)`,
		"nested template":                  binding + "`$" + "{ok ? `" + call + "` : ''}`",
		"other receiver":                   binding + "other." + call,
		"fake binding":                     `// ` + binding + "\n" + call,
		"fake call":                        binding + "/* " + call + " */",
		"string call":                      binding + `"` + call + `"`,
		"template":                         binding + "`" + call + "`",
		"pattern":                          binding + `const matcher=/` + call + `/`,
		"not process":                      strings.Replace(full, "process.execPath", "other.execPath", 1),
		"literal executable":               strings.Replace(full, "process.execPath", "'node'", 1),
		"exec flag":                        strings.Replace(full, "['suites", "['-e','suites", 1),
		"unknown first arg":                strings.Replace(full, "['suites", "[...opts,'suites", 1),
		"computed arguments":               strings.Replace(full, "['suites.mjs']", "['suites.mjs'].concat(more)", 1),
		"hole":                             strings.Replace(full, "['suites", "[,'suites", 1),
		"property instead of array":        strings.Replace(full, "['suites.mjs']", "obj['suites.mjs']", 1),
		"missing cwd":                      strings.Replace(full, ", {cwd:__dirname}", "", 1),
		"overridden cwd":                   strings.Replace(full, "__dirname", "__dirname,cwd:process.cwd()", 1),
		"unresolved cwd":                   strings.Replace(full, "__dirname", "baseDir", 1),
		"overridden options":               strings.Replace(full, "__dirname", "__dirname,...opts", 1),
		"computed key":                     strings.Replace(full, "__dirname", "__dirname,[x]:true", 1),
		"shell":                            strings.Replace(full, "__dirname", "__dirname,shell:true", 1),
		"incomplete":                       full[:len(full)-1],
		"worker eval":                      worker + `new Worker(new URL('suites.mjs',import.meta.url),{eval:true})`,
		"worker global":                    `new Worker(new URL('suites.mjs',import.meta.url))`,
		"worker different root":            worker + `new Worker(new URL('suites.mjs',base))`,
		"worker implicit cwd":              worker + `new Worker('./suites.mjs')`,
		"fork executable":                  fork + `fork('./suites.mjs',{cwd:import.meta.dirname, execPath:custom})`,
		"fork flags":                       fork + `fork('./suites.mjs',{cwd:import.meta.dirname, execArgv:args})`,
		"fork options":                     fork + `fork(new URL('suites.mjs',import.meta.url),settings)`,
		"fork unknown cwd":                 fork + `fork('suites.mjs')`,
		"fork expression":                  fork + `fork('suites.mjs'+suffix,{cwd:import.meta.dirname})`,
		"query":                            strings.Replace(full, "suites.mjs", "suites.mjs?OMIT", 1),
		"fragment":                         strings.Replace(full, "suites.mjs", "suites.mjs#OMIT", 1),
		"url":                              strings.Replace(full, "suites.mjs", "file:///OMIT.mjs", 1),
		"percent":                          strings.Replace(full, "suites.mjs", "%2e%2e/OMIT.mjs", 1),
		"absolute":                         strings.Replace(full, "suites.mjs", "/OMIT.mjs", 1),
		"other extension":                  strings.Replace(full, "suites.mjs", "OMIT.txt", 1),
		"flag with extension":              strings.Replace(full, "suites.mjs", "--eval=OMIT.mjs", 1),
		"declarations":                     strings.Replace(full, "suites.mjs", "OMIT.d.ts", 1),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			f := parseFile("ui/test.js", "", []byte(src))
			if len(f.Launches) != 0 {
				t.Fatalf("unexpected launch %+v", f.Launches)
			}
			for _, ref := range f.Imports {
				if strings.Contains(ref.Path, "OMIT") {
					t.Fatalf("unexpected reference %+v", ref)
				}
			}
		})
	}
}

func TestNodeLaunchBoundedExactAndSeparateFromImports(t *testing.T) {
	const launch = `import {fork} from 'node:child_process'; fork(new URL('./worker.mjs',import.meta.url)); `
	files := map[string]string{
		"run.mjs":    launch,
		"worker.mjs": `import './run.mjs'`,
		"dual.mjs":   launch + `import './worker.mjs'`,
		"worker.ts":  "export {}",
	}
	req := traceSource(t, files)
	got := mustTrace(t, req, TraceQuery{From: "run.mjs", Target: "worker.mjs", Direction: "dependencies"})
	if !slices.Equal(got.Route, []Link{{"run.mjs", "worker.mjs", "launches"}}) {
		t.Fatal(got.Route)
	}
	scan, err := Scan(t.Context(), req, nil)
	if err != nil || len(scan.Cycles) > 0 || scan.Links != 3 {
		t.Fatal("launch counted as import loop", scan, err)
	}
	if n, err := Lookup(t.Context(), req, "dual.mjs"); err != nil || !slices.Equal(n.Outgoing, []Link{{"dual.mjs", "worker.mjs", "imports"}}) {
		t.Fatal(n, err)
	}
	if n, err := Scan(t.Context(), req, func(name string) bool { return name == "worker.mjs" }); err != nil || n.Links != 0 {
		t.Fatal(n, err)
	}
	caller := parseFile("run.mjs", "", []byte(launch))
	r := resolver{scriptTargets: maxScriptTargets}
	r.jsEdges("run.mjs", caller, func(string, string) { t.Fatal("exceeded binding budget") })
	if !r.partial {
		t.Fatal("missing budget signal")
	}
	f := parseFile("run.mjs", "", []byte(`import {fork} from 'node:child_process'; `+strings.Repeat(`fork(new URL('./worker.mjs',import.meta.url));`, maxFileFacts+1)))
	if !f.Partial || f.factCount() != maxFileFacts {
		t.Fatal(f.Partial, f.factCount())
	}
}

func TestNodeLaunchCacheRespectsModuleModeAndNewOffsets(t *testing.T) {
	r := synthetic(t)
	const cjs, esm, target = "suite.test.cjs", "suite.test.mjs", "suites.mjs"
	r.req.Base = r.commit(map[string]string{cjs: nodeRunner, target: "export {}"})
	assertLink(t, readReport(t, r.req), cjs, target, "launches")
	r.git("mv", cjs, esm)
	r.req.Head = r.commit(nil)
	var live ReviewLinks
	r.req.CaptureReviewLinks = func(g ReviewLinks) { live = g }
	readReport(t, r.req)
	if live.Links(r.req.Head, esm, target) {
		t.Fatal("reused CommonJS import in an ES module")
	}
	if _, ok := live.LaunchOffset(r.req.Head, cjs, target); ok {
		t.Fatal("previous file survived rename")
	}
	src := "// Έλεγχος\n\n" + nodeRunner
	r.req.Head = r.commit(map[string]string{cjs: src})
	readReport(t, r.req)
	pos, ok := live.LaunchOffset(r.req.Head, cjs, target)
	if !ok || pos != strings.Index(src, "spawnSync(process") {
		t.Fatal("wrong offset", pos)
	}
	if _, ok := live.LaunchOffset(r.req.Base, cjs, target); ok {
		t.Fatal("offset crossed revisions")
	}
	if kinds, err := ScanRevisions(t.Context(), r.req.Dir, r.req.Base, r.req.Head); err != nil ||
		len(kinds.RouteKinds([]string{esm, target})) != 0 ||
		!slices.Equal(kinds.RouteKinds([]string{cjs, target}), []string{"launches"}) {
		t.Fatal("inconsistent local launch explanation", err)
	}
}
