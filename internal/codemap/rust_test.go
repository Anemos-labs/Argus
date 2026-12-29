package codemap

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func rustMonorepo() map[string]string {
	return map[string]string{
		"Cargo.toml":              "[workspace]\nmembers = [\"core\", \"app\", \"copy\"]\n[workspace.dependencies]\nshade = { package = \"color-kit\", path = \"core\" }\n",
		"core/Cargo.toml":         "[package]\nname = \"color-kit\"\n[lib]\nname = \"colors\"\n",
		"core/src/lib.rs":         "pub mod calc;\npub mod unused;\n",
		"core/src/calc/mod.rs":    "pub mod color;\npub mod format;\n",
		"core/src/calc/color.rs":  "pub fn scale(a: usize) -> usize { a + 1 }\n",
		"core/src/calc/format.rs": "use super::color::scale;\npub fn render(n: usize) -> usize { scale(n) }\n",
		"core/src/unused.rs":      "/* block /* nested */ use crate::calc::color; */\npub fn note<'a>(s: &'a str) -> &'a str { let _ = r##\" use crate::calc::color::scale; \"##; s }\n",
		"core/tests/direct.rs":    "use colors::calc::color::scale;\n#[test] fn example(){assert_eq!(scale(3),4);}\n",
		"app/Cargo.toml":          "[package]\nname=\"display-ui\"\n[dependencies]\nshade.workspace = true\n",
		"app/src/lib.rs":          "pub mod report;\npub mod ignored;\n",
		"app/src/report.rs":       "use shade::calc::{color::{self,scale as adjust},format::render};\npub fn run(n: usize) -> usize { color::scale(n) + adjust(n) + render(n) }\n",
		"app/src/ignored.rs":      "// use shade::calc::color::scale;\npub fn answer() -> usize { 42 }\n",
		"app/tests/display.rs":    "use display_ui::report::run;\n#[test] fn display() { assert!(run(1)>0); }\n",
		"copy/Cargo.toml":         "[package]\nname=\"shade\"\n",
		"copy/src/lib.rs":         "pub mod calc;\n",
		"copy/src/calc.rs":        "pub fn scale(i: usize)->usize { i+5 }\n",
	}
}

func TestRustWorkspaceAndGroupedImports(t *testing.T) {
	r := synthetic(t)
	files := rustMonorepo()
	r.req.Base = r.commit(files)
	initial := readReport(t, r.req)
	const changed = "core/src/calc/color.rs"
	if initial.Files != len(files) || initial.Languages["Rust"] != len(files) || initial.Partial {
		t.Fatalf("Rust coverage %+v", initial)
	}
	expected := []Link{
		{"core/src/lib.rs", "core/src/calc/mod.rs", "imports"},
		{"core/src/lib.rs", "core/src/unused.rs", "imports"},
		{"core/src/calc/mod.rs", changed, "imports"},
		{"core/src/calc/mod.rs", "core/src/calc/format.rs", "imports"},
		{"core/src/calc/format.rs", changed, "imports"},
		{"core/tests/direct.rs", changed, "imports"},
		{"app/src/lib.rs", "app/src/report.rs", "imports"},
		{"app/src/lib.rs", "app/src/ignored.rs", "imports"},
		{"app/src/report.rs", changed, "imports"},
		{"app/src/report.rs", "core/src/calc/format.rs", "imports"},
		{"app/src/report.rs", "Cargo.toml", "module"},
		{"app/tests/display.rs", "app/src/report.rs", "imports"},
		{"copy/src/lib.rs", "copy/src/calc.rs", "imports"},
	}
	for p := range files {
		if strings.HasSuffix(p, ".rs") {
			crate, _, _ := strings.Cut(p, "/")
			expected = append(expected, Link{p, crate + "/Cargo.toml", "module"})
		}
	}
	for _, link := range expected {
		assertLink(t, initial, link.From, link.To, link.Kind)
	}
	if initial.Edges != len(expected) {
		t.Fatalf("extra Rust dependencies %+v", initial)
	}
	r.req.Head = r.commit(map[string]string{changed: strings.Replace(files[changed], "+ 1", "+ 2", 1)})
	out := readReport(t, r.req)
	want := []string{"app/src/report.rs", "core/src/calc/format.rs", "core/src/calc/mod.rs", "core/tests/direct.rs", "app/src/lib.rs", "app/tests/display.rs", "core/src/lib.rs"}
	if out.HeadParsed != 1 || out.Reused != len(files) || !slices.Equal(out.ImpactedPaths, want) ||
		!slices.Equal(out.TestPaths, []string{"core/tests/direct.rs", "app/tests/display.rs"}) {
		t.Fatalf("wrong Rust impact %+v", out)
	}
}

