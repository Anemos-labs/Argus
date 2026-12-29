package codemap

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

const plainCSProject = `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup></Project>`

func projectWith(refs ...string) string {
	var items strings.Builder
	for _, ref := range refs {
		fmt.Fprintf(&items, `<ProjectReference Include="%s" />`, ref)
	}
	return `<Project Sdk="Microsoft.NET.Sdk"><ItemGroup>` + items.String() + `</ItemGroup></Project>`
}

// Several independent projects export the exact same qualified names.
// Directory identity and explicit project references separate their callers.
func csSolution(prefix string) map[string]string {
	files := map[string]string{
		"Domain/Domain.csproj":  plainCSProject,
		"Domain/Rate.cs":        `namespace Billing; public readonly record struct Rate(int Units) { public static int Get() => 1; }`,
		"Domain/Local.cs":       `namespace Billing; internal class Local { public static int Get() => 1; }`,
		"Domain/PrivateUse.cs":  `namespace Billing; class PrivateUse { int Foo() => Local.Get(); }`,
		"Archive/Domain.csproj": plainCSProject,
		"Archive/Rate.cs":       `namespace Billing; public class Rate { public static int Get() => 7; }`,
		"Report/Report.csproj":  projectWith(`..\Domain\Domain.csproj`),
		"Report/Summary.cs":     `using Billing; namespace Reporting { public sealed class Summary { public static int Total() => Rate.Get(); } }`,
		"Report/Inline.cs":      `namespace Reporting; public class Inline { int N() => global::Billing.Rate.Get(); }`,
		"Report/Alias.cs":       `using Price = Billing.Rate; namespace Reporting; class Alias { int N() => Price.Get(); }`,
		"Report/Static.cs":      `using static Billing.Rate; namespace Reporting; class Static { int N() => Get(); }`,
		"Report/Unrelated.cs": `using Billing; namespace Reporting; class Unrelated {
			// Rate.Get()
			string S = @"C:\Rate.Get() ""quoted"""; string Raw = """ Rate.Get() """;
			int LocalOnly() => Local.Get(); /* new Rate(1); */
		}`,
		"Tests/Checks.csproj":   projectWith("../Report/./Report.csproj"),
		"Tests/Contract.cs":     `using Reporting; namespace Verification; public class Contract { [Xunit.Fact] public void Correct() { Summary.Total(); } }`,
		"Tests/SummaryTests.cs": `namespace Verification; class SummaryTests { void Check(){ Reporting.Summary.Total(); } }`,
		"Tests/Independent.cs":  `namespace Verification; class Independent { [Test] void Check() { Billing.Rate.Get(); } }`,
	}
	out := map[string]string{}
	for k, v := range files {
		out[prefix+k] = v
	}
	return out
}

