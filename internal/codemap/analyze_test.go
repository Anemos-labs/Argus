package codemap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

type repo struct {
	t   testing.TB
	req Request
}

func synthetic(t testing.TB) *repo {
	t.Helper()
	r := &repo{t: t, req: Request{
		Dir: t.TempDir(), CacheDir: t.TempDir(), Repo: "sample/example", Installation: 123, RepositoryID: 42,
	}}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.req.Dir
	cmd.Env = []string{
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Synthetic", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Synthetic", "GIT_COMMITTER_EMAIL=test@example.invalid",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(p, content string) {
	r.t.Helper()
	p = filepath.Join(r.req.Dir, p)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit(files map[string]string) string {
	r.t.Helper()
	for p, content := range files {
		r.write(p, content)
	}
	r.git("add", "--all")
	r.git("commit", "-qm", "fixture")
	return r.git("rev-parse", "HEAD")
}

func readReport(t testing.TB, req Request) Report {
	t.Helper()
	r, err := Analyze(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func assertLink(t testing.TB, report Report, from, to, kind string) {
	t.Helper()
	if !slices.Contains(report.Links, Link{from, to, kind}) {
		t.Errorf("missing %s %s %s; got %v", from, kind, to, report.Links)
	}
}

func TestGoCallersAcrossPackages(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"go.mod":              "module example.invalid/demo\n\ngo 1.21\n",
		"lib/lookup.go":       "package backing\nfunc Lookup() int { return lookupLocal() }\n",
		"lib/lookup_test.go":  "package backing\nfunc Test() { _=Lookup() }\n",
		"lib/unrelated.go":    "package backing\nfunc Different() int { return 4 }\n",
		"lib/helper.go":       "package backing\nfunc lookupLocal() int { return 7 }\n",
		"app/main.go":         "package app\nimport stores \"example.invalid/demo/lib\"\nfunc Get() int { return stores.Lookup() }\n",
		"client/client.go":    "package client\nimport \"example.invalid/demo/app\"\nfunc Call() int { return app.Get() }\n",
		"outer/outer.go":      "package outer\nimport \"example.invalid/demo/client\"\nfunc Call() int { return client.Call() }\n",
		"plugin/go.mod":       "module example.invalid/plugin\n",
		"plugin/lib/other.go": "package lib\nfunc Lookup() int { return 9 }\n",
	})
	baseline := readReport(t, r.req)
	if baseline.Files != 10 || baseline.Parsed != 10 || baseline.Reused != 0 || baseline.Partial || baseline.Truncated {
		t.Fatalf("baseline %+v", baseline)
	}
	if baseline.Languages["Go"] != 10 || len(baseline.Paths) != 10 || baseline.Edges != len(baseline.Links) {
		t.Fatalf("inconsistent baseline %+v", baseline)
	}
	assertLink(t, baseline, "app/main.go", "lib/lookup.go", "imports")
	assertLink(t, baseline, "lib/lookup.go", "lib/helper.go", "uses")
	assertLink(t, baseline, "plugin/lib/other.go", "plugin/go.mod", "module")
	r.req.Head = r.commit(map[string]string{
		"lib/helper.go": "package backing\nfunc lookupLocal() int { return 8 }\n",
	})
	report := readReport(t, r.req)
	if report.Parsed != 0 || report.Reused != 10 || report.HeadParsed != 1 || report.Changed != 1 || report.Impacted != 4 {
		t.Fatalf("impact %+v", report)
	}
	want := []string{"lib/lookup.go", "app/main.go", "lib/lookup_test.go", "client/client.go"}
	if !slices.Equal(report.ImpactedPaths, want) || !report.Truncated || report.Partial {
		t.Errorf("reverse hops got %+v, want %v, truncated", report, want)
	}
	if !reflect.DeepEqual(report, readReport(t, r.req)) {
		t.Fatal("repeat analysis changed the report")
	}
}

func TestRenamesSkippedCommitsAndDelete(t *testing.T) {
	r := synthetic(t)
	initial := r.commit(map[string]string{
		"old.ts":     "export const n=5;\n",
		"old-use.ts": "import { n } from './old'\n",
		"new-use.ts": "export { n } from './new'\n",
		"root.ts":    "export * from './old-use'\n",
	})
	r.req.Base = initial
	first := readReport(t, r.req)
	r.git("mv", "old.ts", "new.ts")
	renamed := r.commit(nil)
	r.req.Head = renamed
	report := readReport(t, r.req)
	if report.Changed != 2 || !slices.Equal(report.ChangedPaths, []string{"new.ts", "old.ts"}) ||
		!slices.Equal(report.ImpactedPaths, []string{"new-use.ts", "old-use.ts", "root.ts"}) ||
		report.HeadParsed != 0 {
		t.Fatalf("rename lost dependencies or reparsed identical blob %+v", report)
	}
	assertLink(t, report, "old-use.ts", "old.ts", "imports")
	assertLink(t, report, "new-use.ts", "new.ts", "imports")
	r.req.Head = ""
	cached := readReport(t, r.req)
	if cached.Parsed != 0 || cached.Reused != 4 || !slices.Equal(cached.Links, first.Links) {
		t.Fatalf("PR overlay entered base cache %+v", cached)
	}
	// Advance the base by two commits. Neither a rename nor a skipped deletion
	// is allowed to leave previously resolved edges behind.
	r.git("rm", "-q", "old-use.ts")
	r.req.Base = r.commit(map[string]string{"other.js": "module.exports=require('./new');\n"})
	got := readReport(t, r.req)
	if got.Parsed != 1 || got.Reused != 3 || got.Files != 4 || got.Edges != 2 {
		t.Fatalf("skipped commits %+v", got)
	}
	assertLink(t, got, "other.js", "new.ts", "imports")
	if slices.Contains(got.Paths, "old.ts") || slices.Contains(got.Paths, "old-use.ts") {
		t.Fatal("removed files survived")
	}
	r.req.Rebuild = true
	fresh := readReport(t, r.req)
	if fresh.Parsed != 4 || fresh.Reused != 0 {
		t.Fatalf("rebuild %+v", fresh)
	}
	got.Parsed, got.Reused = fresh.Parsed, fresh.Reused
	if !reflect.DeepEqual(got, fresh) {
		t.Fatalf("incremental and rebuilt maps differ: %+v vs %+v", got, fresh)
	}
}

func TestMergeBaseFiltersTargetBranchChanges(t *testing.T) {
	r := synthetic(t)
	fork := r.commit(map[string]string{"lib.ts": "export const x=1;"})
	base := r.commit(map[string]string{
		"other.ts":           "export const other=2;",
		"latest-consumer.ts": "import {x} from './lib';",
	})
	r.git("checkout", "-q", "-b", "topic", fork)
	head := r.commit(map[string]string{"lib.ts": "export const x=3;"})
	r.req.Base, r.req.Head, r.req.MergeBase = base, head, fork
	got := readReport(t, r.req)
	if got.PRIndex == nil || *got.PRIndex != (IndexTotals{Files: 3, Edges: 1, Overlay: true}) {
		t.Fatal("changes on an advanced base must be labeled as an overlay")
	}
	if !slices.Equal(got.ChangedPaths, []string{"lib.ts"}) || !slices.Equal(got.ImpactedPaths, []string{"latest-consumer.ts"}) {
		t.Fatalf("PR on old branch %+v", got)
	}
}

func TestLanguageResolution(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"web/tsconfig.json":      "{ // local aliases\n \"compilerOptions\": {\"baseUrl\":\".\",\"paths\":{\"@/*\":[\"src/*\",],},},}",
		"web/src/api.ts":         "export const api=42;",
		"web/src/view/index.tsx": "import { api } from '../api.js';",
		"web/src/alias.ts":       "export * from '@/view';",
		"web/entry.cjs":          "const mod=require('./src/alias');",
		"web/lazy.js":            "const load=()=>import('./src/api');",
		"web/no.js":              "/* require('./src/api') */\nconst message=\"import './src/api'\";\n// import './src/api'\n",
		"src/app/__init__.py":    "\n",
		"src/app/service.py":     "from .util import (\n  read,\n  write as save,\n)\n",
		"src/app/util.py":        "def read(): pass\ndef write(): pass\n",
		"src/app/nested/cli.py":  "from .. import service as access\n",
		"src/server.py":          "import os, app.service as svc\n",
		"src/no.py":              "\"\"\"\nfrom app import service\n\"\"\"\n# import app.service\n",
	})
	got := readReport(t, r.req)
	if got.Files != 13 || got.Languages["Python"] != 6 || got.Languages["JavaScript"] != 3 || got.Languages["TypeScript"] != 4 || got.Partial {
		t.Fatalf("mixed baseline %+v", got)
	}
	for _, pair := range [][2]string{
		{"web/src/view/index.tsx", "web/src/api.ts"},
		{"web/src/alias.ts", "web/src/view/index.tsx"},
		{"web/entry.cjs", "web/src/alias.ts"},
		{"web/lazy.js", "web/src/api.ts"},
		{"src/app/service.py", "src/app/util.py"},
		{"src/app/nested/cli.py", "src/app/service.py"},
		{"src/server.py", "src/app/service.py"},
	} {
		assertLink(t, got, pair[0], pair[1], "imports")
	}
	for _, l := range got.Links {
		if (l.From == "src/no.py" || l.From == "web/no.js") && l.Kind != "config" {
			t.Errorf("comment or string generated a link %+v", l)
		}
	}
}

func TestNeverReadWorktreeOrPersistHead(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"main.go":  "package main\n// DO_NOT_CACHE_CONTENT\nfunc main(){println(\"PRIVATE_LITERAL\")}\n",
		"entry.ts": "import './lib'\n",
		"lib.ts":   "export const lib=7;",
	})
	r.req.Head = r.commit(map[string]string{
		"main.go":  "package main\nfunc HeadOnlySymbol() {}\n",
		"entry.ts": "import './other'\n",
		"other.ts": "export const other=3;",
	})
	r.write("entry.ts", "import './untracked'\n")
	r.write("untracked.ts", "export const x=9;")
	r.git("replace", r.req.Base, r.req.Head)
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "nowhere"))
	report := readReport(t, r.req)
	assertLink(t, report, "entry.ts", "lib.ts", "imports")
	assertLink(t, report, "entry.ts", "other.ts", "imports")
	if slices.Contains(report.Paths, "untracked.ts") {
		t.Error("worktree leaked")
	}
	entries, err := os.ReadDir(r.req.CacheDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache entries %v %v", entries, err)
	}
	info, err := entries[0].Info()
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("cache permissions %v, %v", info, err)
	}
	data, err := os.ReadFile(filepath.Join(r.req.CacheDir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"PRIVATE_LITERAL", "DO_NOT_CACHE_CONTENT", "HeadOnlySymbol", "other.ts", "untracked.ts", r.req.Head} {
		if bytes.Contains(data, []byte(marker)) {
			t.Errorf("cache contains forbidden marker %q", marker)
		}
	}
}

