package briefing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func pricing(t *testing.T) (*Library, Focus) {
	t.Helper()
	prefix := strings.Repeat("// existing source, unchanged\n", 940)
	files := map[string]string{
		"price.go":            prefix + "func (s Shop) EstimatePrice() int {\n   return 41\n}\n",
		"z/app.go":            prefix + "total := shop.EstimatePrice()\n",
		"z/test/cart_test.go": prefix + "if shop.EstimatePrice() != 41 { t.Fail() }\n",
		"docs/cart.md":        strings.Repeat("Ordering rules\n", 900) + "EstimatePrice returns cents.\n",
		"deleted.ts":          "restorePrice()\n",
		"other.ts":            "aEstimatePrice(); EstimatePrices(); End_EstimatePrice();\n",
	}
	for i := range 90 {
		files[fmt.Sprintf("a/f%d.go", i)] = "package a\n"
	}
	d := newCheckout(t, files)
	head := d.commit(t)
	lib, err := OpenLibrary(t.Context(), string(d), head, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return lib, Focus{Patch: changes.Diff{Context: "-942|   return 40\n+942|   return 41\n", Files: []changes.File{{Path: "price.go", Lines: [][2]int{{942, 942}}}}}}
}

func TestConsumersCoverDifferentEditsBeforeRepeats(t *testing.T) {
	files := []candidate{}
	for _, name := range []string{"similar", "a", "b", "multi", "other", "again"} {
		files = append(files, candidate{location: location{f: &file{name: name}}})
	}
	files[2].calls = 1
	files[5].calls = 3
	edges := map[string][]string{
		"a": {"one"}, "b": {"one"}, "multi": {"one", "two"}, "other": {"three"}, "again": {"two"},
	}
	prioritizeConsumers(files, edges)
	for i, want := range []string{"multi", "other", "again", "b", "similar", "a"} {
		if files[i].f.name != want {
			t.Fatalf("choice %d got %q, want %q", i, files[i].f.name, want)
		}
	}
}

func TestFindCallersTestsAndDocsOutsideMapSample(t *testing.T) {
	t.Parallel()
	l, focus := pricing(t)
	s, err := l.Related(t.Context(), focus, 8192)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"changed": 942, "source": 941, "test": 941, "docs": 901}
	if len(s.Spans) != len(want) || len(s.Context) > 8192 {
		t.Fatalf("selection %v, got %#v", s, s.Spans)
	}
	for line := range strings.Lines(s.Context) {
		var row struct {
			Span
			Text string
		}
		if json.Unmarshal([]byte(line), &row) != nil || !strings.Contains(row.Text, "EstimatePrice") || row.Start < 860 || row.Start > want[row.Kind] || row.End < want[row.Kind] {
			t.Fatalf("missed relevant lines %v", row.Span)
		}
		data := l.byPath[row.Path].data
		start, end := lineOffset(data, row.Start), lineOffset(data, row.End+1)
		if end < 0 {
			end = len(data)
		}
		if row.Text != string(data[start:end]) {
			t.Fatal("range differs from git object")
		}
		delete(want, row.Kind)
	}
	if len(want) != 0 {
		t.Fatalf("missing %v", want)
	}
	again, err := l.Related(t.Context(), focus, 8192)
	if err != nil || !reflect.DeepEqual(s, again) {
		t.Fatal("inconsistent retrieval")
	}
	b, err := json.Marshal(s)
	if err != nil || bytes.Contains(b, []byte("price")) || strings.Contains(fmt.Sprintf("%#v %v", s, s), "EstimatePrice") {
		t.Fatal("source escaped transient context")
	}

	focus.Patch = changes.Diff{Context: "-50|function restorePrice() {}\n", Files: []changes.File{{Path: "old.ts", Deleted: true}}}
	s, err = l.Related(t.Context(), focus, 8192)
	if err != nil || len(s.Spans) != 1 || s.Spans[0].Path != "deleted.ts" {
		t.Fatalf("removed name lookup %v %v", s, err)
	}
	focus.Patch.OmitExcerpts = true
	if s, err = l.Related(t.Context(), focus, 8192); err != nil || s.Context != "" {
		t.Fatal("optional context restored")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = l.Related(ctx, focus, 8192); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}

func TestNumberedExcerptsPreserveOriginalLinesAndLimits(t *testing.T) {
	t.Parallel()
	row := func(e excerptRow) string {
		v, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		return string(v) + "\n"
	}
	first := excerptRow{Span: Span{Kind: "test", Path: "cart_test.go", Start: 99, End: 102}, Text: "a\r\n\n\"<b>\"|2\nβ", Clipped: true}
	history := excerptRow{Span: Span{Kind: "earlier", Path: "cart.go", Start: 2, End: 2, Revision: "prior"}, Text: "unchanged\n"}
	last := excerptRow{Span: Span{Kind: "changed", Path: "cart.go", Start: 21, End: 21, ChangedLine: 21, RelatedTo: "shop.go"}, Text: "test\n"}
	p := Selection{Spans: []Span{first.Span, history.Span, last.Span}, Context: row(first) + row(history) + row(last)}
	a, z := first, last
	a.Text = "99|a\r\n100|\n101|\"<b>\"|2\n102|β"
	z.Text = "21|test\n"
	want := row(a) + row(history) + row(z)
	room := len(want) - len(p.Context)
	for extra := -1; extra <= room+1; extra++ {
		got := p.Numbered(extra)
		if len(got) > len(p.Context)+max(0, extra) || extra <= 0 && got != p.Context || extra >= room && got != want ||
			extra == room-1 && got != row(a)+row(history)+row(last) || extra == 3 && got != row(first)+row(history)+row(z) {
			t.Fatalf("bad numbering with %d extra bytes", extra)
		}
	}
	p.Spans[2].Start++
	if p.Numbered(100) != p.Context {
		t.Error("mislabeled a different excerpt")
	}
}

func TestRelatedSurroundsDistantEditsAndKeepsOtherFiles(t *testing.T) {
	t.Parallel()
	var text strings.Builder
	for i := 1; i <= 290; i++ {
		fmt.Fprintf(&text, "// line %d\n", i)
	}
	tree := newCheckout(t, map[string]string{
		"price.go":         text.String(),
		"tax.go":           "package tax\n",
		"checkout.go":      "total := EstimatePrice()\n",
		"checkout_test.go": "if EstimatePrice() != 0 { t.Fail() }\n",
	})
	l, err := OpenLibrary(t.Context(), string(tree), tree.commit(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A separate import, two nearby edits, a change just outside
	// that window and another change near the end of the file.
	files := []changes.File{
		{Path: "price.go", Lines: [][2]int{{2, 2}, {100, 104}, {122, 122}, {155, 155}, {289, 290}}},
		{Path: "tax.go", Lines: [][2]int{{1, 1}}},
	}
	focus := Focus{Patch: changes.Diff{Files: files, Context: "+100|func EstimatePrice() int {\n"}}
	s, err := l.Related(t.Context(), focus, MaxReviewBytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Spans) == 0 || s.Spans[0].Path != "price.go" || s.Spans[0].Start > 100 || s.Spans[0].End < 122 {
		t.Fatalf("first excerpt missed the main group of edits: %v", s.Spans)
	}
	for _, f := range files {
		for _, r := range f.Lines {
			if !includes(s.Spans, f.Path, "", r[0]) {
				t.Fatalf("missed %s line %d: %v", f.Path, r[0], s.Spans)
			}
		}
	}
	if !includes(s.Spans, "checkout.go", "", 1) || !includes(s.Spans, "checkout_test.go", "", 1) {
		t.Fatalf("missing caller or test: %v", s.Spans)
	}
	data := []byte(text.String())
	shown := map[int]bool{}
	count, other := 0, false
	for line := range strings.Lines(s.Context) {
		var row excerptRow
		if json.Unmarshal([]byte(line), &row) != nil {
			t.Fatal("invalid excerpt")
		}
		if row.Path == "tax.go" {
			other = true
		}
		if row.Path != "price.go" {
			continue
		}
		count++
		if count > 1 && !other {
			t.Fatal("revisited the first file before covering the other edit")
		}
		if start, end := lineOffset(data, row.Start), lineEnd(data, lineOffset(data, row.End)); start < 0 || string(data[start:end]) != row.Text {
			t.Fatal("clipped excerpt no longer matches its source lines")
		}
		for i := row.Start; i <= row.End; i++ {
			if shown[i] {
				t.Errorf("repeated line %d", i)
			}
			shown[i] = true
		}
	}
	if count != 4 {
		t.Fatalf("got %d separate excerpts, want 4", count)
	}
}

func TestWindowPreservesLinesAndAllowance(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"α\nβ\nγ", "α\nβ\nγ\n", "α\r\nβ\r\nγ\r\n", strings.Repeat("<&>😀\\\n", 500), "before\n" + strings.Repeat("x", 4200) + "\nafter"} {
		f := &file{name: "code.md", data: []byte(body)}
		for _, line := range []int{-1, 0, 1, 2, 3, 50, 501} {
			offset := lineOffset(f.data, line)
			p := location{f: f, offset: offset, kind: "docs"}
			for _, budget := range []int{-1, 0, 35, 120, 201, 1200, 4096, 8000} {
				span, row := p.window(budget)
				if len(row) == 0 {
					if offset >= 0 && lineEnd(f.data, offset)-offset < 60 && budget >= 201 {
						t.Fatal("lost available line")
					}
					continue
				}
				if offset < 0 || len(row) > min(maxExcerpt, budget) || span.Start > line || span.End < line || !json.Valid(row) {
					t.Fatalf("invalid window %v for line %d", span, line)
				}
				var text struct{ Text string }
				if json.Unmarshal(row, &text) != nil || !strings.Contains(body, text.Text) || !strings.Contains(text.Text, string(f.data[offset:lineEnd(f.data, offset)])) {
					t.Fatal("line content changed")
				}
			}
		}
	}
}

// Exercise scan latency independently of Git, caching or model latency.
// All input is generated here. No checkout or provider is needed.
func BenchmarkRelated(b *testing.B) {
	const files = 4096
	l := &Library{byPath: make(map[string]*file)}
	line := "func (s Shop) Buy(items []Order) { s.ship(items) }\n"
	for i := range files {
		body := []byte(strings.Repeat(line, (16<<10)/len(line)))
		name := fmt.Sprintf("p/order_%d.go", i)
		if i == files-1 {
			body = append(body, []byte("sum := EstimatePrice()\n")...)
		}
		f := &file{name: name, data: body}
		l.byPath[name] = f
		l.files = append(l.files, f)
	}
	d := changes.Diff{Files: []changes.File{{Path: "catalog.go"}}, Context: "+2|func EstimatePrice(cart Cart, discount Discount) Money {\n+3|  total := shippingCost(regionID) + taxRate(stateID) + priceAfterDiscount(cart.Items,discount)\n+4|  return total.WithCurrency(preferences.Currency)\n"}
	b.ReportAllocs()
	b.SetBytes(int64(len(l.files[0].data) * files))
	for b.Loop() {
		s, err := l.Related(b.Context(), Focus{Patch: d}, 8192)
		if err != nil || !strings.Contains(s.Context, "sum := EstimatePrice()") {
			b.Fatal("last caller missing")
		}
	}
}
