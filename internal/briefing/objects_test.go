package briefing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestSearchAcrossCacheAndLargeBlobs(t *testing.T) {
	t.Parallel()
	padding := strings.Repeat("// adjacent account rendering\n", 19000)
	const call = "export function PayInvoice(n) {return InvoiceTotal(n)}"
	const path = "z/consumer.ts"
	d := newCheckout(t, map[string]string{
		"a.ts":                    "export function InvoiceTotal(n) { return n * 2 }\n",
		path:                      padding + call + "\n",
		"z/test/consumer.spec.ts": "expect(PayInvoice(2)).toBe(4);\n",
		"extra.ts":                "InvoiceTotalLimit()\n",
		"data.ts":                 padding + call + "\n// user@example.invalid\n",
		"hidden.ts":               padding + call + "\n",
		"blocked-copy.ts":         padding + call + "\n// user@example.invalid\n",
		"other/copy.ts":           "InvoiceTotalLimit()\n",
		"docs/article.md":         "Invoice totals include rounding.\n",
		"AGENTS.md":               "# Reviews\nCheck rounding rules.\n",
	})
	head := d.commit(t)
	open := func(limit int) *Library {
		l, err := openLibrary(t.Context(), string(d), head, []string{"a.ts"}, func(name string) bool { return name == "hidden.ts" }, nil, limit, maxLibraryBytes)
		if err != nil || l.Limited() || l.Len() != 7 || l.Contains("hidden.ts") || l.Contains("data.ts") || l.Contains("blocked-copy.ts") {
			t.Fatal("wrong index", l, err)
		}
		return l
	}
	all, one, none := open(50), open(1), open(0)
	if all.OnDemand() != 0 || one.OnDemand() != 6 || none.OnDemand() != 7 || one.byPath[path].data != nil {
		t.Fatal("the resident cache is no longer bounded")
	}
	// A changed working tree, a newer commit and a replace ref must
	// never change what the provider sees, even on a later lookup.
	old := d.git(t, "rev-parse", head+":"+path)
	d.put(t, path, "different working copy")
	newer := d.commit(t)
	d.git(t, "replace", old, d.git(t, "rev-parse", newer+":"+path))
	d.put(t, path, "uncommitted working tree")
	p := changes.Diff{Context: "+1|export function InvoiceTotal(n) { return n * 2 }\n", Files: []changes.File{{Path: "a.ts", Lines: [][2]int{{1, 1}}}}}
	focus := Focus{Patch: p, Neighbors: []string{path}, Links: func(from, to string) bool { return from == path && to == "a.ts" },
		TestRoutes: [][]string{{"z/test/consumer.spec.ts", path, "a.ts"}}}
	type result struct {
		lookups, related Selection
		counts           LookupCounts
		suggestions      []Suggestion
	}
	check := func(l *Library) (result, error) {
		var r result
		s, n, err := l.Resolve(t.Context(), []Lookup{{Symbol: "InvoiceTotal"}, {Symbol: "PayInvoice"}, {Path: path, Line: 19001}, {Path: "hidden.ts", Line: 19001}}, LookupScope{Bytes: 8192})
		if err != nil {
			return r, err
		}
		if n.Matched != 2 || n.Included != 1 || n.Unavailable != 1 || !strings.Contains(s.Context, call) ||
			!strings.Contains(s.Context, "PayInvoice(2)") || !includes(s.Spans, path, "", 19001) ||
			strings.Contains(s.Context, "working") || strings.Contains(s.Context, "example.invalid") {
			return r, fmt.Errorf("missing code or wrong source: %v %v", n, s.Spans)
		}
		r.lookups, r.counts = s, n
		a, err := l.Related(t.Context(), focus, 8192)
		if err != nil {
			return r, err
		}
		if !strings.Contains(a.Context, call) || !strings.Contains(a.Context, "PayInvoice(2)") || !strings.Contains(a.Context, "rounding rules") || !includes(a.Spans, path, "", 19001) {
			return r, fmt.Errorf("missing chain or guide %v", a.Spans)
		}
		r.related, r.suggestions = a.Selection, a.Suggestions(nil, 2048)
		return r, nil
	}
	want, err := check(all)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, lib := range []*Library{one, one, none} {
		wg.Go(func() {
			if got, err := check(lib); err != nil || !reflect.DeepEqual(got, want) {
				t.Error("cache changed ranked result", err, got.lookups.Spans, want.lookups.Spans)
			}
		})
	}
	wg.Wait()
	for _, f := range none.files {
		if f.data != nil {
			t.Fatal("shared library retained source")
		}
	}
	if b, _ := json.Marshal(none); string(b) != "{}" {
		t.Fatal("metadata serialized")
	}
}