func TestRustQualifiedCallsAndInlineTests(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{
		"Cargo.toml":          "[package]\nname=\"toy\"\n",
		"src/lib.rs":          "pub mod alpha; pub mod helpers; pub mod examples; pub fn run() { alpha::show(); }",
		"src/alpha.rs":        "pub fn show() { crate::helpers::nest::paint(); }\n",
		"src/helpers.rs":      "pub mod nest; pub fn go(){ self::nest::paint(); }",
		"src/helpers/nest.rs": "pub fn paint() {}",
		"src/examples.rs":     "#[cfg(test)] mod cases { use super::super::helpers::nest as local; #[test] fn yes(){ local::paint(); } }",
		"src/undeclared.rs":   "pub fn paint() {}",
		"tests/alpha.rs":      "#[test] fn alpha(){ toy::alpha::show(); }",
	}
	r.req.Base = r.commit(files)
	out := readReport(t, r.req)
	assertLink(t, out, "src/alpha.rs", "src/helpers/nest.rs", "uses")
	assertLink(t, out, "src/helpers.rs", "src/helpers/nest.rs", "imports")
	assertLink(t, out, "src/examples.rs", "src/helpers/nest.rs", "imports")
	assertLink(t, out, "tests/alpha.rs", "src/alpha.rs", "uses")
	r.req.Head = r.commit(map[string]string{"src/helpers/nest.rs": "pub fn paint(){ let _ = 2; }"})
	diff := readReport(t, r.req)
	if !slices.Equal(diff.TestPaths, []string{"src/examples.rs", "tests/alpha.rs"}) ||
		slices.Contains(diff.Paths, "src/undeclared.rs") || diff.Partial {
		t.Fatalf("wrong inline test selection %+v", diff)
	}
}

func TestRustDevDependenciesAndRebinding(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{
		"screen/Cargo.toml":      "[package]\nname='screen'\n[dependencies]\nshades={package='color-kit', path='../red'}\n[dev-dependencies.tools]\npath='../tools'\n",
		"screen/src/lib.rs":      "pub fn render(){ shades::scale(); }",
		"screen/src/unlinked.rs": "pub fn setup(){ tools::make(); }",
		"screen/tests/help.rs":   "use tools::make;\n#[test] fn check(){make();}",
		"tools/Cargo.toml":       "[package]\nname='tools'\n",
		"tools/src/lib.rs":       "pub fn make(){}",
	}
	for _, dir := range []string{"red", "blue"} {
		files[dir+"/Cargo.toml"] = "[package]\nname='color-kit'\n"
		files[dir+"/src/lib.rs"] = "pub fn scale(){}"
	}
	r.req.Base = r.commit(files)
	before := readReport(t, r.req)
	assertLink(t, before, "screen/src/lib.rs", "red/src/lib.rs", "uses")
	assertLink(t, before, "screen/tests/help.rs", "tools/src/lib.rs", "imports")
	for _, l := range before.Links {
		if l.From == "screen/src/unlinked.rs" && l.To == "tools/src/lib.rs" {
			t.Fatal("dev dependency escaped test scope")
		}
	}
	r.req.Base = r.commit(map[string]string{"screen/Cargo.toml": strings.Replace(files["screen/Cargo.toml"], "../red", "../blue", 1)})
	after := readReport(t, r.req)
	assertLink(t, after, "screen/src/lib.rs", "blue/src/lib.rs", "uses")
	if after.Parsed != 1 || after.Reused != len(files)-1 || slices.Contains(after.Links, Link{"screen/src/lib.rs", "red/src/lib.rs", "uses"}) {
		t.Fatalf("stale metadata after manifest update %+v", after)
	}
}

func TestRustGroupsBounds(t *testing.T) {
	var got []string
	ok := rustUse([]string{"crate", "::", "{", "a", "::", "{", "self", ",", "b", "as", "bee", "}", ",", "c", "::", "*", "}"}, func(spec, alias string) { got = append(got, fmt.Sprintf("%s=%s", spec, alias)) })
	if !ok || !slices.Equal(got, []string{"crate/a=a", "crate/a/b=bee", "crate/c/*="}) {
		t.Fatalf("grouped use statements %v %v", got, ok)
	}
	for _, bad := range [][]string{{"}"}, {"a", "as"}, {"{"}, strings.Fields(strings.Repeat("{ ", maxRustDepth+1))} {
		if rustUse(bad, func(string, string) {}) {
			t.Fatalf("accepted malformed group %q", bad)
		}
	}
}
