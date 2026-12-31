package briefing

import (
	"bytes"
	"strings"
	"testing"
)

func TestMaskedSupportOnlyAllowsClosedAssignments(t *testing.T) {
	const visible = "usePrice(item);\n"
	for _, v := range []string{
		"const token = loadTicket();",
		"\tclient_id: loadTicket(),\r",
		"clientSecret = 'loadTicket'; const accessKey = loadTicket();",
	} {
		original := []byte(visible + v + "\n" + visible)
		b := maskedSupport(original)
		if len(b) != len(original) || b[len(visible)] != 0 || bytes.Contains(b, []byte("loadTicket")) ||
			!bytes.Contains(original, []byte("loadTicket")) || bytes.Count(b, []byte(visible)) != 2 {
			t.Error("mask must preserve offsets, neighboring text and original input")
		}
	}
	for _, unsafe := range []string{
		"const token =\n next();", "const token = '''example''';", "token = `x`;", "token = plain",
		"cookie: make(\n  value),", "key = first;", "secret = start; // end;",
		"token = read();\ncredential =\n next;", "secret = next();\nsecret\n: value;",
		"token = read();\nextra = '\u202e';", "token = read();\nother\x00;",
		"token = read();\ncontact@example.invalid", "token = 'user@example.invalid';",
		"token = 'github_pat_example';", "token = '" + strings.Repeat("x1", 18) + "';",
		strings.Repeat("token = read();\n", 65),
		strings.Repeat("x", 512<<10) + "\ntoken=read();",
	} {
		if maskedSupport([]byte(visible+unsafe+"\n"+visible)) != nil {
			t.Error("accepted unsupported source")
		}
	}
	if maskedSupport([]byte("token = x;\n")) != nil {
		t.Error("empty file counted")
	}
}

func TestSearchKeepsOnlyVisibleSourceOnEitherSide(t *testing.T) {
	t.Parallel()
	const path = "src/cart.ts"
	const first = "selectBasket();"
	const last = "finishBasket();"
	const private = "const token = withheldValue();"
	const text = first + "\r\n" + private + "\r\n" + last
	files := map[string]string{
		path:                text,
		"test/cart.test.ts": "const token = testValue();\ncheckTotals();\n",
		"copy.md":           text,
		"edited.ts":         "caller();\n" + private,
		"excluded.ts":       "another();\n" + private,
		"other.md":          "docs\n" + private,
		"bad.ts":            "total();\nconst token =\n  read();\n",
	}
	d := newCheckout(t, files)
	head := d.commit(t)
	unchanged := func(name string) bool { return name != "edited.ts" }
	exclude := func(name string) bool { return name == "excluded.ts" }
	strict, err := OpenLibrary(t.Context(), string(d), head, nil, exclude)
	if err != nil || strict.Len() != 0 {
		t.Fatal("source recovered without scope", err)
	}
	d.put(t, path, "workingTreeOnly();\n")
	for _, cache := range []int{0, 100} {
		lib, err := openLibrary(t.Context(), string(d), head, []string{path}, exclude, unchanged, cache, maxLibraryBytes)
		if err != nil || lib.Len() != 2 || lib.Masked() != 2 || !lib.Contains(path) || !lib.Contains("test/cart.test.ts") ||
			(lib.OnDemand() == 2) != (cache == 0) {
			t.Fatal("wrong source scope or cache", lib, err)
		}
		for _, q := range []Lookup{{Path: path, Line: 2}, {Symbol: "withheldValue"}, {Symbol: "testValue"}, {Path: "copy.md", Line: 1}, {Path: "edited.ts", Line: 1}} {
			sel, n, err := lib.Resolve(t.Context(), []Lookup{q}, LookupScope{Bytes: 8192})
			if err != nil || n.Unavailable != 1 || len(sel.Spans) != 0 || sel.Context != "" {
				t.Fatal("hidden line became evidence", q, n, err)
			}
		}
		for _, tc := range []struct {
			q    Lookup
			line int
			want string
		}{
			{Lookup{Path: path, Line: 1}, 1, first},
			{Lookup{Path: path, Line: 3}, 3, last},
			{Lookup{Symbol: "selectBasket"}, 1, first},
			{Lookup{Symbol: "finishBasket"}, 3, last},
			{Lookup{Symbol: "checkTotals"}, 2, "checkTotals();"},
		} {
			sel, n, err := lib.Resolve(t.Context(), []Lookup{tc.q}, LookupScope{Bytes: 8192})
			if err != nil || n.Matched != 1 || len(sel.Spans) != 1 || sel.Spans[0].Start != tc.line || sel.Spans[0].End != tc.line ||
				!strings.Contains(sel.Context, tc.want) || strings.Contains(sel.Context, "token") || strings.Contains(sel.Context, `\u0000`) ||
				strings.Contains(sel.Numbered(128), "withheldValue") {
				t.Errorf("wrong excerpt after masking %v: %+v %v", tc.q, sel.Spans, err)
			}
		}
		// Earlier revisions do not inherit partial access.
		prior, err := lib.Before(t.Context(), string(d), "bad", []string{path})
		if err != nil || len(prior.files) != 0 {
			t.Error("partial source became a history candidate", err)
		}
	}
}
