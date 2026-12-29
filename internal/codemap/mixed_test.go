package codemap

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

type languageCase struct {
	files          map[string]string
	changes        map[string]string
	callers, tests []string
	lookup         string
}

// Independent Java/Rust projects deliberately reuse class, module and test
// names. Only package and crate identities distinguish neighboring projects.
func languageProject(i int) languageCase {
	pkg := fmt.Sprintf("demo.panel%d", i)
	j := fmt.Sprintf("android/p%03d/src/main/java/demo/panel%d/", i, i)
	test := strings.Replace(j, "/main/", "/test/", 1)
	r := fmt.Sprintf("native/p%03d/", i)
	crate := fmt.Sprintf("panel_%d", i)
	files := map[string]string{
		j + "Scale.java":          "package " + pkg + "; public class Scale { public static int get() { return 2; } }",
		j + "Service.java":        "package " + pkg + "; public class Service { public int value(){return Scale.get();} }",
		j + "Adapter.java":        "package client.panel" + fmt.Sprint(i) + "; import static " + pkg + ".Scale.get; public class Adapter { public int value(){return get();} }",
		j + "Decoy.java":          "package " + pkg + "; public class Decoy { String hint=\"class Scale\"; }",
		test + "ServiceTest.java": "package " + pkg + "; class ServiceTest { Service service = new Service(); }",
		test + "ScaleTest.java":   "package " + pkg + "; class ScaleTest { int actual = Scale.get(); }",
		r + "Cargo.toml":          fmt.Sprintf("[package]\nname=\"panel-%d\"\nversion=\"0.1.0\"\nedition=\"2021\"\n", i),
		r + "src/lib.rs":          "pub mod scale;\npub mod render;\npub mod decoy;\n",
		r + "src/scale.rs":        "pub fn amount() -> i32 { 2 }\n",
		r + "src/render.rs":       "use crate::scale::amount;\npub fn draw() -> i32 { amount() }\n",
		r + "src/decoy.rs":        "pub fn spare() -> i32 { 1 }\n",
		r + "tests/view.rs":       "use " + crate + "::render::draw;\n#[test] fn view(){ assert!(draw()>0); }\n",
		r + "tests/unit.rs":       "use " + crate + "::scale::amount;\n#[test] fn unit(){ assert!(amount()>0); }\n",
		r + "tests/decoy.rs":      "use " + crate + "::decoy::spare;\n#[test] fn unrelated(){ assert!(spare()>0); }\n",
	}
	tests := []string{test + "ScaleTest.java", test + "ServiceTest.java", r + "tests/unit.rs", r + "tests/view.rs"}
	return languageCase{
		files: files,
		changes: map[string]string{
			j + "Scale.java":   strings.Replace(files[j+"Scale.java"], "return 2", "return 3", 1),
			r + "src/scale.rs": strings.Replace(files[r+"src/scale.rs"], "2 }", "3 }", 1),
		},
		callers: slices.Concat(tests, []string{j + "Service.java", j + "Adapter.java", r + "src/lib.rs", r + "src/render.rs"}),
		tests:   tests,
		lookup:  r + "src/scale.rs",
	}
}

func mixedProjects(n int) []languageCase {
	cases := make([]languageCase, n)
	for i := range cases {
		cases[i] = languageProject(i)
	}
	return cases
}

func mixedBaseline(r *repo, cases []languageCase) {
	files := map[string]string{}
	for _, c := range cases {
		maps.Copy(files, c.files)
	}
	r.req.Base = r.commit(files)
}

func TestMixedLanguageRetrieval(t *testing.T) {
	r := synthetic(t)
	cases := mixedProjects(8)
	mixedBaseline(r, cases)
	base := readReport(t, r.req)
	if base.Files != 14*len(cases) || base.Edges != 18*len(cases) || base.Partial {
		t.Fatalf("baseline files %d, edges %d, partial %t", base.Files, base.Edges, base.Partial)
	}
	var hits, tests int
	changes := map[string]string{}
	for _, c := range cases {
		maps.Copy(changes, c.changes)
		r.req.Head = r.commit(changes)
		out := readReport(t, r.req)
		if out.Changed != 2 || out.HeadParsed != 2 || out.Reused != base.Files || out.Partial || out.Truncated {
			t.Fatalf("wrong incremental work %+v", out)
		}
		if !slices.Equal(slices.Sorted(slices.Values(out.ImpactedPaths)), slices.Sorted(slices.Values(c.callers))) ||
			!slices.Equal(slices.Sorted(slices.Values(out.TestPaths)), slices.Sorted(slices.Values(c.tests))) {
			t.Fatalf("retrieved %+v, want callers %v and tests %v", out, c.callers, c.tests)
		}
		hits += len(out.ImpactedPaths)
		tests += len(out.TestPaths)
		ctx := out.Context(12288)
		for _, p := range c.callers {
			if !strings.Contains(ctx, p) {
				t.Fatalf("missing context path %s", p)
			}
		}
		if strings.Contains(strings.ToLower(ctx), "decoy") {
			t.Fatal("retrieved a disconnected test or module")
		}
		req := r.req
		req.Rebuild = true
		if rebuilt := readReport(t, req); rebuilt.Context(12288) != ctx {
			t.Fatal("warm and rebuilt context diverged")
		}
		changes = map[string]string{}
		for p := range c.changes {
			changes[p] = c.files[p]
		}
	}
	t.Logf("%d cases, %d/%d callers and %d/%d test sources, zero extra paths", len(cases), hits, 8*len(cases), tests, 4*len(cases))
}

func BenchmarkMixedMap(b *testing.B) {
	r := synthetic(b)
	cases := mixedProjects(128)
	mixedBaseline(r, cases)
	c := cases[len(cases)/2]
	r.req.Head = r.commit(c.changes)
	readReport(b, r.req)
	for _, kind := range []string{"cold", "warm", "lookup"} {
		b.Run(kind, func(b *testing.B) {
			req := r.req
			req.Rebuild = kind == "cold"
			b.ReportAllocs()
			var parsed, reused int
			for b.Loop() {
				if kind == "lookup" {
					out, err := Lookup(b.Context(), req, c.lookup)
					if err != nil || out.Total != 1 || len(out.Incoming) != 3 {
						b.Fatalf("lookup returned %+v, %v", out, err)
					}
					continue
				}
				out := readReport(b, req)
				parsed, reused = out.Parsed+out.HeadParsed, out.Reused
				if out.Impacted != 8 || len(out.TestPaths) != 4 || out.HeadParsed != 2 || out.Files != 14*len(cases) || out.Partial {
					b.Fatalf("incomplete impact report %+v", out)
				}
			}
			b.ReportMetric(float64(parsed), "parsed/op")
			b.ReportMetric(float64(reused), "reused/op")
		})
	}
}
