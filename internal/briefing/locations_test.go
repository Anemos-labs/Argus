package briefing

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestSuggestionsFindUnseenCallersAndTests(t *testing.T) {
	t.Parallel()
	const changed = "prices.go"
	files := map[string]string{changed: "package shop\nfunc EstimatePrice() int { return 42 }\n"}
	prefix := strings.Repeat("// Other code above this use.\n", 110)
	focus := Focus{Patch: changes.Diff{Context: "+2|func EstimatePrice() int { return 42 }\n",
		Files: []changes.File{{Path: changed, Lines: [][2]int{{2, 2}}}}}, Changed: []string{changed, "app/price.go"}}
	focus.Links = func(from, to string) bool { return to == changed && from != to }
	for i := range 24 {
		name := fmt.Sprintf("app/use%02d.go", i)
		if i%2 == 1 {
			name = fmt.Sprintf("app/cart%02d_test.go", i)
		}
		files[name] = prefix + fmt.Sprintf("value%d := shop.EstimatePrice()\n", i) + prefix
		focus.Neighbors = append(focus.Neighbors, name)
	}
	files["app/price.go"] = "use := shop.EstimatePrice()\n"
	files["docs/notes.md"] = "About EstimatePrice\n"
	files["app/other.go"] = strings.Repeat("z", 4000) + "; shop.EstimatePrice()\n"
	lib := lookupLibrary(files)
	all, err := lib.Related(t.Context(), focus, MaxBytes)
	if err != nil || !all.Limited || len(all.Spans) < 4 {
		t.Fatal("expected a crowded assignment", err)
	}
	prior := all.Spans
	options := all.Suggestions(prior, 8192)
	if len(options) != MaxSuggestions {
		t.Fatalf("offered %d locations", len(options))
	}
	seen := make(map[string]bool)
	var callers, tests int
	for _, option := range options {
		if option.Line != 111 || includes(prior, option.Path, "", option.Line) || seen[option.Path] ||
			slices.Contains(focus.Changed, option.Path) || !slices.Contains(focus.Neighbors, option.Path) {
			t.Fatal("offered a repeated, invalid or unrelated location", option)
		}
		seen[option.Path] = true
		switch option.Kind {
		case "caller":
			callers++
		case "test":
			tests++
		default:
			t.Fatal("wrong location type", option)
		}
	}
	if callers == 0 || tests == 0 {
		t.Fatal("one type crowded out the other")
	}
	scope := LookupScope{Prior: prior, Bytes: 8192, Nearby: focus.Neighbors}
	for i := 0; i < len(options); i += MaxLookups {
		var exact []Lookup
		for _, o := range options[i : i+MaxLookups] {
			exact = append(exact, o.Lookup())
		}
		got, n, err := lib.Resolve(t.Context(), exact, scope)
		if err != nil || n.Matched != MaxLookups || len(got.Context) > scope.Bytes {
			t.Fatal("missed a suggested location", n, err)
		}
		for _, q := range exact {
			if !includes(got.Spans, q.Path, "", q.Line) {
				t.Fatal("missed call", q)
			}
		}
	}
	byName, _, err := lib.Resolve(t.Context(), []Lookup{{Symbol: "EstimatePrice"}}, scope)
	if err != nil || len(byName.Spans) != 2 {
		t.Fatal("unexpected symbol baseline", err)
	}
	t.Logf("%d automatic excerpts, %d additional locations for one name, %d exact choices (%d callers and %d tests) available in batches of %d", len(prior), len(byName.Spans), len(options), callers, tests, MaxLookups)
	later := append(slices.Clone(prior), Span{Path: options[0].Path, Start: 1, End: 200, Revision: "earlier"})
	if !slices.Equal(options, all.Suggestions(later, 8192)) || len(all.Suggestions(prior, 90)) != 0 ||
		len(all.Suggestions(make([]Span, maxOutputFiles), 8192)) != 0 {
		t.Fatal("previous versions or insufficient space changed the choices")
	}
	if raw, err := json.Marshal(all); err != nil || strings.Contains(string(raw), "app/") || strings.Contains(fmt.Sprintf("%#v", all), "app/") {
		t.Fatal("related selection must remain transient")
	}
}