func TestOnDemandSourceIsOptionalButNeverReplacedByLocalFiles(t *testing.T) {
	d := newCheckout(t, map[string]string{"a.go": "func ResolveAccount() {}\n"})
	head := d.commit(t)
	l, err := openLibrary(t.Context(), string(d), head, nil, nil, nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(string(d), ".git"), filepath.Join(string(d), "unused")); err != nil {
		t.Fatal(err)
	}
	for _, q := range []Lookup{{Symbol: "ResolveAccount"}, {Path: "a.go", Line: 1}} {
		if s, _, err := l.Resolve(t.Context(), []Lookup{q}, LookupScope{Bytes: 2048}); err == nil || s.Context != "" {
			t.Fatal("fell back to the working tree")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := l.scan(ctx, func(*file) bool { return true }, func(int, *file, []byte) { t.Fatal("canceled read") }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTrigramFilterCanOnlyDiscardImpossibilities(t *testing.T) {
	data := []byte("CachedValue() Étape 確定 async def Read_1234(iter):\nTestInvoiceTotal()")
	for _, budget := range []int{0, 8, 4096} {
		pages := pageFilter(data, budget)
		for i := range data {
			for j := i + 1; j <= len(data); j++ {
				if !possible(pages, string(data[i:j])) {
					t.Fatalf("lost substring at %d..%d", i, j)
				}
			}
		}
		if len(pages)*8 > budget || !possible(pages, "invoice") {
			t.Fatal("bad memory cap or topic lookup")
		}
	}
	if possible(pageFilter(data, 4096), "ForeignImplementation") {
		t.Fatal("selective index expected")
	}
}

func TestRetainedLocationPreservesAbsoluteNumbersAndRows(t *testing.T) {
	input := bytes.Repeat([]byte("// π — line with unicode and tabs\t\n"), 850)
	for i := 0; i < len(input); i += 227 {
		f := &file{name: "source.ts", size: len(input), data: input}
		loc := location{kind: "source", f: f, offset: i, relatedTo: "other.ts"}
		copy := loc
		copy.retain(input)
		for _, budget := range []int{512, 2048, maxExcerpt} {
			want, raw := loc.window(budget)
			got, preview := copy.window(budget)
			if got != want || !bytes.Equal(raw, preview) || loc.line() != copy.line() {
				t.Fatalf("page at %d changed coordinates or text: %v %v", i, want, got)
			}
		}
	}
	for _, off := range []int{0, 5, maxExcerpt*3 - 1} {
		b := bytes.Repeat([]byte("q"), maxExcerpt*3)
		p := location{f: &file{name: "wide.go", size: len(b)}, offset: off}
		p.retain(b)
		if _, row := p.window(maxExcerpt); len(row) != 0 {
			t.Fatal("partial row")
		}
	}
}

func TestReviewLanguageAndManifestScope(t *testing.T) {
	for _, name := range []string{"api/model.proto", "service/queries.graphql", "templates/view.jinja2", "routes.cshtml", "package.json", "go.mod",
		"Cargo.toml", "pyproject.toml", "Makefile", "Dockerfile", "api/openapi.yaml", ".github/workflows/ci.yml", "config.schema.json", "schema.prisma", "scenario.feature",
		"build.gradle", "module/build.gradle.kts", "library/args.phpt", "api/OpenAPI/users.yml",
		"openapi/paths/list.yaml", "swagger/types/account.yml", "users.openapi.json", "v2.swagger.yaml"} {
		if !SourceCandidate(name) || safePath(name) {
			t.Errorf("expected live context only: %s", name)
		}
	}
	for _, name := range []string{"fixtures/msg.proto", "logs/msg.proto", "data.json", "local.yml", "container.env", "package-lock.json", "settings.toml",
		".github/workflows/.hidden.yml", ".github/workflows/../other.yml", ".github/workflows/credentials.yml", "local.csv", "generated/msg.proto", "vendor/mod/Makefile",
		"build/build.gradle", "secrets/build.gradle.kts", ".cache/build.gradle.kts",
		"not-openapi/users.yaml", "openapi/data.json", "openapi/pnpm-lock.yaml",
		"openapi/package-lock.json", "openapi/secrets/local.yml", "fixtures/test.phpt"} {
		if SourceCandidate(name) {
			t.Errorf("unexpected candidate: %s", name)
		}
	}
	if category("args.phpt", false) != "test" || languageGroup("args.phpt") != languageGroup("args.php") {
		t.Fatal("missed a PHP test outside the tests directory")
	}
}