func TestIsolationCorruptionAndConcurrency(t *testing.T) {
	r := synthetic(t)
	a := r.commit(map[string]string{"one.py": "\n"})
	b := r.commit(map[string]string{"two.py": "from one import example\n"})
	r.req.Base = a
	readReport(t, r.req)
	for _, tc := range []struct {
		id, installation int64
		repo             string
		cold             bool
	}{
		{42, 123, "renamed/repo", false},
		{43, 123, "sample/example", true},
		{42, 124, "sample/example", true},
		{0, 123, "Sample/Example", true},
		{0, 123, "sample/example", false},
		{0, 123, "another/repo", true},
	} {
		req := r.req
		req.RepositoryID, req.Installation, req.Repo = tc.id, tc.installation, tc.repo
		got := readReport(t, req)
		if (got.Parsed == 1) != tc.cold {
			t.Fatalf("scope %+v incorrectly shared or missed cache %+v", tc, got)
		}
	}
	store, err := openCache(r.req, r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteFile(store.filename(), []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	store.Close()
	if got := readReport(t, r.req); got.Parsed != 1 {
		t.Fatalf("corrupt cache was retained %+v", got)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			req := r.req
			want := 1
			if i%2 != 0 {
				req.Base = b
				want = 2
			}
			out, err := Analyze(t.Context(), req)
			if err != nil || out.Base != req.Base || out.Files != want {
				t.Errorf("concurrent analysis %+v, %v", out, err)
			}
		})
	}
	wg.Wait()
	if got := readReport(t, r.req); got.Files != 1 {
		t.Fatal("stale concurrent snapshot")
	}
}

