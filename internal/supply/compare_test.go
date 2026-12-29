package supply

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func check(t *testing.T, got Summary, partial bool, want ...Delta) {
	t.Helper()
	if got.Changes == nil || got.Partial != partial || got.Total != len(want) || !slices.Equal(got.Changes, want) {
		t.Fatalf("got %+v\nwant partial=%v changes=%+v", got, partial, want)
	}
}

func row(path, section, pkg, before, after string) Delta {
	return Delta{Path: path, Section: section, Package: pkg, Before: before, After: after, Count: 1}
}

func TestSupported(t *testing.T) {
	for _, path := range []string{"package.json", "tools/🚢/package-lock.json", "web build/GO.MOD", "lib/go.sum"} {
		if !Supported(path) {
			t.Errorf("expected support for %q", path)
		}
	}
	for _, path := range []string{
		"", ".", "..", "libs/go.mod/", "go.mod.old", "package.yaml", "packages.json", "module.jsx",
		"foo//package.json", "foo/../go.mod", "/go.sum", "x/./go.sum", "foo\\bar/package.json",
		"C:/package.json", " foo/package.json", "lib /go.mod", "\x00/go.sum", "\xff/go.sum",
		"lib\u202e/go.sum", strings.Repeat("a", 4096) + "/go.mod", "pacKage.json",
	} {
		if Supported(path) {
			t.Errorf("unexpected support for %q", path)
		}
		check(t, Compare(path, nil, []byte("{}")), true)
	}
}

func TestJSONContractAndMissingSide(t *testing.T) {
	manifest := []byte(`{"dependencies":{"left":"^2.1.0"}}`)
	check(t, Compare("package.json", nil, nil), true)
	check(t, Compare("package.json", []byte{}, manifest), true)
	check(t, Compare("package.json", manifest, []byte{}), true)
	check(t, Compare("package.json", manifest, manifest), false)
	check(t, Compare("package.json", manifest, nil), false, row("package.json", "dependencies", "left", "^2.1.0", ""))
	s := Compare("hidden/dir/PACKAGE.JSON", nil, manifest)
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	const wire = `{"changes":[{"path":"package.json","package":"left","section":"dependencies","before":"","after":"^2.1.0","checksumChanged":false,"registryChanged":false,"count":1}],"partial":false,"total":1}`
	if string(data) != wire {
		t.Fatalf("wire contract changed: %s", data)
	}
	bad, err := json.Marshal(Compare("go.mod", []byte{}, nil))
	if err != nil || string(bad) != `{"changes":[],"partial":true,"total":0}` {
		t.Fatalf("invalid input summary = %s (%v)", bad, err)
	}
}

func manifestWith(count int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"dependencies":{`)
	for i := count - 1; i >= 0; i-- {
		fmt.Fprintf(&b, `"tool%04d":"1.0.0"`, i)
		if i > 0 {
			b.WriteByte(',')
		}
	}
	b.WriteString("}}")
	return b.Bytes()
}

func TestBoundsAndStableOrdering(t *testing.T) {
	input := manifestWith(MaxChanges + 2)
	copyOfInput := bytes.Clone(input)
	actual := Compare("package.json", nil, input)
	if len(actual.Changes) != MaxChanges || actual.Total != MaxChanges+2 || !actual.Partial {
		t.Fatalf("wrong bounds: %+v", actual)
	}
	for i, d := range actual.Changes {
		if d.Package != fmt.Sprintf("tool%04d", i) {
			t.Fatalf("unstable order at %d, got %+v", i, d)
		}
	}
	for range 30 {
		next := Compare("package.json", nil, input)
		if !slices.Equal(next.Changes, actual.Changes) || !bytes.Equal(input, copyOfInput) {
			t.Fatal("non-deterministic result or modified input")
		}
	}
	if exact := Compare("package.json", nil, manifestWith(MaxChanges)); exact.Partial || exact.Total != MaxChanges {
		t.Fatalf("unexpected clipping at limit: %+v", exact)
	}
	if many := Compare("package.json", nil, manifestWith(maxRecords)); !many.Partial || many.Total != maxRecords {
		t.Fatalf("expected the declared record cap to be inclusive: %+v", many)
	}
	check(t, Compare("package.json", nil, manifestWith(maxRecords+1)), true)
	padding := strings.Repeat(" ", MaxInputBytes-2)
	check(t, Compare("package.json", nil, []byte("{}"+padding)), false)
	check(t, Compare("package.json", nil, []byte("{} "+padding)), true)
	check(t, Compare("package.json", []byte("{} "+padding), input), true)
}

func TestMalformedJSONDiscardsBothSides(t *testing.T) {
	good := []byte(`{"dependencies":{"left":"1.0.0"}}`)
	for _, invalid := range []string{
		`{`, `[{}]`, `null`, `true`, `{}{}`, `{} .`, `{"unknown":[}`, `{"unknown":[12]`,
		`{"dependencies":`, `{"dependencies":[]}`, `{"dependencies":null}`, `{"dependencies":{"tool":42}}`,
		`{"dependencies":{"left":"2.0.0","left":"1.0.0"}}`,
		`{"dependencies":{"left":"2.0.0","\u006ceft":"1.0.0"}}`,
		`{"dependencies":{"left":"2.0.0"},"dependencies":{}}`,
		`{"unused":[{"x":1,"x":null}],"dependencies":{}}`,
		`{"unknown":"\ud800"}`, `{"\udfff":0}`, "{\"\xff\":0}",
		`{"unused":` + strings.Repeat("[", 33) + strings.Repeat("]", 33) + "}",
		`{"unused":[` + strings.Repeat("0,", 100000) + "1]}",
		`{"` + strings.Repeat("x", 2049) + `":false}`,
		`{"unused":"` + strings.Repeat("a", 65537) + `"}`,
	} {
		check(t, Compare("package.json", good, []byte(invalid)), true)
		check(t, Compare("package.json", []byte(invalid), good), true)
	}
}

func BenchmarkManifestCompare(b *testing.B) {
	for _, n := range []int{24, 1000, maxRecords} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			before := manifestWith(n)
			after := bytes.ReplaceAll(before, []byte("1.0.0"), []byte("1.0.1"))
			b.ReportAllocs()
			b.SetBytes(int64(len(before) + len(after)))
			for b.Loop() {
				if out := Compare("package.json", before, after); out.Total != n {
					b.Fatalf("got %d rows, want %d", out.Total, n)
				}
			}
		})
	}
}
