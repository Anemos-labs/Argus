package briefing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestExactLookupsUseOnlyScreenedRevision(t *testing.T) {
	t.Parallel()
	d := newCheckout(t, map[string]string{
		"usage.go":         "rate := LocalRate()\n",
		"other.go":         "rate := LocalRateLimit()\n",
		"z/rates.go":       "// LocalRate() sets the local rate.\n" + strings.Repeat("// neighboring rules\n", 600) + "func LocalRate() float64 { return 1.5 }\n",
		"docs/behavior.md": strings.Repeat("unrelated behavior\n", 850) + "Rates are rounded down.\n",
		"excluded.ts":      "doNotInclude(LocalRate())\n",
		"tests/keys.go":    "doNotInclude(LocalRate())\n",
	})
	head := d.commit(t)
	l, err := OpenLibrary(t.Context(), string(d), head, nil, func(name string) bool { return name == "excluded.ts" })
	if err != nil {
		t.Fatal(err)
	}
	d.put(t, "usage.go", "edited working copy")
	prior := []Span{{Path: "z/rates.go", Start: 1, End: 13}}
	queries := []Lookup{{Symbol: "LocalRate"}, {Path: "docs/behavior.md", Line: 851}, {Symbol: "LocalRate"}, {Path: "excluded.ts", Line: 1}}
	s, n, err := l.Resolve(t.Context(), queries, LookupScope{Prior: prior, Bytes: 6000})
	if err != nil || n != (LookupCounts{Matched: 2, Repeated: 1, Unavailable: 1}) || len(s.Spans) != 3 || len(s.Context) > 6000 || s.Spans[0].Path != "z/rates.go" ||
		!strings.Contains(s.Context, "return 1.5") || !strings.Contains(s.Context, "rounded down") ||
		!strings.Contains(s.Context, "rate := LocalRate()") || strings.Contains(s.Context, "doNotInclude") || strings.Contains(s.Context, "LocalRateLimit") {
		t.Fatalf("lookup coverage %v counts %+v error %v", s.Spans, n, err)
	}
	for _, bad := range []Lookup{{}, {Path: "usage.go"}, {Path: "usage.go", Line: 2}, {Path: "../usage.go", Line: 1},
		{Path: "tests/keys.go", Line: 1}, {Path: "usage.go", Symbol: "LocalRate"}, {Symbol: "Rate"},
		{Symbol: "LocalRate()"}, {Symbol: "LocalRate", Line: 1}, {Symbol: strings.Repeat("a", 97)}} {
		if r, k, err := l.Resolve(t.Context(), []Lookup{bad}, LookupScope{Bytes: 1024}); err != nil || r.Context != "" || k != (LookupCounts{Unavailable: 1}) {
			t.Fatal("unexpected lookup match")
		}
	}
	if r, n, err := l.Resolve(t.Context(), append(queries, Lookup{Symbol: "LocalRate"}), LookupScope{Bytes: 6000}); r.Context != "" || n.Matched != 0 || err != nil {
		t.Fatal("oversized request")
	}
	if r, n, err := l.Resolve(t.Context(), queries, LookupScope{Bytes: 50}); r.Context != "" || n.Matched != 0 || err != nil {
		t.Fatal("short record")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, n, err := l.Resolve(ctx, queries, LookupScope{Bytes: 6000}); r.Context != "" || n.Matched != 0 || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled lookup")
	}
}

func lookupLibrary(files map[string]string) *Library {
	l := &Library{byPath: make(map[string]*file)}
	for name, content := range files {
		f := &file{name: name, data: []byte(content)}
		l.files = append(l.files, f)
		l.byPath[name] = f
	}
	return l
}

