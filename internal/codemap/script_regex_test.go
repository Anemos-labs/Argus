package codemap

import (
	"slices"
	"testing"
)

func TestScriptRegexpImports(t *testing.T) {
	for _, expression := range []string{
		`/require("ghost")/.test(text);`,
		`const q = /['/]/g;`,
		`const re = /[\]/*]import "ghost"/i;`,
		`const path = /^https?:\/\/[^"]+\//;`,
		`const test = x => /require('ghost')/.test(x);`,
		`function check() { return /* note */ /["]/; }`,
		`const pick = ok ? /[//]/ : /[/*]/;`,
		`const ratio = x / /[']/g.test(value);`,
		`const array = [/a\\/g, /b\/c/];`,
		"const q = /[`]/; // require('ghost')\n",
	} {
		var f file
		f.parseJS([]byte(expression + ` import "./real";`))
		if f.Partial || !slices.Equal(f.Imports, []reference{{Path: "./real"}}) {
			t.Errorf("after %q: partial=%t imports=%v", expression, f.Partial, f.Imports)
		}
	}
}

func TestScriptRegexpDivisionAndComments(t *testing.T) {
	for _, value := range []string{"value", "42", "obj.return", "f(x)", "a[0]", "x++", "x--", "'text'", "/ok/i"} {
		var f file
		f.parseJS([]byte(`const x = ` + value + ` / require("unit") / divisor; /* import "ghost" */`))
		if f.Partial || !slices.Equal(f.Imports, []reference{{Path: "unit"}}) {
			t.Errorf("division after %q: partial=%t imports=%v", value, f.Partial, f.Imports)
		}
	}
	var f file
	f.parsePython([]byte("value = 8 // 2 / 2 # require('ghost')\nimport real\n"))
	if f.Partial || !slices.Equal(f.Imports, []reference{{Path: "real"}}) {
		t.Fatalf("Python division: partial=%t imports=%v", f.Partial, f.Imports)
	}
}

func TestScriptRegexpIncomplete(t *testing.T) {
	for _, source := range []string{
		`const x = /unfinished`, `const x = /[unfinished/`, `const x = /escaped\/`,
		"const x = /abc\n/; import 'ghost'", "const x = /abc\u2028/; import 'ghost'",
		`const x = /ok/; 'unfinished`, `const x = /ok/; /* unfinished`,
	} {
		var f file
		f.parseJS([]byte(source))
		if !f.Partial || len(f.Imports) != 0 {
			t.Errorf("expected incomplete %q: partial=%t imports=%v", source, f.Partial, f.Imports)
		}
	}
}