func TestSuggestionsRespectTheScreenedRevision(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"shop.go":       "func CartTotal() int { return 25 }\n",
		"usage.go":      "package checkout\nvar total = CartTotal()\n",
		"ignored.go":    "var value = CartTotal()\n",
		"AGENTS.md":     "Use CartTotal.\n",
		"empty.go":      "",
		"tests/keys.go": "var price = CartTotal()\n",
		"another.go":    "var copy = CartTotal()\n",
	}
	d := newCheckout(t, files)
	head := d.commit(t)
	d.put(t, "usage.go", "var other = 22\n")
	d.put(t, "late.go", "var total = CartTotal()\n")
	d.commit(t)
	lib, err := OpenLibrary(t.Context(), string(d), head, nil, func(s string) bool { return s == "ignored.go" })
	if err != nil {
		t.Fatal(err)
	}
	focus := Focus{Patch: changes.Diff{Files: []changes.File{{Path: "shop.go", Lines: [][2]int{{1, 1}}}}},
		Neighbors: []string{"ignored.go", "empty.go", "usage.go", "late.go", "tests/keys.go", "AGENTS.md"}}
	selection, err := lib.Related(t.Context(), focus, MaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	offered := selection.Suggestions(nil, 4096)
	if len(offered) != 1 || offered[0].Path != "usage.go" || offered[0].Line != 2 || len(selection.Suggestions(selection.Spans, 4096)) != 0 {
		t.Fatal("expected only the screened current neighbor", offered)
	}
	focus.Patch.OmitExcerpts = true
	if empty, err := lib.Related(t.Context(), focus, MaxBytes); err != nil || len(empty.Suggestions(nil, 4096)) != 0 {
		t.Fatal("locations escaped a disabled assignment")
	}
}

func TestSuggestionsReachEachGroupAfterPriorSelections(t *testing.T) {
	s := RelatedSelection{}
	var prior []Span
	for i := range 2 * MaxSuggestions {
		name := fmt.Sprintf("cart%d.go", i)
		src := location{f: &file{name: name, data: []byte("go checkout()\n")}, kind: "source"}
		s.source = append(s.source, candidate{location: src, linked: true})
		test := location{f: &file{name: fmt.Sprintf("cart%d_test.go", i), data: []byte("go checkout()\n")}, kind: "test"}
		s.tests = append(s.tests, candidate{location: test, linked: true})
		if i < MaxSuggestions {
			prior = append(prior, Span{Path: test.f.name, Start: 1, End: 1})
		}
	}
	options := s.Suggestions(prior, 8192)
	if len(options) != MaxSuggestions || options[0].Kind != "source" || options[1].Kind != "test" {
		t.Fatal("already supplied tests crowded out the remaining tests")
	}
}

func TestLocationsPreferUsesAfterHeaders(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"price.ts": "export function CartTotal(){return 25}\n",
		"checkout.ts": "// CartTotal() is called at checkout.\nimport {CartTotal} from './price';\n" +
			strings.Repeat("// elsewhere\n", 160) + "const amount = CartTotal();\n",
		"rules.ts":        "import {CartTotal} from './price';\n",
		"billing.test.ts": "// CartTotal()\n# CartTotal()\n/* CartTotal() */\nassert(CartTotal()===25)\n",
		"package.go":      "package price\n",
	}
	lib := lookupLibrary(files)
	focus := Focus{Patch: changes.Diff{Files: []changes.File{{Path: "price.ts", Lines: [][2]int{{1, 1}}}}},
		Neighbors: []string{"checkout.ts", "rules.ts", "billing.test.ts", "package.go"}}
	p, err := lib.Related(t.Context(), focus, MaxBytes)
	if err != nil || !strings.Contains(p.Context, "const amount = CartTotal()") {
		t.Fatal("automatic excerpt stayed at the header")
	}
	options := p.Suggestions(nil, 8192)
	if len(options) != 2 || options[0].Path != "checkout.ts" || options[0].Line != 163 ||
		options[1].Path != "billing.test.ts" || options[1].Line != 4 {
		t.Fatal("unhelpful anchors", options)
	}
}

func BenchmarkSuggestLocations(b *testing.B) {
	const n = 12000
	body := []byte(strings.Repeat("// other lines\n", 320) + "var value = CalculatePrice()\n")
	s := RelatedSelection{}
	var prior []Span
	for i := range n {
		file := &file{name: fmt.Sprintf("p/cart%05d.go", i), data: body}
		p := candidate{location: location{f: file, offset: len(body) - 4, kind: "source"}, linked: true}
		s.source = append(s.source, p)
		if i < 12 {
			prior = append(prior, Span{Path: file.name, Start: 300, End: 321})
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(s.Suggestions(prior, 8192)) != MaxSuggestions {
			b.Fatal("lost locations")
		}
	}
}