func TestCSProjectGraph(t *testing.T) {
	r := synthetic(t)
	files := csSolution("")
	r.req.Base = r.commit(files)
	base := readReport(t, r.req)
	if base.Files != len(files) || base.Languages["C#"] != len(files) || base.Partial || base.Truncated {
		t.Fatalf("unexpected baseline %+v", base)
	}
	assertLink(t, base, "Report/Report.csproj", "Domain/Domain.csproj", "module")
	assertLink(t, base, "Tests/Checks.csproj", "Report/Report.csproj", "module")
	assertLink(t, base, "Domain/PrivateUse.cs", "Domain/Local.cs", "uses")
	assertLink(t, base, "Report/Summary.cs", "Report/Report.csproj", "module")
	for _, p := range []string{"Summary", "Alias", "Static"} {
		assertLink(t, base, "Report/"+p+".cs", "Domain/Rate.cs", "imports")
	}
	assertLink(t, base, "Report/Inline.cs", "Domain/Rate.cs", "uses")
	for _, l := range base.Links {
		if l.Kind != "module" && (l.From == "Tests/Independent.cs" || l.From == "Report/Unrelated.cs" || l.To == "Archive/Rate.cs") {
			t.Errorf("unrelated assembly or literal linked %+v", l)
		}
	}
	r.req.Head = r.commit(map[string]string{"Domain/Rate.cs": strings.Replace(files["Domain/Rate.cs"], "=> 1", "=> 2", 1)})
	out := readReport(t, r.req)
	wantTests := []string{"Tests/Contract.cs", "Tests/SummaryTests.cs"}
	wantCallers := slices.Concat([]string{"Report/Alias.cs", "Report/Inline.cs", "Report/Static.cs", "Report/Summary.cs"}, wantTests)
	if !slices.Equal(out.ImpactedPaths, wantCallers) || !slices.Equal(out.TestPaths, wantTests) || out.Partial ||
		out.HeadParsed != 1 || out.Reused != len(files) || strings.Contains(out.Context(4096), "Archive/") {
		t.Fatalf("unexpected PR retrieval %+v", out)
	}
	trace, err := Trace(t.Context(), r.req, TraceQuery{From: "Domain/Rate.cs", Target: "Tests/Contract.cs", Direction: "callers"})
	if err != nil || !trace.Reached || len(trace.Route) != 2 || trace.Route[0].From != "Report/Summary.cs" {
		t.Fatalf("trace through two projects %+v %v", trace, err)
	}
}

func TestCSRebindAfterReferenceChangesAndMove(t *testing.T) {
	r := synthetic(t)
	files := csSolution("src/")
	r.req.Base = r.commit(files)
	readReport(t, r.req)
	change := map[string]string{
		"src/Report/Report.csproj": projectWith("../Archive/Domain.csproj"),
		"src/Archive/Rate.cs":      strings.Replace(files["src/Archive/Rate.cs"], "=> 7", "=> 9", 1),
	}
	r.req.Head = r.commit(change)
	out := readReport(t, r.req)
	assertLink(t, out, "src/Report/Report.csproj", "src/Domain/Domain.csproj", "module")
	assertLink(t, out, "src/Report/Report.csproj", "src/Archive/Domain.csproj", "module")
	assertLink(t, out, "src/Report/Summary.cs", "src/Archive/Rate.cs", "imports")
	if out.Partial || out.HeadParsed != 2 || out.Reused != len(files) {
		t.Fatalf("unexpected overlay %+v", out)
	}
	check := func(prefix, dependency string) {
		t.Helper()
		nb, err := Lookup(t.Context(), r.req, prefix+"Report/Summary.cs")
		want := Link{prefix + "Report/Summary.cs", prefix + dependency + "/Rate.cs", "imports"}
		if err != nil || len(nb.Outgoing) != 2 || !slices.Contains(nb.Outgoing, want) {
			t.Fatalf("wrong cached binding %+v %v", nb, err)
		}
	}
	check("src/", "Domain")
	r.req.Base, r.req.Head = r.req.Head, ""
	if next := readReport(t, r.req); next.Parsed != 2 || next.Partial {
		t.Fatalf("incremental map %+v", next)
	}
	check("src/", "Archive")
	r.git("mv", "src", "moved")
	r.commit(nil)
	r.req.Base = r.commit(map[string]string{"README.md": "intervening push"})
	moved := readReport(t, r.req)
	if moved.Partial || moved.Reused != len(files) || moved.Parsed != 0 {
		t.Fatalf("move lost existing facts %+v", moved)
	}
	check("moved/", "Archive")
	r.req.Rebuild = true
	fresh := readReport(t, r.req)
	if !slices.Equal(moved.Links, fresh.Links) || moved.Context(12288) != fresh.Context(12288) {
		t.Fatal("cold and incremental references diverged")
	}
}