func TestLimitsAndUnsafeNames(t *testing.T) {
	r := synthetic(t)
	if err := os.Symlink("regular.ts", filepath.Join(r.req.Dir, "link.ts")); err != nil {
		t.Fatal(err)
	}
	r.req.Base = r.commit(map[string]string{
		"regular.ts":           "export const x=1;",
		"package/quote\"風.ts":  "import '../regular';",
		"unsafe\nname.py":      "import fail\n",
		"unsafe\u202e.py":      "import fail\n",
		"node_modules/test.js": "export const x=2;",
		"vendor/lib.go":        "package lib\n",
		"binary.py":            "\x00binary",
		"large.ts":             strings.Repeat("a", maxFileBytes+1),
		"docs.md":              "unsupported",
	})
	got := readReport(t, r.req)
	if got.Skipped != 7 || got.Files != 2 || !got.Truncated || !got.Partial {
		t.Fatalf("unsafe or unsupported files %+v", got)
	}
	ctx := got.Context(1024)
	if !strings.Contains(ctx, "quote\\\"風.ts") || strings.Contains(ctx, "unsafe") {
		t.Fatalf("bad context %q", ctx)
	}
	for n := -1; n < 1024; n++ {
		text := got.Context(n)
		if len(text) > max(n, 0) || !utf8.ValidString(text) || len(text) > 0 && !strings.HasSuffix(text, "\n") {
			t.Fatalf("broken context length %d: %q", n, text)
		}
	}
}