func TestLookupPairsDefinitionsWithRealUses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, definition, call string }{
		{"src/cart.go", "func (c *Cart) OrderTotal() int { return c.total }", "return cart.OrderTotal()"},
		{"src/cart.py", "def OrderTotal(cart):", "return OrderTotal(cart)"},
		{"src/cart.ts", "export function OrderTotal(cart: Cart) {", "const total = OrderTotal(cart)"},
		{"src/cart.js", "export const OrderTotal = cart => cart.total", "const total = OrderTotal(cart)"},
		{"src/cart.rs", "pub fn OrderTotal(cart: &Cart) -> u64 {", "let total = OrderTotal(cart);"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			separation := strings.Repeat("more detail\n", 100)
			content := "// OrderTotal() at the top of a very long module\n" + separation + tc.call + "\n" + separation + tc.definition + "\n"
			lib := lookupLibrary(map[string]string{tc.path: content, "a.md": "function OrderTotal() {}\n", "api/types.go": "type OrderTotal struct{}\n"})
			query := []Lookup{{Symbol: "OrderTotal"}}
			plan, stats, err := lib.Resolve(t.Context(), query, LookupScope{Bytes: 4096, Nearby: []string{tc.path}})
			if err != nil || stats != (LookupCounts{Matched: 1}) || len(plan.Spans) != 2 ||
				plan.Spans[0].Path != tc.path || plan.Spans[1].Path != tc.path ||
				plan.Spans[0].End < 203 || plan.Spans[1].Start > 102 || plan.Spans[1].End < 102 ||
				strings.Contains(plan.Context, "top of a very long module") {
				t.Fatalf("lost implementation or call %v %v %v", plan.Spans, stats, err)
			}
			again, counts, err := lib.Resolve(t.Context(), query, LookupScope{Bytes: 4096, Prior: plan.Spans[:1], Nearby: []string{tc.path}})
			if err != nil || counts.Matched != 1 || !strings.Contains(again.Context, tc.call) {
				t.Fatalf("definition already served, missing reference %v", again.Spans)
			}
		})
	}
}

func TestLookupUsesLocalLinksBeforeNamesakes(t *testing.T) {
	t.Parallel()
	lib := lookupLibrary(map[string]string{
		"a.go": "func ChargeCart() { unrelated() }\n",
		"b.go": "return service.ChargeCart()\n",
		"c.go": "func ChargeCart() { applyTax() }\n",
		"d.go": "type Cart interface {\n ChargeCart() int\n}\n" + strings.Repeat("\n", 100) + "return checkout.ChargeCart()\n",
	})
	scope := LookupScope{Bytes: 8192, Nearby: []string{"c.go", "d.go", "other.go"}}
	plan, counts, err := lib.Resolve(t.Context(), []Lookup{{Symbol: "ChargeCart"}}, scope)
	if err != nil || counts.Matched != 1 || len(plan.Spans) != 2 || plan.Spans[0].Path != "c.go" ||
		plan.Spans[1].Path != "d.go" || !strings.Contains(plan.Context, "checkout.ChargeCart()") {
		t.Fatalf("lost local definition or caller %v", plan.Spans)
	}
}

// If this assignment already includes the definition, follow the caller
// and nearby test before opening a second package with the same name.
func TestLookupFollowsVisibleDefinition(t *testing.T) {
	t.Parallel()
	lib := lookupLibrary(map[string]string{
		"analytics/totals.go": "func ItemTotal() int { return impressions }\n",
		"shop/prices.go":      "func ItemTotal() int { return price * units }\n",
		"shop/cart.go":        "return prices.ItemTotal()\n",
		"shop/cart_test.go":   "if prices.ItemTotal() != 80 { t.Fail() }\n",
	})
	q := []Lookup{{Symbol: "ItemTotal"}}
	nearby := []string{"shop/prices.go", "shop/cart.go", "shop/cart_test.go"}
	for _, rev := range []string{"", "earlier"} {
		scope := LookupScope{Bytes: 8192, Nearby: nearby, Prior: []Span{{Path: nearby[0], Start: 1, End: 1, Revision: rev}}}
		got, n, err := lib.Resolve(t.Context(), q, scope)
		if err != nil || n.Matched != 1 || len(got.Spans) != 2 || strings.Contains(got.Context, "impressions") {
			t.Fatalf("requested ItemTotal from shop, got %v", got.Spans)
		}
		if rev == "" && (got.Spans[0].Path != nearby[1] || got.Spans[1].Path != nearby[2]) ||
			rev != "" && (got.Spans[0].Path != nearby[0] || got.Spans[1].Path != nearby[1]) {
			t.Fatal("lost current definition or uses", got.Spans)
		}
	}
}

