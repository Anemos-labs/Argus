package codemap

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestChangedAndNearbyTests(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"shade.go":              "package shade\nfunc Tint() int {return 1}",
		"shade_test.go":         "package shade\nfunc TestTint(){ _=Tint() }",
		"retired_test.go":       "package shade\nfunc TestOld(){ _=Tint() }",
		"lib.py":                "def scale(): return 1",
		"test_lib.py":           "from lib import scale",
		"test_lib.pyi":          "from lib import scale",
		"view.ts":               "export const shade = 1;",
		"view.test.ts":          "import './view';",
		"__tests__/palette.js":  "import '../view';",
		"__tests__/shadow.d.ts": "import '../view';",
		"other.rb":              "require_relative 'view'",
	})
	r.git("rm", "-q", "retired_test.go")
	r.req.Head = r.commit(map[string]string{
		"shade.go":       "package shade\nfunc Tint() int {return 2}",
		"lib.py":         "def scale(): return 2",
		"view.ts":        "export const shade = 2;",
		"view.spec.jsx":  "import './view';",
		"other.rb":       "require_relative 'lib'",
		"test_other.rb":  "require_relative 'other'",
		"tests/Makefile": "all:\n",
	})
	out := readReport(t, r.req)
	want := []string{"view.spec.jsx", "__tests__/palette.js", "shade_test.go", "test_lib.py", "view.test.ts"}
	if !slices.Equal(out.TestPaths, want) || out.Changed != 8 || !slices.Contains(out.ChangedPaths, "test_other.rb") {
		t.Fatalf("candidate tests %+v, want %v", out, want)
	}
	for _, p := range want {
		if !strings.Contains(out.Context(12288), "candidate_test \""+p+"\"") {
			t.Errorf("missing test suggestion %s", p)
		}
	}
}

func TestTestShortlistUsesAllCallers(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{"entry.ts": "export const n=1;"}
	for i := range maxPaths + 10 {
		files[fmt.Sprintf("a%03d.ts", i)] = "import './entry';"
	}
	for i := range maxTestPaths + 10 {
		files[fmt.Sprintf("z%03d.spec.ts", i)] = "import './entry';"
	}
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{"entry.ts": "export const n=2;", "z999.test.ts": "import './entry';"})
	out := readReport(t, r.req)
	if !out.Truncated || out.Partial || len(out.TestPaths) != maxTestPaths || out.TestPaths[0] != "z999.test.ts" || out.TestPaths[1] != "z000.spec.ts" {
		t.Fatalf("priority or sample size incorrect %+v", out)
	}
	if slices.Contains(out.ImpactedPaths, "z000.spec.ts") || !strings.Contains(out.Context(2048), "candidate_test \"z000.spec.ts\"") {
		t.Fatal("test selection must precede the caller display limit")
	}
}

func TestUnsupportedChangesAreVisibleWithoutGuessedTargets(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"lib.rb": "def name = 1\n", "tests/lib_test.rb": "require_relative '../lib'\n"})
	r.req.Head = r.commit(map[string]string{"lib.rb": "def name = 2\n"})
	out := readReport(t, r.req)
	if out.Files != 0 || out.Edges != 0 || len(out.TestPaths) > 0 || out.Changed != 1 ||
		!slices.Equal(out.ChangedPaths, []string{"lib.rb"}) || !strings.Contains(out.Context(500), "changed \"lib.rb\"") {
		t.Fatalf("unexpected unsupported-language report %+v", out)
	}
}

func TestStaticLexicalLimits(t *testing.T) {
	source := "fn note<'a>(v:&'a str) -> &'a str { let _='界'; let _=br#\"crate::wrong::a()\"#; let _=crate::right::work(); v }"
	f := parseFile("lib.rs", "", []byte(source))
	if f.Partial || !slices.Equal(f.Uses, []string{"crate/right/work"}) {
		t.Fatalf("literal parsing %+v", f)
	}
	for _, tt := range []struct{ p, source string }{
		{"lib.rs", "/* nested /* unclosed */"},
		{"lib.rs", "let _=r###\"unclosed"},
		{"lib.rs", "#[path=\"custom.rs\"] mod helper;"},
		{"Lib.java", "class Lib { String note=\"\"\"\n unclosed"},
		{"Lib.java", "package foo; " + strings.Repeat("{} ", maxSourceTokens/2+1)},
	} {
		if f := parseFile(tt.p, "", []byte(tt.source)); !f.Partial {
			t.Fatalf("did not flag incomplete metadata in %s", tt.p)
		}
	}
}