func TestInvalidRequests(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"main.py": "\n"})
	for _, mutate := range []func(*Request){
		func(req *Request) { req.Base = "HEAD" },
		func(req *Request) { req.Head = "--all" },
		func(req *Request) { req.MergeBase = "origin/main" },
		func(req *Request) { req.Base = strings.Repeat("0", 40) },
		func(req *Request) { req.Base = r.git("rev-parse", "HEAD^{tree}") },
		func(req *Request) { req.Repo = "../repo" },
		func(req *Request) { req.Installation = 0 },
		func(req *Request) { req.RepositoryID = -1 },
		func(req *Request) { req.CacheDir = req.Dir },
		func(req *Request) { req.CacheDir = filepath.Join(req.Dir, "nested-cache") },
		func(req *Request) { req.Dir = t.TempDir() },
	} {
		req := r.req
		mutate(&req)
		if _, err := Analyze(t.Context(), req); err == nil {
			t.Fatalf("accepted invalid request %+v", req)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Analyze(ctx, r.req); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request returned %v", err)
	}
}

func TestCycleAndBoundedEvidence(t *testing.T) {
	r := synthetic(t)
	files := make(map[string]string)
	files["a.js"] = "import './b';"
	files["b.js"] = "import './a';"
	for i := range 200 {
		files[fmt.Sprintf("uses/%d.js", i)] = "import '../a';"
	}
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{"a.js": "import './b';\n"})
	got := readReport(t, r.req)
	if got.Impacted != 201 || len(got.ImpactedPaths) != maxPaths || len(got.Paths) != maxPaths || len(got.Links) != maxLinks || !got.Truncated || got.Partial {
		t.Fatalf("bounded graph %+v", got)
	}
	if slices.Contains(got.ImpactedPaths, "a.js") {
		t.Fatal("cycle counted changed file")
	}
}

