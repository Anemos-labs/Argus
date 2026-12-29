package codemap

import (
	"slices"
	"strings"
	"testing"
)

func TestJavaLocalImportsCallsAndTests(t *testing.T) {
	r := synthetic(t)
	const lib = "kit/src/main/java/org/demo/core/"
	const ui = "app/src/main/java/org/demo/site/"
	const tests = "app/src/test/java/org/demo/site/"
	files := map[string]string{
		lib + "Meter.java":        "package org.demo.core; public record Meter(int n) { public static int count(){return 1;} public static class Unit {} }",
		lib + "Unrelated.java":    "package org.demo.core; public class Unrelated {}",
		ui + "Widget.java":        "package org.demo.site; import org.demo.core.Meter; class Widget { int n() { return Meter.count(); } }",
		ui + "Inline.java":        "package org.demo.site; class Inline { int n() { return org.demo.core.Meter.count(); } }",
		ui + "Aggregate.java":     "package org.demo.site; import static org.demo.core.Meter.count; class Aggregate { int n(){ return count(); } }",
		ui + "Sizes.java":         "package org.demo.site; import org.demo.core.*; class Sizes { Meter measure; }",
		ui + "Table.java":         "package org.demo.site; class Table { Widget current = new Widget(); }",
		ui + "Units.java":         "package org.demo.site; import org.demo.core.Meter.Unit; class Units { Unit first; }",
		ui + "Log.java":           "package org.demo.site; // import org.demo.core.Meter;\nclass Log { String example=\"org.demo.core.Meter.count()\"; String text=\"\"\"\n org.demo.core.Meter.count();\n\"\"\"; /* Widget */ }",
		tests + "WidgetTest.java": "package org.demo.site; class WidgetTest { Widget current; }",
		tests + "Check.java":      "package org.demo.site; class Check { @org.junit.jupiter.api.Test void sample() { new Table(); } }",
		tests + "IdleTest.java":   "package org.demo.site; class IdleTest { String example=\"new Widget()\"; }",
	}
	r.req.Base = r.commit(files)
	initial := readReport(t, r.req)
	if initial.Files != len(files) || initial.Languages["Java"] != len(files) || initial.Edges != 8 || initial.Partial || initial.Truncated {
		t.Fatalf("unexpected Java graph %+v", initial)
	}
	for _, from := range []string{"Widget", "Aggregate", "Sizes", "Units"} {
		assertLink(t, initial, ui+from+".java", lib+"Meter.java", "imports")
	}
	assertLink(t, initial, ui+"Inline.java", lib+"Meter.java", "uses")
	assertLink(t, initial, ui+"Table.java", ui+"Widget.java", "uses")
	assertLink(t, initial, tests+"WidgetTest.java", ui+"Widget.java", "uses")
	assertLink(t, initial, tests+"Check.java", ui+"Table.java", "uses")
	r.req.Head = r.commit(map[string]string{lib + "Meter.java": strings.Replace(files[lib+"Meter.java"], "return 1", "return 2", 1)})
	got := readReport(t, r.req)
	if got.Impacted != 8 || !slices.Equal(got.TestPaths, []string{tests + "WidgetTest.java", tests + "Check.java"}) ||
		!strings.Contains(got.Context(4096), "candidate_test") || got.HeadParsed != 1 || got.Reused != len(files) {
		t.Fatalf("unexpected Java PR %+v", got)
	}
}

func TestJavaAmbiguityAndTestIsolation(t *testing.T) {
	r := synthetic(t)
	const a = "north/src/main/java/local/"
	const b = "south/src/main/java/local/"
	const tdir = "north/src/test/java/local/"
	files := map[string]string{
		a + "Config.java":                         "package local; class Config {}",
		b + "Config.java":                         "package local; class Config {}",
		a + "Use.java":                            "package local; class Use { Config cfg; Helper testOnly; }",
		b + "Use.java":                            "package local; class Use { Config cfg; }",
		tdir + "Helper.java":                      "package local; class Helper {}",
		tdir + "UseTests.java":                    "package local; class UseTests { Config cfg; Helper h; }",
		"app/src/main/java/app/Unknown.java":      "package app; import local.Config; class Unknown { Config cfg; }",
		"shared/src/main/java/others/Config.java": "package others; class Config {}",
		"app/src/main/java/app/Explicit.java":     "package app; import others.Config; import local.*; class Explicit { Config chosen; }",
	}
	r.req.Base = r.commit(files)
	out := readReport(t, r.req)
	if !out.Partial || out.Edges != 5 {
		t.Fatalf("unexpected ambiguity or test links %+v", out)
	}
	assertLink(t, out, a+"Use.java", a+"Config.java", "uses")
	assertLink(t, out, b+"Use.java", b+"Config.java", "uses")
	assertLink(t, out, tdir+"UseTests.java", tdir+"Helper.java", "uses")
	assertLink(t, out, tdir+"UseTests.java", a+"Config.java", "uses")
	assertLink(t, out, "app/src/main/java/app/Explicit.java", "shared/src/main/java/others/Config.java", "imports")
	r.req.Head = r.commit(map[string]string{a + "Config.java": "package local; class Config { int size; }"})
	change := readReport(t, r.req)
	if !slices.Equal(change.ImpactedPaths, []string{a + "Use.java", tdir + "UseTests.java"}) || !slices.Equal(change.TestPaths, []string{tdir + "UseTests.java"}) {
		t.Fatalf("test or module isolation %+v", change)
	}
}
