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