func TestCSVisibilityOverlay(t *testing.T) {
	r := synthetic(t)
	files := csSolution("")
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{
		"Domain/Local.cs":   strings.Replace(files["Domain/Local.cs"], "internal", "public", 1),
		"Tests/NewTests.cs": "namespace Verification; class NewTests {}",
	})
	got := readReport(t, r.req)
	assertLink(t, got, "Report/Unrelated.cs", "Domain/Local.cs", "imports")
	if !slices.Equal(got.ImpactedPaths, []string{"Domain/PrivateUse.cs", "Report/Unrelated.cs"}) ||
		!slices.Equal(got.TestPaths, []string{"Tests/NewTests.cs"}) || got.Partial {
		t.Fatalf("visibility overlay %+v", got)
	}
	r.git("rm", "-q", "Domain/Domain.csproj")
	r.req.Head = r.commit(nil)
	got = readReport(t, r.req)
	if !got.Partial || !slices.Contains(got.ImpactedPaths, "Report/Report.csproj") {
		t.Fatalf("lost evidence for a removed project %+v", got)
	}
}

func TestCSSourcePrecision(t *testing.T) {
	sources := map[string]string{
		"Lib/Lib.csproj":   plainCSProject,
		"Lib/Price.cs":     "namespace Library; public class Price {}",
		"App/App.csproj":   projectWith("../Lib/Lib.csproj"),
		"App/Property.cs":  `using Library; class Property { public int Price { get; set; } }`,
		"App/Method.cs":    `using Library; class Method { void Price() {} void Other() { Price(); } }`,
		"App/Local.cs":     `using Library; class Local { void Other() { var Price = 15; } }`,
		"App/Text.cs":      `using Library; class Text { string a = @"Path\Price.Get() ""x"""; string b = """"Price.Get() """ """"; }`,
		"App/Qualified.cs": "namespace App.Library; class Price {}",
		"App/Explicit.cs":  "namespace App; class Explicit { global::Library.Price value; }",
		"App/Generic.cs":   "using Library; class Generic { IEnumerable<Price> Values; }",
		"App/Alias.cs":     "using Lib = Library; class Alias { Lib.Price amount; }",
	}
	got := csGraph(t, sources)
	if got.Partial {
		t.Fatalf("unexpected exclusions: %+v", got)
	}
	assertLink(t, got, "App/Explicit.cs", "Lib/Price.cs", "uses")
	assertLink(t, got, "App/Generic.cs", "Lib/Price.cs", "imports")
	assertLink(t, got, "App/Alias.cs", "Lib/Price.cs", "imports")
	for _, l := range got.Links {
		if l.Kind != "module" && !slices.Contains([]string{"App/Explicit.cs", "App/Generic.cs", "App/Alias.cs"}, l.From) {
			t.Errorf("unexpected source link %+v", l)
		}
	}
	sources["App/Interpolation.cs"] = `using Library; class Interpolation { string S = $"Price.Get() {1}"; Price real; }`
	sources["App/Hidden.cs"] = "using Library;\n#if FLAG\nclass Hidden { Price conditional; }\n#endif"
	got = csGraph(t, sources)
	if !got.Partial {
		t.Fatal("unsupported expressions should be visible")
	}
	assertLink(t, got, "App/Interpolation.cs", "Lib/Price.cs", "imports")
	for _, l := range got.Links {
		if l.From == "App/Hidden.cs" && l.Kind != "module" {
			t.Errorf("conditional link %+v", l)
		}
	}
	for _, s := range []string{`@"unterminated`, `"""open`, `$"nested {Get("value")}"`, "namespace A {} namespace B {}", strings.Repeat(";", maxSourceTokens+1)} {
		if !parseFile("A.cs", "", []byte(s)).Partial {
			t.Errorf("missed incomplete input %.100s", s)
		}
	}
}