func TestLookupDeclarationPositions(t *testing.T) {
	for _, line := range []string{"func (s Shop) PlaceOrder()", "func (s *Store) \tPlaceOrder(order Order)", "export const PlaceOrder = async () => {}", "  class PlaceOrder {}", "pub fn PlaceOrder()", "let PlaceOrder = 8", "func PlaceOrder()"} {
		if _, declared := lookupScore(".go", []byte(line), strings.Index(line, "PlaceOrder"), 3); !declared {
			t.Errorf("lost definition in %q", line)
		}
	}
	for _, line := range []string{"PlaceOrder", "  PlaceOrder", "send(x, PlaceOrder)", "let a = PlaceOrder()", "x := PlaceOrder()", "call( PlaceOrder )"} {
		if _, declared := lookupScore(".go", []byte(line), strings.Index(line, "PlaceOrder"), 1); declared {
			t.Errorf("mistook a use in %q for a definition", line)
		}
	}
}

func TestLookupSharesSpaceForFourQuestions(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	var queries []Lookup
	padding := strings.Repeat(" // A long line showing the rest of the example\n", 120)
	for i := range MaxLookups {
		name := fmt.Sprintf("CustomerTotal%d", i)
		files[name+".go"] = padding + "func " + name + "() int { return 12 }\n" + padding
		files[name+"_test.go"] = padding + "got := " + name + "()\n" + padding
		queries = append(queries, Lookup{Symbol: name})
	}
	lib := lookupLibrary(files)
	for _, budget := range []int{0, 100, 185, 349, 512, 850, 1440, 4096, 8192, MaxBytes, MaxBytes + 4096} {
		plan, count, err := lib.Resolve(t.Context(), queries, LookupScope{Bytes: budget})
		if err != nil || count.Matched+count.Limited != MaxLookups || len(plan.Context) > min(MaxBytes, budget) {
			t.Fatalf("lost request or exceeded %d bytes: %v %v", budget, count, err)
		}
		if budget >= 1440 && count.Matched != 4 || budget >= 8192 && len(plan.Spans) != 8 {
			t.Fatalf("unfair selection %d %v", budget, plan.Spans)
		}
		for i, row := range strings.Split(strings.TrimSuffix(plan.Context, "\n"), "\n") {
			if row == "" {
				continue
			}
			var got struct {
				Span
				Text string
			}
			if json.Unmarshal([]byte(row), &got) != nil || got.Span != plan.Spans[i] || len(row)+1 > maxExcerpt ||
				!strings.Contains(files[got.Path], got.Text) || got.Start > 121 || got.End < 121 {
				t.Fatalf("lost relevant line or split a record %d %v", budget, plan.Spans)
			}
		}
	}
}

