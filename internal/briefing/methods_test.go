package briefing

import (
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestTraceMethodThroughCallerIntoTest(t *testing.T) {
	t.Parallel()
	padding := strings.Repeat("// unchanged setup\n", 600)
	// No identifier on the changed line. Each consumer has a namesake
	// definition and a commented example above the real use.
	dir := newCheckout(t, map[string]string{
		"fee.ts": "export class Rates {\n  calculateFee<T>(v: T) {\n    const rounding = 'down';\n    return 42;\n  }\n}\n",
		"service.ts": "class Other {\n  calculateFee() { return 0; }\n}\n// rates.calculateFee()\n" + padding +
			"export class Orders {\n  async invoiceTotal(account: string) {\n    return rates.calculateFee<string>(account);\n  }\n}\n",
		"cart.test.ts": "// orders.invoiceTotal()\n" + padding + "it('totals', async () => { expect(await orders.invoiceTotal('A')).toBe(42); });\n",
		"z.ts":         "class Discount {\n  calculateFee() { return 5; }\n}\n",
	})
	l, err := OpenLibrary(t.Context(), string(dir), dir.commit(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	focus := Focus{Patch: changes.Diff{Files: []changes.File{{Path: "fee.ts", Lines: [][2]int{{4, 4}}}}, Context: "+4|    return 42;\n"},
		Links: func(from, to string) bool {
			return from == "service.ts" && to == "fee.ts" || from == "cart.test.ts" && to == "service.ts"
		},
		TestRoutes: [][]string{{"cart.test.ts", "service.ts", "fee.ts"}}}
	result, err := l.Related(t.Context(), focus, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if !includes(result.Spans, "service.ts", "", 607) || !includes(result.Spans, "cart.test.ts", "", 602) || includes(result.Spans, "service.ts", "", 2) || len(result.Context) > 4096 {
		t.Fatal("lost real uses", result.Spans)
	}
	for _, tc := range []struct {
		find, path string
		line       int
	}{{"definition", "fee.ts", 2}, {"uses", "service.ts", 607}} {
		sel, c, err := l.Resolve(t.Context(), []Lookup{{Symbol: "calculateFee", Find: tc.find}}, LookupScope{Bytes: 1536, Nearby: []string{"service.ts", "fee.ts"}})
		if err != nil || c.Matched != 1 || len(sel.Spans) == 0 || sel.Spans[0].Path != tc.path || sel.Spans[0].Start > tc.line || sel.Spans[0].End < tc.line {
			t.Fatalf("%s lost %s:%d, spans %v (%v)", tc.find, tc.path, tc.line, sel.Spans, err)
		}
	}
}

func TestMethodSearchAndEnclosingDeclarationAgree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ ext, sig string }{
		{"java", "@Override public synchronized Map<Key, List<Item>> calculateFee(Cart order) {"},
		{"cs", "private static async Task<(int tax, Money subtotal)> calculateFee<T>(T item) {"},
		{"cs", "internal (int, int) calculateFee() {"},
		{"cs", "public override decimal? calculateFee(int count) => count;"},
		{"hpp", "inline Result<int> Cart::calculateFee (int count) {"},
		{"cpp", "static unsigned long calculateFee() {"},
		{"kt", "internal suspend fun <T> List<T>.calculateFee() {"},
		{"rs", "pub(crate) async fn calculateFee<T>(value: T) {"},
		{"rb", "def self.calculateFee(order)"},
		{"js", "async calculateFee(order, format = '($)') {"},
		{"tsx", "  private readonly calculateFee = async (order: Order): Promise<Money> => {"},
		{"ts", "protected calculateFee<T>(\n  state: 'normal' | 'draft',\n  get: (key:T) => Money,\n): Money {"},
		{"mjs", "calculateFee = item => {"},
	} {
		lang := languageGroup("file." + tc.ext)
		data := []byte(tc.sig + "\n    const helper = 1;\n    return 42;\n")
		pos := strings.Index(tc.sig, "calculateFee")
		score, ok := lookupScore(lang, data, pos, 1)
		if !ok || score < syntaxWeight*4 {
			t.Errorf("missing declaration for %q", tc.sig)
		}
		near := declarationNear(lang, data, strings.Index(string(data), "return 42"))
		if near != "calculateFee" {
			t.Errorf("%q selected %q", tc.sig, near)
		}
	}
}

func TestMethodSearchKeepsUsesAndRejectsIncompleteHeaders(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		"return calculateFee(order);", "throw calculateFee();", "new calculateFee()",
		"await calculateFee();", "else calculateFee();", "yield calculateFee();",
		"return await calculateFee()", "co_return calculateFee();", "const x = cart.calculateFee<string>(item);",
		"std::move(calculateFee(count));", "call(calculateFee())", "  calculateFee();",
		"  cart.calculateFee()", "  calculateFee(value => { return value })",
		"  calculateFee({ callback: () => {} })", "  calculateFee(x, 'unclosed) {",
		"calculateFee(\n\x00\n) {", "  calculateFee(item) /* ... */",
		"calculateFee(key: string /* comment */) {", "calculateFee(" + strings.Repeat(" ", 1600) + ") {",
		strings.Repeat(" ", 1100) + "int calculateFee() {}",
	} {
		for _, lang := range []string{".java", ".cs", ".c", ".js", ".kt", ".rs", ".rb"} {
			if _, ok := lookupScore(lang, []byte(s), strings.Index(s, "calculateFee"), 3); ok {
				t.Errorf("%s treated %.72q as a declaration", lang, s)
			}
		}
	}
	for _, c := range []string{"app.calculateFee  (item)", "handler.calculateFee?.(value)", "calculateFee::<T>()", "calculateFee<Result<C>>(value)"} {
		src := "// calculateFee()\n  calculateFee(value) { return value; }\n" + c
		pos, rank := useOffset("app.ts", []byte(src), "calculateFee")
		if rank != 3 || pos != strings.LastIndex(src, "calculateFee") {
			t.Errorf("missed use in %q", c)
		}
	}
	for _, s := range []string{" < x && x > 10", " < item\n> (q)", " < other && (v)", "<T;foo>(x)", "<T\x00>(x)"} {
		if callAfter([]byte(s)) {
			t.Errorf("misranked %q", s)
		}
	}
}

func TestMethodHintsRespectBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ lang, body, expected string }{
		{".py", "def outer(\n    items,\n):\n    def helper():\n        return 1\n    return 2", "outer"},
		{".py", "def outer():\n    def helper():\n        return 2", "helper"},
		{".py", "def retired():\n    return 1\nrun_report()", ""},
		{".js", "function previous() {}\nexport const limit = 2", "limit"},
		{".js", "async apply() {\n    const step = 1;\n    return 2", "apply"},
		{".js", "checkout() {\n\x00\x00\n    return 2", ""},
		{".java", "int ignored() {\n" + strings.Repeat("// padding\n", 500) + "return 1;", ""},
	} {
		if got := declarationNear(tc.lang, []byte(tc.body), len(tc.body)-1); got != tc.expected {
			t.Errorf("%s got %q, want %q", tc.lang, got, tc.expected)
		}
	}
}

func TestSearchUsesLateHunksAndSiblingMethods(t *testing.T) {
	t.Parallel()
	var names []string
	add := func(v string) { names = append(names, v) }
	data := []byte("class Invoice {\n  calculatePrice(x) {\n    return x;\n  }\n  calculateTax(x) {\n    return x * 2;\n  }\n}")
	changedNames(".js", data, [][2]int{{1, 8}}, add)
	if !slices.Equal(names, []string{"Invoice", "calculatePrice", "calculateTax"}) {
		t.Fatal(names)
	}

	names = nil
	src := "class Invoice {\n  initialPrice() {\n"
	var edits [][2]int
	for i := range maxSymbols * 3 {
		edits = append(edits, [2]int{3 + i, 3 + i})
		src += "    value++;\n"
	}
	src += "  }\n  finalPrice() {\n    return value;\n  }\n}\n"
	n := 5 + len(edits)
	edits = append(edits, [2]int{n, n})
	changedNames(".js", []byte(src), edits, add)
	if len(names) != maxSymbols || names[0] != "initialPrice" || names[len(names)-1] != "finalPrice" {
		t.Fatal(names)
	}
}