func TestCSLimitsAndTestSelection(t *testing.T) {
	var uses strings.Builder
	for i := 0; i <= maxAliases; i++ {
		fmt.Fprintf(&uses, "using Space%d; ", i)
	}
	got := csGraph(t, map[string]string{
		"Service.csproj": plainCSProject,
		"Call.cs":        uses.String() + "class Call { Thing value; }",
		"Thing.cs":       "namespace Space0; class Thing {}",
	})
	if !got.Partial || len(got.Links) != 2 {
		t.Fatalf("alias cap not enforced %+v", got)
	}
	r := resolver{cs: &csIndex{probes: maxCSLookups}}
	if dest, known := r.csType("service.csproj", "Thing"); !r.partial || !known || dest != "" {
		t.Fatal("type probe limit did not stop ambiguous resolution")
	}
	for _, name := range []string{"Test", "TestCase", "TestMethod", "Xunit.Fact", "TheoryAttribute", "TestClass"} {
		if !candidateTest("Contract.cs", parseFile("Contract.cs", "", []byte("["+name+"] class Contract {}"))) {
			t.Errorf("test attribute lost: %s", name)
		}
	}
	for _, name := range []string{"ApiTests.cs", "RuleTest.cs", "CheckoutSpecs.CS"} {
		if !candidateTest(name, &file{}) {
			t.Errorf("test filename lost: %s", name)
		}
	}
	if candidateTest("Tests.csproj", &file{}) || candidateTest("Other.cs", parseFile("Other.cs", "", []byte(`class A { string x = "[Test]"; }`))) {
		t.Fatal("manifest or string became a test suggestion")
	}
	if !excluded("lib/obj/Foo.cs") || !excluded("app/Bin/Generated.csproj") || excluded("bin/entry.js") {
		t.Fatal("generated-file exclusion leaked beyond C#")
	}
}

func TestCSDropsPreviousSnapshot(t *testing.T) {
	r := synthetic(t)
	files := csSolution("")
	r.req.Base = r.commit(files)
	c, err := openCache(r.req, r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// Version 7 could validly cache an empty view of a C#-only repo.
	idx, err := json.Marshal(searchIndex{Version: 7, Scope: c.key, Base: r.req.Base, Paths: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(snapshot{Version: 7, Scope: c.key, Base: r.req.Base, Files: map[string]*file{}})
	if err != nil {
		t.Fatal(err)
	}
	payload := append(binary.BigEndian.AppendUint32(nil, uint32(len(idx))), idx...)
	payload = append(payload, meta...)
	sum := sha256.Sum256(payload)
	if err := c.WriteFile(c.filename(), append(sum[:], payload...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Lookup(t.Context(), r.req, "Domain/Rate.cs"); !errors.Is(err, ErrNoMap) {
		t.Fatalf("obsolete map served: %v", err)
	}
	if got := readReport(t, r.req); got.Parsed != len(files) || got.Reused != 0 || got.Partial {
		t.Fatalf("old cache was trusted %+v", got)
	}
	if got := readReport(t, r.req); got.Parsed != 0 || got.Reused != len(files) {
		t.Fatalf("replacement not durable %+v", got)
	}
}

func BenchmarkCSProjectMap(b *testing.B) {
	r := synthetic(b)
	files := map[string]string{}
	for i := range 120 {
		maps.Copy(files, csSolution(fmt.Sprintf("team%03d/", i)))
	}
	r.req.Base = r.commit(files)
	const changed = "team078/Domain/Rate.cs"
	r.req.Head = r.commit(map[string]string{changed: strings.Replace(files[changed], "=> 1", "=> 4", 1)})
	readReport(b, r.req)
	for _, name := range []string{"Rebuild", "Warm"} {
		b.Run(name, func(b *testing.B) {
			req := r.req
			req.Rebuild = name == "Rebuild"
			b.ReportAllocs()
			for b.Loop() {
				got := readReport(b, req)
				if got.Files != len(files) || got.HeadParsed != 1 || got.Partial || got.Impacted != 6 || len(got.TestPaths) != 2 {
					b.Fatal("unexpected generated solution retrieval")
				}
			}
			b.ReportMetric(float64(len(files)), "files/op")
		})
	}
}