func TestLookupAccountsForSharedAndMissingExcerpts(t *testing.T) {
	t.Parallel()
	lib := lookupLibrary(map[string]string{
		"a.go":    "func ComputeTotal() int { return 1 }\nfunc StoreTotal() {}\n",
		"z.go":    "func VerifyTotal() bool { return true }\n",
		"long.go": strings.Repeat("x", 5000) + "\n",
	})
	for _, tc := range []struct {
		name    string
		queries []Lookup
		prior   []Span
		want    LookupCounts
	}{
		{"shared", []Lookup{{Path: "a.go", Line: 1}, {Symbol: "StoreTotal"}, {Path: "a.go", Line: 2}, {Path: "a.go", Line: 1}}, nil, LookupCounts{Matched: 1, Included: 2, Repeated: 1}},
		{"absent", []Lookup{{Path: "none.go", Line: 1}, {Path: "a.go", Line: 3}, {Symbol: "Total"}, {Path: "long.go", Line: 1}}, nil, LookupCounts{Unavailable: 3, Limited: 1}},
		{"earlier", []Lookup{{Symbol: "VerifyTotal"}}, []Span{{Path: "z.go", Start: 1, End: 1, Revision: "earlier"}}, LookupCounts{Matched: 1}},
		{"prior", []Lookup{{Symbol: "ComputeTotal"}, {Symbol: "VerifyTotal"}, {Path: "a.go", Line: 2}}, []Span{{Path: "a.go", Start: 1, End: 2}}, LookupCounts{Included: 2, Matched: 1}},
		{"records", []Lookup{{Symbol: "ComputeTotal"}, {Symbol: "VerifyTotal"}}, make([]Span, maxOutputFiles-1), LookupCounts{Matched: 1, Limited: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, counts, err := lib.Resolve(t.Context(), tc.queries, LookupScope{Bytes: 4096, Prior: tc.prior})
			if err != nil || counts != tc.want || len(got.Spans)+len(tc.prior) > maxOutputFiles || (counts.Limited > 0 && !got.Limited) {
				t.Fatalf("counts %v spans %v err %v", counts, got.Spans, err)
			}
		})
	}
}

func BenchmarkLookupCommonNames(b *testing.B) {
	data := []byte(strings.Repeat("return order.Submit(item, quantity, price)\n", 80))
	lib := &Library{}
	for i := range maxLibraryFiles {
		lib.files = append(lib.files, &file{name: fmt.Sprintf("src/shop%05d.go", i), data: data})
	}
	queries := []Lookup{{Symbol: "Submit"}, {Symbol: "item"}, {Symbol: "quantity"}, {Symbol: "price"}}
	b.ReportAllocs()
	for b.Loop() {
		_, _, err := lib.Resolve(b.Context(), queries, LookupScope{Bytes: 8192})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func TestLookupRanksCallsEvenWithUnrelatedLanguagesAndVariables(t *testing.T) {
	t.Parallel()
	gap := strings.Repeat("// unrelated background\n", 100)
	lib := lookupLibrary(map[string]string{
		"a.ts":       "const values = Object.values(order)\n",
		"b.go":       "func values() int {return 5}\n",
		"c.js":       "Object.values(flag)\n",
		"handler.go": "return values()\n",
		"tools.js":   "export const values = async items => items.map(collect)\n" + gap + "return values(cart)\n",
	})
	for _, tc := range []struct {
		hints            []string
		definition, call string
	}{
		{[]string{"ui/cart.tsx"}, "tools.js", "tools.js"},
		{[]string{"cart.go"}, "b.go", "handler.go"},
		{[]string{"tools.js", "handler.go"}, "tools.js", "handler.go"},
	} {
		selected, counts, err := lib.Resolve(t.Context(), []Lookup{{Symbol: "values"}}, LookupScope{Bytes: 8192, Nearby: tc.hints})
		if err != nil || counts.Matched != 1 || len(selected.Spans) != 2 ||
			selected.Spans[0].Path != tc.definition || selected.Spans[1].Path != tc.call {
			t.Fatalf("unrelated namesake selected %v for %v", selected.Spans, tc.hints)
		}
	}
}

func TestLookupTightBudgetDoesNotSplitLongLines(t *testing.T) {
	t.Parallel()
	longLine := "func MeasureCart() { " + strings.Repeat("x", 3000) + " }\n"
	lib := lookupLibrary(map[string]string{"measure.go": longLine, "checkout.go": "return MeasureCart()\n"})
	selected, counts, err := lib.Resolve(t.Context(), []Lookup{{Symbol: "MeasureCart"}}, LookupScope{Bytes: 4096})
	if err != nil || counts.Matched != 1 || selected.Limited || len(selected.Spans) != 2 || len(selected.Context) > 4096 ||
		!strings.Contains(selected.Context, strings.TrimSpace(longLine)) {
		t.Fatalf("a long definition was lost despite enough room %v %v", counts, selected)
	}
}
