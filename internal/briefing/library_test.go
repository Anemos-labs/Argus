package briefing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLibraryPinnedScreenedTree(t *testing.T) {
	t.Parallel()
	d := newCheckout(t, map[string]string{
		"app/Price.ts":            "export function estimatePrice() { return 17 }\n",
		"tests/basket.test.ts":    "assert(estimatePrice() === 17)\n",
		"docs/basket.md":          "The smallest price is 17.",
		"app/styles.css":          ".price { display: block }",
		"app/large.go":            strings.Repeat("// pricing rules\n", 2400),
		"app/huge.go":             strings.Repeat("Z", maxLibraryBlob+1),
		"app/unsafe.go":           strings.Repeat("// pricing rules\n", 2400) + "// contact@example.invalid\n",
		"docs/hidden.md":          "allowed start\n\x00hidden",
		"docs/keys.md":            "Never include this",
		"docs/.local/extra.md":    "Local data",
		"cases/one/head/extra.ts": "example",
		"vendor/extra.ts":         "vendored",
		"testdata/extra.js":       "synthetic",
		"assets/price.png":        "image",
	})
	if err := os.Symlink("app/Price.ts", filepath.Join(string(d), "link.ts")); err != nil {
		t.Fatal(err)
	}
	head := d.commit(t)
	d.put(t, "app/Price.ts", "different working copy")
	newer := d.commit(t)
	d.git(t, "replace", head, newer)
	d.put(t, "extra.ts", "not tracked")
	l, err := OpenLibrary(t.Context(), string(d), head, []string{"link.ts", "docs/keys.md", "cases/one/head/extra.ts", "app/Price.ts", "app/Price.ts"},
		func(name string) bool { return strings.HasPrefix(name, "cases/") })
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"app/Price.ts", "app/large.go", "app/styles.css", "docs/basket.md", "tests/basket.test.ts"}
	if len(want) != l.Len() || !l.Limited() {
		t.Fatalf("unexpected library %v", l)
	}
	for i, name := range want {
		if l.files[i].name != name || !l.Contains(name) {
			t.Fatal("missing source or scope changed")
		}
	}
	if !strings.Contains(string(l.byPath[want[0]].data), "return 17") {
		t.Fatal("source did not come from selected HEAD")
	}
	data, err := json.Marshal(l)
	if err != nil || string(data) != "{}" || strings.Contains(fmt.Sprintf("%#v %v", l, l), "Price") {
		t.Fatal("library content escaped into metadata")
	}
}

func TestLibraryRejectsUnverifiedObjects(t *testing.T) {
	t.Parallel()
	d := newCheckout(t, map[string]string{"app.go": "package app\n"})
	head := d.commit(t)
	for _, id := range []string{"HEAD", "", head[:10], d.git(t, "rev-parse", head+":app.go"), strings.Repeat("a", 40)} {
		if l, err := OpenLibrary(t.Context(), string(d), id, nil, nil); err == nil || l != nil {
			t.Fatal("invalid commit accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if l, err := OpenLibrary(ctx, string(d), head, nil, nil); !errors.Is(err, context.Canceled) || l != nil {
		t.Fatal("canceled operation returned a library")
	}
}
