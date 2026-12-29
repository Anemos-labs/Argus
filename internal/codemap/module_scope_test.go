package codemap

import (
	"errors"
	"testing"
)

func TestRepeatedModuleRoots(t *testing.T) {
	r := synthetic(t)
	const manifest = "module example.invalid/store\n"
	const source = "package lib\nfunc Value() int {return 1}\n"
	const consumer = `package client
import alias "example.invalid/store/lib"
func Read() int {return alias.Value()}
`
	r.req.Base = r.commit(map[string]string{
		"one/go.mod": manifest, "one/lib/value.go": source, "one/client/client.go": consumer,
		"two/go.mod": manifest, "two/lib/value.go": source, "two/client/client.go": consumer,
		"check/go.mod": "module example.invalid/check\n", "check/test.go": consumer,
		"missing/go.mod": manifest, "missing/client.go": consumer,
		"other/go.mod":        "module example.invalid/other\n",
		"other/client.go":     `package other; import "example.invalid/other/nested"`,
		"other/nested/go.mod": "module example.invalid/other/nested\n",
		"other/nested/api.go": "package nested\n",
	})
	for range 2 {
		m := readReport(t, r.req)
		if m.Partial || m.CandidateLinks != 2 || m.UnresolvedImports != 1 {
			t.Fatalf("unexpected import diagnostics %+v", m)
		}
		for _, copy := range []string{"one", "two"} {
			assertLink(t, m, copy+"/client/client.go", copy+"/lib/value.go", "imports")
			assertLink(t, m, "check/test.go", copy+"/lib/value.go", "candidate")
		}
		assertLink(t, m, "other/client.go", "other/nested/api.go", "imports")
		for _, l := range m.Links {
			if l.Kind == "module" {
				continue
			}
			if l.From == "missing/client.go" || l.From == "one/client/client.go" && l.To != "one/lib/value.go" ||
				l.From == "two/client/client.go" && l.To != "two/lib/value.go" {
				t.Fatalf("crossed module boundary %+v", l)
			}
		}
	}
	r.req.Head = r.commit(map[string]string{"one/lib/value.go": "package lib\nfunc Value() int {return 2}\n"})
	m := readReport(t, r.req)
	if m.Partial || m.Impacted != 2 || m.CandidateLinks != 2 || m.UnresolvedImports != 1 {
		t.Fatalf("expected local caller and possible external consumer %+v", m)
	}
	assertLink(t, m, "one/client/client.go", "one/lib/value.go", "imports")
	assertLink(t, m, "check/test.go", "one/lib/value.go", "candidate")
}

func TestMapDiagnosticsOnColdAndWarmIndex(t *testing.T) {
	r := synthetic(t)
	const pkg = `{"name":"local-store","main":"index.js"}`
	r.req.Base = r.commit(map[string]string{
		"a/package.json": pkg, "a/index.js": "export default 1;",
		"b/package.json": pkg, "b/index.js": "export default 2;",
		"a/local.js": `import value from "./index.js";`,
	})
	m := readReport(t, r.req)
	if m.Partial {
		t.Fatal("independent workspaces should have full local links")
	}
	assertLink(t, m, "a/local.js", "a/index.js", "imports")
	r.req.Head = r.commit(map[string]string{"use.js": `import choice from "local-store";`, "bad.js": "const x='unfinished"})
	overlay := readReport(t, r.req)
	if !overlay.Partial || overlay.ParseGaps != 1 || !overlay.ResolutionGap {
		t.Fatalf("lost PR diagnostics %+v", overlay)
	}
	base := r.req
	base.Head = ""
	ok, err := MatchesBase(t.Context(), base)
	if err != nil || !ok {
		t.Fatalf("PR affected trusted index %v", err)
	}
	r.req.Base, r.req.Head = r.req.Head, ""
	for range 2 {
		m = readReport(t, r.req)
		if !m.Partial || !m.ResolutionGap || m.ParseGaps != 1 || m.Skipped != 0 {
			t.Fatalf("lost diagnostics %+v", m)
		}
		for _, l := range m.Links {
			if l.From == "use.js" {
				t.Fatalf("guessed a workspace %+v", l)
			}
		}
		if ok, err := MatchesBase(t.Context(), r.req); ok || !errors.Is(err, ErrPartialMap) {
			t.Fatalf("partial index trusted %v", err)
		}
	}
}
