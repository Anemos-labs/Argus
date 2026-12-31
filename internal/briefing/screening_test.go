package briefing

import (
	"bytes"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func TestPrefiltersAgreeWithUnabridgedExpressions(t *testing.T) {
	if len(assignment.starts) == 0 || len(credential.starts) == 0 {
		t.Fatal("no literal search hints")
	}
	var examples []string
	for _, name := range []string{"Authorization", "Cookie", "api-Key", "PRIVATE KEY", "access_key", "secret-key", "Token", "secret", "Passwd", "Password", "passphrase", "credential", "client_id", "Paſſword", "toKen"} {
		for _, op := range []string{"=", " : ", " := ", "\t= ", "\n:\n", "==", ""} {
			examples = append(examples, name+"\""+op+"value", name+op+"x")
		}
	}
	examples = append(examples,
		"-----BEGIN EXAMPLE KEY", "-----BEGIN CERTIFICATE", "github_"+"pat_", "xoxb"+"-",
		"sk_"+"live_", "g"+"ho_abcdefgh", "sk"+"-abcdefghijkl", "bearer "+"abcdefghijkl",
		"Basic "+"abcdefghijkl", "eyJ"+"abcdefgh.abcdefgh.signature", "AKIA"+strings.Repeat("A", 16),
		"asia"+strings.Repeat("a", 16), "/uſers/example/", "/HOME/person/", "a"+"@example.test",
		"http://localhost/test", "http://a"+"@b", "apiKey", "abCookie()", "secretary", "key == key", "ab/1",
	)
	for _, prefix := range []string{"", "P", "rePeat", "\t", "\n", "éxemple ", "Σ test ", "ı", "Ka", "ſ-"} {
		for _, item := range examples {
			b := []byte(prefix + item)
			want := opaqueValue(b) || assignment.Match(b) || privateAddress.Match(b) || credential.Match(b)
			if privateText(b) != want {
				t.Fatal("hint missed part of a rule")
			}
		}
	}
	if !privateText([]byte(strings.Repeat("height ", 600) + "bAsIc " + "abcdefghijkl")) {
		t.Fatal("lost a late match in a long file")
	}
	fallback := prefixed([]string{"[xy]z", "other"}, "!")
	if !fallback.match([]byte("prefix YZ!"), []byte("prefix yz!")) {
		t.Fatal("missing literal must force full scan")
	}
}

func TestOnDemandChecksTheOriginalScreenedBytes(t *testing.T) {
	ctx := t.Context()
	d := newCheckout(t, map[string]string{
		"aa.ts": "first();\n", "bb.ts": "other();\n", "cc.ts": "first();\n",
	})
	head := d.commit(t)
	l, err := openLibrary(ctx, string(d), head, nil, nil, nil, 0, 0)
	if err != nil || l.OnDemand() != 3 {
		t.Fatal(l, err)
	}
	a, b, c := l.byPath["aa.ts"], l.byPath["bb.ts"], l.byPath["cc.ts"]
	if a == nil || b == nil || c == nil || a.size != b.size || a.id == b.id || a.screened == b.screened || a.screened != c.screened {
		t.Fatal("bad identity")
	}
	var reads int
	if err = l.readObjects(ctx, []*file{a, c, b}, func(_ int, _ []byte) { reads++ }); err != nil || reads != 3 {
		t.Fatal(reads, err)
	}
	// A catalog entry for a different same-size text must be rejected
	// before the callback, even when another path requested that blob.
	a.id = b.id
	for _, set := range [][]*file{{a}, {b, a}, {a, b}} {
		if err = l.readObjects(ctx, set, func(_ int, _ []byte) { t.Fatal("unscreened bytes") }); err == nil {
			t.Fatal("accepted a different file")
		}
	}
}

func TestGoPackagePathsUseHardLineBreaks(t *testing.T) {
	ctx := t.Context()
	hidden := "domain.invalid/large/service/metadata/messages/filters/v2"
	source := "package service\r\nimport alias \"" + hidden + "\"\r\nfunc Charge() {}\r\n// see " + hidden + "\r\nfunc Next() {}\r\n"
	d := newCheckout(t, map[string]string{"a.go": source, "z.md": source, "denied.go": source})
	head := d.commit(t)
	strict, err := OpenLibrary(ctx, string(d), head, nil, nil)
	if err != nil || strict.Len() != 0 {
		t.Fatal(strict, err)
	}
	for _, limit := range []int{0, 12} {
		l, err := openLibrary(ctx, string(d), head, []string{"a.go"}, func(name string) bool { return name == "denied.go" }, func(string) bool { return false }, limit, maxLibraryBytes)
		if err != nil || l.Len() != 1 || !l.Contains("a.go") || l.Masked() != 1 {
			t.Fatal("wrong access", l, err)
		}
		for i := range 5 {
			line := i + 1
			sel, stats, err := l.Resolve(ctx, []Lookup{{Path: "a.go", Line: line}}, LookupScope{Bytes: 8192})
			if err != nil || strings.Contains(sel.Context, "filters") || strings.Contains(sel.Context, "alias") || strings.Contains(sel.Context, "\\u0000") {
				t.Fatal(line, err)
			}
			if line%2 == 0 {
				if stats.Unavailable != 1 || sel.Context != "" {
					t.Fatal("hidden row returned")
				}
			} else if stats.Matched != 1 || len(sel.Spans) != 1 || sel.Spans[0].Start != line || sel.Spans[0].End != line {
				t.Fatal("changed coordinates", line, stats)
			}
		}
	}
	for _, extra := range []string{
		"var x = \"" + hidden + "\"",
		"func split() {send(\"" + hidden + "\"+\n \"more\")}",
		"func split() {send(\"" + hidden + "\", " + strings.Repeat("f4", 16) + ")}",
		"// " + strings.Repeat("x0", 16), "var s = " + strings.Repeat("y1", 16),
		"/* " + hidden + " */", "var x=`" + hidden + "`", "var x=\"unfinished",
		"// hi" + "@example.invalid", "var " + "token" + " = value", "// gh" + "p_" + "synthetic", "\x00",
		"// " + strings.Repeat("a6", 16) + "/extra/data", strings.Repeat("// "+hidden+"\n", 65),
	} {
		if maskedGoPaths([]byte(source+extra)) != nil {
			t.Fatal("unrelated omission was relaxed")
		}
	}
	raw := []byte(source)
	if v := maskedGoPaths(raw); len(v) != len(raw) || !bytes.Equal(raw, []byte(source)) {
		t.Fatal("mutated input")
	}
	packet := source + "//line elsewhere.go:89\nfunc routes() {\n send(\"" + hidden + "\")\n notify()\n}\n"
	rows := bytes.Split(maskedGoPaths([]byte(packet)), []byte{'\n'})
	if len(rows) != 11 || rows[7][0] != 0 || string(rows[8]) != " notify()" ||
		bytes.Contains(bytes.Join(rows, nil), []byte(hidden)) {
		t.Fatal("path masking followed a remapped position")
	}
}

func TestPrefiltersAgreeOnOverlapsAndDenseInput(t *testing.T) {
	check := func(s string) {
		b := []byte(s)
		lower := asciiLower(b)
		n := 65
		if assignment.match(b, lower) != assignment.Match(b) ||
			credential.match(b, lower) != credential.Match(b) ||
			address(b, lower) != privateAddress.Match(b) ||
			unfinished.match(b, lower) != unfinished.Match(b) ||
			!reflect.DeepEqual(assignment.hits(b, lower, n), assignment.FindAllIndex(b, n)) {
			t.Fatal("prefilter changed the match or its location")
		}
	}
	check(strings.Repeat("secret ", 3000) + "cookie\t" + "=a;")
	check(strings.Repeat("secret ", 1100) + strings.Repeat(" a", 70000) + "method(token:=a)")
	check(strings.Repeat("a + toKen==v; \n secRetkey: cookie=secret=_; ", 110))
	// Include shared prefixes, repeated delimiters, case-folding, invalid
	// bytes and matches consuming part of the next candidate.
	const count = 750
	r := rand.New(rand.NewPCG(31, 451))
	pieces := []string{"api", "KeY", "-", "secretKey", "secret", "client", "_id", "password", "password:", "passwd", "Paſſ", "toKen",
		":\n", ":", ":=", "==", " ", "\r\n", "\n", "\t", "-", "\xff", "/HoME/", "@", "//", ":::", "x@org.test", ".", "git", "Hub_", "pat_", "\"", "'", "x", "y", "♬", "é"}
	for range count {
		var b strings.Builder
		for range 25 {
			b.WriteString(pieces[r.IntN(len(pieces))])
		}
		check(b.String())
	}
}

func TestCommentBreaksPreservePhysicalLines(t *testing.T) {
	ctx := t.Context()
	id := strings.Repeat("r5", 17)
	source := "int good();\r\n  // location\r\n  // " + id + "\r\n// reference\r\nint next();\n/* description\n\n * " + id + "\n */\nint last();"
	raw := []byte(source)
	hidden := maskedComments(raw)
	if len(hidden) != len(raw) || bytes.Contains(hidden, []byte(id)) || bytes.Contains(hidden, []byte("reference")) ||
		bytes.Contains(hidden, []byte("description")) || string(raw) != source {
		t.Fatal("incomplete masking or changed physical offsets")
	}
	d := newCheckout(t, map[string]string{"item.cpp": source, "other.ts": source})
	head := d.commit(t)
	for _, cache := range []int{0, 8} {
		l, err := openLibrary(ctx, string(d), head, []string{"item.cpp"}, nil, func(string) bool { return false }, cache, maxLibraryBytes)
		if err != nil || l.Len() != 1 || !l.Contains("item.cpp") || l.Masked() != 1 {
			t.Fatal("unexpected selection", err)
		}
		for line := 1; line <= 10; line++ {
			excerpt, stats, err := l.Resolve(ctx, []Lookup{{Path: "item.cpp", Line: line}}, LookupScope{Bytes: 4096})
			if err != nil {
				t.Fatal(err)
			}
			switch line {
			case 1, 5, 10:
				if stats.Matched != 1 || len(excerpt.Spans) != 1 || excerpt.Spans[0].Start != line || excerpt.Spans[0].End != line || strings.Contains(excerpt.Context, id) {
					t.Fatal("moved or crossed a break", line, stats)
				}
			default:
				if stats.Unavailable != 1 || excerpt.Context != "" {
					t.Fatal("comment visible", line)
				}
			}
		}
	}
}

func TestCommentBreaksRequireIsolatedRows(t *testing.T) {
	id := strings.Repeat("w2", 17)
	line := "// " + id + "\n"
	for _, bad := range []string{
		"// " + id + "\\\nmore", "prefix\\  \n" + line, "prefix??/\n" + line,
		"send(\"" + id + "\");\n" + line, "int x; " + line, "/* " + id + " */ return 1;",
		"/* " + id, "/* /* " + id + " */", "R\"delim(\n" + line + ")delim\"",
		"// gh" + "p_" + "synthetic\n" + line, "auto " + "token" + " = v;\n" + line,
		line + "// a" + "@example.test\n", line + "\x00", line + strings.Repeat("x", 512<<10),
		strings.Repeat(line, 65),
	} {
		if maskedSource("code.c", []byte(bad), true) != nil {
			t.Fatal("unrelated signal was relaxed")
		}
	}
	if maskedSource("code.c", []byte("/*\n * "+id+"\n */\nint f();"), false) == nil ||
		maskedSource("code.hpp", []byte(line+"int f();\nauto s=R\"(text)\";\n"), true) == nil {
		t.Fatal("isolated comment unavailable")
	}
}