func TestTypedMethodsAndInitializers(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"go.mod":         "module example.invalid/map\n",
		"app.go":         "package application\nimport model \"example.invalid/map/lib\"\nfunc Serve(p *model.Page[string]) { p.Render() }\n",
		"lib/page.go":    "package lib\ntype Page[T any] struct {}\n",
		"lib/other.go":   "package lib\ntype Other struct {}\nfunc (o Other) Render() {}\n",
		"lib/render.go":  "package lib\nfunc (p *Page[T]) Render() { p.prepare() }\n",
		"lib/prepare.go": "package lib\nfunc (p *Page[T]) prepare() {}\n",
		"lib/start.go":   "package lib\nfunc init() {}\n",
	})
	report := readReport(t, r.req)
	assertLink(t, report, "app.go", "lib/render.go", "imports")
	assertLink(t, report, "app.go", "lib/start.go", "imports")
	assertLink(t, report, "lib/render.go", "lib/prepare.go", "uses")
	for _, l := range report.Links {
		if l.From == "app.go" && l.To == "lib/other.go" {
			t.Fatalf("unrelated same-named method was included %+v", l)
		}
	}
}

func TestNestedPythonAndLocalOnlyMetadata(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"src/shared.py":            "value=1\n",
		"projects/x/src/shared.py": "value=2\n",
		"projects/x/src/cli.py":    "from shared import value\n",
		"web/main.ts":              "import './view?PRIVATE_PARAMETERS'; import 'https://example.invalid/PRIVATE_REMOTE';\n",
		"web/view.ts":              "export default 1;",
	})
	out := readReport(t, r.req)
	assertLink(t, out, "projects/x/src/cli.py", "projects/x/src/shared.py", "imports")
	assertLink(t, out, "web/main.ts", "web/view.ts", "imports")
	for _, l := range out.Links {
		if l.From == "projects/x/src/cli.py" && l.To == "src/shared.py" {
			t.Fatal("resolved unrelated sibling")
		}
	}
	cache, err := openCache(r.req, r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	data, err := cache.ReadFile(cache.filename())
	if err != nil || bytes.Contains(data, []byte("PRIVATE_")) {
		t.Error("unexpected query or URL in snapshot", err)
	}
}

func TestLongNarrowChainsPreserveDirectionAndLimits(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{
		"unrelated.ts": "export const decoy = 7;",
		"m00.ts":       "export const x=0;",
	}
	for i := 1; i <= 90; i++ {
		files[fmt.Sprintf("m%02d.ts", i)] = fmt.Sprintf("export * from './m%02d';", i-1)
	}
	files["m46.ts"] += "\nimport './unrelated';"
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{"m45.ts": files["m45.ts"] + "\n"})
	out := readReport(t, r.req)
	if out.Impacted != maxHops || len(out.Links) != maxChainEdges+maxHops+1 || !out.Truncated {
		t.Fatalf("unexpected trace length %+v", out)
	}
	for _, absent := range []string{"m02.ts", "m89.ts", "unrelated.ts"} {
		if slices.Contains(out.Paths, absent) || strings.Contains(out.Context(12288), absent) {
			t.Fatalf("trace expanded beyond budget or switched direction %q", absent)
		}
	}
	for i := 25; i <= 68; i++ {
		assertLink(t, out, fmt.Sprintf("m%02d.ts", i), fmt.Sprintf("m%02d.ts", i-1), "imports")
	}
}

func TestForkingChainHonorsDepthLimit(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{"m00.ts": "export const root=1;", "alt.ts": "export default 1;"}
	for i := 1; i <= 30; i++ {
		files[fmt.Sprintf("m%02d.ts", i)] = fmt.Sprintf("export * from './m%02d';", i-1)
	}
	files["m28.ts"] += "\nimport './alt';"
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{"m30.ts": files["m30.ts"] + "\n"})
	out := readReport(t, r.req)
	if !slices.Contains(out.Paths, "m18.ts") || !slices.Contains(out.Paths, "alt.ts") ||
		slices.Contains(out.Paths, "m17.ts") || !out.Truncated || len(out.Links) != maxBranchHops+1 {
		t.Fatalf("unexpected fork trace %+v", out)
	}
}
