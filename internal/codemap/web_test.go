package codemap

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestEmbeddedPageRouteFromTestToStylesheet(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"site.go":      "package site\nimport _ \"embed\"\n//go:embed pages/home.html\nvar Home string\n",
		"site_test.go": "package site\nfunc TestPage(){_=Home}\n",
		"pages/home.html": `<!DOCTYPE html>
			<LINK href='../styles/screen.css?v=rev42#top' media='screen' REL='alternate StyleSheet'/>
			<script type=module src="../main.js"></script>`,
		"styles/screen.css": `@import url("theme.css"); body { color: var(--text) }`,
		"styles/theme.css":  ":root { --text: black }",
		"main.js":           "import './components/Panel.vue';",
		"components/Panel.vue": `<template><strong>Hi</strong></template>
            <script setup lang="ts">import { name } from './name';</script>
            <style scoped>@import "../styles/screen.css";</style>`,
		"components/name.ts": "export const name='demo';",
	})
	cold := readReport(t, r.req)
	if cold.Partial || cold.Files != 8 {
		t.Fatalf("incomplete map: %+v", cold)
	}
	route := []Link{
		{"site_test.go", "site.go", "uses"},
		{"site.go", "pages/home.html", "embeds"},
		{"pages/home.html", "styles/screen.css", "imports"},
		{"styles/screen.css", "styles/theme.css", "imports"},
	}
	for _, l := range route {
		assertLink(t, cold, l.From, l.To, l.Kind)
	}
	assertLink(t, cold, "pages/home.html", "main.js", "imports")
	assertLink(t, cold, "main.js", "components/Panel.vue", "imports")
	assertLink(t, cold, "components/Panel.vue", "components/name.ts", "imports")
	assertLink(t, cold, "components/Panel.vue", "styles/screen.css", "imports")
	q := TraceQuery{From: "site_test.go", Target: "styles/theme.css", Depth: 5, Direction: "dependencies"}
	out, err := Trace(t.Context(), r.req, q)
	if err != nil || !out.Reached || !slices.Equal(out.Route, route) {
		t.Fatalf("trace %+v %v", out, err)
	}
	scan, err := Scan(t.Context(), r.req, nil)
	if err != nil || scan.Tests != 1 || scan.Links != 8 || len(scan.Cycles) != 0 {
		t.Fatalf("scan %+v %v", scan, err)
	}
	for _, f := range scan.Files {
		if f.Path == "styles/theme.css" && f.TestDistance != 4 {
			t.Errorf("bad distance %+v", f)
		}
	}
	scan, err = Scan(t.Context(), r.req, func(p string) bool { return p == "pages/home.html" })
	if err != nil || scan.Excluded != 1 {
		t.Fatalf("filtered scan %+v %v", scan, err)
	}
	for _, f := range scan.Files {
		if f.Path == "styles/theme.css" && f.TestDistance != 0 {
			t.Error("followed a route through an excluded page")
		}
	}
	r.req.Head = r.commit(map[string]string{"styles/screen.css": `@import "theme.css"; .main { margin: auto }`})
	review := readReport(t, r.req)
	if review.Parsed != 0 || review.Reused != 8 || !slices.Equal(review.TestPaths, []string{"site_test.go"}) {
		t.Fatalf("missing review context: %+v", review)
	}
}

func TestMarkupAndStylesheetImports(t *testing.T) {
	input := map[string]struct {
		src  string
		want []string
	}{
		"home.html": {`<!doctype html><!-- <script src="fake.js"> -->
			<div title=' > <script src="fake.js"> ' ></div>
			<link rel="stylesheet" href='real.css?DROP=1#x'/>
			<script defer src=app.js#DROP></script>
			<script type=module>
			  import './mod.js'; import "external"; import('./async.js?DROP=2');
			  const str='<link rel="stylesheet" href="wrong.css">';
			</SCRIPT>
			<script type=application/json src="wrong.js"></script>
			<script type=text/plain>import './wrong.js';</script>
			<style> @import 'page.css'; </style>
			<textarea><link rel=stylesheet href=fake.css></textarea>
			<template><template></template><script src=fake.js></script></template>
			<link rel=icon href=wrong.css>
			<script src='https://host/app.js'></script>
			<script src='/app.js'></script><script src='//host/app.js'></script>
			<script src="data:text/javascript,DROP"></script>
			<script src="{{dyn}}.js"></script><script src="%2e%2e/x.js"></script>
			<a href="wrong.html">navigate</a>`, []string{"./real.css", "./app.js", "./mod.js", "./async.js", "./page.css"}},
		"external.htm": {`<script src="local.js"></script><base href="https://host/"><link rel="stylesheet" href="lost.css">`, nil},
		"theme.css": {`@charset "UTF-8"; @layer base, utilities;
			/* @import "fake.css"; */
			@import/**/'colors.css' layer(base) supports(display: grid) screen;
			@IMPORT URL( "./layout.css" ) screen;
			@import url(../fonts.css?DROP) print;
			@import url(data:text/css;charset=utf-8,DROP);
			@import url("https://host/remote.css");
			@import "./colors.css";
			body { content:'@import "fake.css"'; }
			@import 'ignored.css';`, []string{"./colors.css", "./layout.css", "../fonts.css"}},
		"panel.vue": {`<template src="./panel.html"/><script src="./panel.ts"></script>
			<style src="../site.css"></style><style src="library.css"></style>
			<style lang=scss>@import "skip.css"</style>`, []string{"./panel.html", "./panel.ts", "../site.css"}},
		"card.svelte": {`<script module>import met from './meta.js'</script>
			<script lang='ts'>import '../shared/Tiny.svelte'; import 'vitest'; test('ok');</script>
			<style>@import url("./card.css")</style>`, []string{"./meta.js", "../shared/Tiny.svelte", "vitest", "./card.css"}},
	}
	for name, tc := range input {
		t.Run(name, func(t *testing.T) {
			f := parseFile(name, "", []byte(tc.src))
			var paths []string
			for _, ref := range f.Imports {
				paths = append(paths, ref.Path)
			}
			saved, err := json.Marshal(f)
			if err != nil || strings.Contains(string(saved), "DROP") || f.Partial || f.Test || !slices.Equal(paths, tc.want) {
				t.Fatalf("facts %s, want %v", saved, tc.want)
			}
		})
	}
}

func TestParserRefreshKeepsOldMapReadable(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"app.ts":      "import './Card.svelte'",
		"Card.svelte": `<style>@import 'card.css';</style>`,
		"card.css":    "body {}",
	})
	first := readReport(t, r.req)
	if first.Parsed != 3 {
		t.Fatal(first)
	}
	store, err := openCache(r.req, r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	old, err := store.load(loadSnapshot)
	if err != nil || old == nil {
		t.Fatal(err)
	}
	old.parser = 0
	delete(old.Files, "card.css")
	delete(old.Files, "Card.svelte")
	old.resolved = graph{paths: []string{"app.ts"}}
	if err := store.write(old); err != nil {
		t.Fatal(err)
	}
	checkBase(t, r.req, false, nil)
	if scan, err := Scan(t.Context(), r.req, nil); err != nil || len(scan.Files) != 1 {
		t.Fatal("old map unavailable", scan, err)
	}
	if out, err := Lookup(t.Context(), r.req, "app.ts"); err != nil || out.Focus != "app.ts" {
		t.Fatal("lookup failed", out, err)
	}
	refresh := readReport(t, r.req)
	if refresh.Parsed != 3 || refresh.Reused != 0 {
		t.Fatal(refresh)
	}
	assertLink(t, refresh, "app.ts", "Card.svelte", "imports")
	assertLink(t, refresh, "Card.svelte", "card.css", "imports")
	checkBase(t, r.req, true, nil)
	if warm := readReport(t, r.req); warm.Parsed != 0 || warm.Reused != 3 {
		t.Fatal(warm)
	}
}

func TestWebFactsRespectLimits(t *testing.T) {
	var page strings.Builder
	for i := range maxFileFacts + 1 {
		fmt.Fprintf(&page, `<script src="%d.js"></script>`, i)
	}
	f := parseFile("page.html", "", []byte(page.String()))
	if f.factCount() != maxFileFacts || !f.Partial {
		t.Fatalf("unbounded facts: %d", f.factCount())
	}
}

func TestLargeWebTreeKeepsCoreSources(t *testing.T) {
	// Reuse all facts so no repository, files or Git process is needed.
	prior := &snapshot{Files: map[string]*file{
		"original.html": {OID: "page", Size: 1},
		"app.js":        {OID: "script", Size: 1},
	}}
	input := tree{files: []entry{{path: "z/app.js", oid: "script"}}}
	for i := range maxFiles + 1 {
		input.files = append(input.files, entry{path: fmt.Sprintf("a/%05d.html", i), oid: "page"})
	}
	got, err := (git{}).index(t.Context(), input, prior, nil)
	if err != nil || got.reused != maxFiles || got.skipped != 2 || got.files["z/app.js"] == nil || got.files["a/00000.html"] == nil {
		t.Fatalf("index reused %d, skipped %d, app=%v, err=%v", got.reused, got.skipped, got.files["z/app.js"], err)
	}
}

func TestBrowserAndScriptResolutionAreSeparate(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"entry.ts":     "import './theme.css'; import './boot.js';",
		"page.html":    `<link rel=stylesheet href="theme.css"><script src="boot.js"></script>`,
		"theme.css.ts": "export const theme='light'",
		"boot.ts":      "export const boot=true",
	})
	onlyScripts := readReport(t, r.req)
	assertLink(t, onlyScripts, "entry.ts", "theme.css.ts", "imports")
	assertLink(t, onlyScripts, "entry.ts", "boot.ts", "imports")
	if onlyScripts.Edges != 2 {
		t.Fatal("invented browser links", onlyScripts.Links)
	}
	r.req.Base = r.commit(map[string]string{"theme.css": "body {}", "boot.js": "start()"})
	both := readReport(t, r.req)
	for _, src := range []string{"entry.ts", "page.html"} {
		assertLink(t, both, src, "theme.css", "imports")
		assertLink(t, both, src, "boot.js", "imports")
	}
	if both.Edges != 4 {
		t.Fatal("ambiguous links", both.Links)
	}
}
