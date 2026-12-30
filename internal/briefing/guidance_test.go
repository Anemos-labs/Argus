package briefing

import (
	"reflect"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestGuidanceUsesEnclosingDirectoriesAndScreenedHead(t *testing.T) {
	t.Parallel()
	repo := newCheckout(t, map[string]string{
		"shop/cart/price.go":        "func EstimatePrice() int { return 42 }\n",
		"shop/cart/REVIEW.md":       strings.Repeat("Build setup\n", 700) + "## Code review\nRound totals only at checkout.\n",
		"shop/cart/AGENTS.md":       "Every purchase is reversible.\n",
		"shop/CLAUDE.md":            "Include discounts in tax calculations.\n",
		"AGENTS.md":                 "Keep currency amounts as integers.\n",
		"shop/cart/GEMINI.md":       "EditedInAnotherPass EstimatePrice\n",
		"shop/REVIEW.md":            "IgnoreThisFixture EstimatePrice\n",
		"shop/AGENTS.md":            "HiddenByScreening EstimatePrice\n" + strings.Repeat("x", 33) + "2\n",
		"shop/carts/AGENTS.md":      "SiblingGuidance EstimatePrice\n",
		"shop/cart/other/REVIEW.md": "ChildGuidance EstimatePrice\n",
		"shop/cart/docs.md":         "EstimatePrice returns whole cents.\n",
	})
	l, err := OpenLibrary(t.Context(), string(repo), repo.commit(t), nil, func(s string) bool { return s == "shop/REVIEW.md" })
	if err != nil {
		t.Fatal(err)
	}
	d := changes.Diff{Context: "+1| func EstimatePrice() int { return 42 }\n", Files: []changes.File{{Path: "shop/cart/price.go", Lines: [][2]int{{1, 1}}}}}
	focus := Focus{Patch: d, Changed: []string{"shop/cart/GEMINI.md"}, Neighbors: []string{"shop/carts/AGENTS.md", "shop/cart/other/REVIEW.md"}}
	s, err := l.Related(t.Context(), focus, MaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, span := range s.Spans {
		if span.Kind == "guidance" {
			order = append(order, span.Path)
		}
	}
	if !reflect.DeepEqual(order, []string{"shop/cart/REVIEW.md", "shop/CLAUDE.md", "AGENTS.md", "shop/cart/AGENTS.md"}) ||
		!strings.Contains(s.Context, "Round totals") || !strings.Contains(s.Context, "whole cents") {
		t.Fatalf("missing guide or unrelated docs displaced: %v", s.Spans)
	}
	for _, phrase := range []string{"EditedInAnotherPass", "IgnoreThisFixture", "HiddenByScreening", "SiblingGuidance", "ChildGuidance"} {
		if strings.Contains(s.Context, phrase) {
			t.Error("out-of-scope guidance", phrase)
		}
	}
	extra, n, err := l.Resolve(t.Context(), []Lookup{{Symbol: "SiblingGuidance"}, {Path: "shop/cart/GEMINI.md", Line: 1}}, LookupScope{Bytes: 8192})
	if err != nil || n != (LookupCounts{Unavailable: 2}) || extra.Context != "" {
		t.Fatal("requested lookup bypassed scope", n, err)
	}
	for _, name := range []string{"../price.go", "shop/.build/price.go", "private/tests.go"} {
		d.Files[0].Path = name
		next, err := l.Related(t.Context(), focus, 8192)
		if err != nil {
			t.Fatal(err)
		}
		for _, span := range next.Spans {
			if span.Kind == "guidance" {
				t.Error("excluded target selected a guide")
			}
		}
	}
}

func TestGuidanceDoesNotCrowdOutCodeOrTests(t *testing.T) {
	t.Parallel()
	repo := newCheckout(t, map[string]string{
		"AGENTS.md":            strings.Repeat("General review information\n", 300),
		"book/GEMINI.md":       "Book scope.\n",
		"cart/CONTRIBUTING.md": "Cart scope.\n",
		"cart/price.go":        "func EstimatePrice() int { return 100 }\n",
		"cart/price_test.go":   "if EstimatePrice() != 100 { t.Fail() }\n",
		"cart/store.go":        "total := EstimatePrice()\n",
		"docs/cart.md":         "EstimatePrice returns cents\n",
	})
	l, err := OpenLibrary(t.Context(), string(repo), repo.commit(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	d := changes.Diff{Context: "+1| func EstimatePrice() int { return 100 }\n", Files: []changes.File{
		{Path: "cart/price.go", Lines: [][2]int{{1, 1}}}, {Path: "book/total.go"}, {Path: "cart/other.go"},
	}}
	s, err := l.Related(t.Context(), Focus{Patch: d}, 2048)
	if err != nil || len(s.Context) > 2048 {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, span := range s.Spans {
		counts[span.Kind]++
	}
	if !reflect.DeepEqual(counts, map[string]int{"source": 1, "changed": 1, "test": 1, "docs": 1, "guidance": 3}) {
		t.Fatalf("missing category or duplicated shared guide: %v", s.Spans)
	}
	d.Files = []changes.File{{Path: "cart/CONTRIBUTING.md", Lines: [][2]int{{1, 1}}}}
	s, err = l.Related(t.Context(), Focus{Patch: d}, 1024)
	if err != nil || len(s.Spans) == 0 || s.Spans[0].Kind != "changed" || strings.Count(s.Context, "Cart scope.") != 1 {
		t.Fatalf("edited guide was not reviewed as a change: %v", s.Spans)
	}
}

func TestGuideOffsetPrioritizesEditedSymbols(t *testing.T) {
	t.Parallel()
	prefix := "## Code review\n" + strings.Repeat("Setup\n", 900)
	f := &file{data: []byte(prefix + "EstimatePrice computes taxes.\n")}
	if pos := guideOffset(f, []symbol{{subject: true, name: "EstimatePrice", weight: 9}}); pos != len(prefix) {
		t.Errorf("offset %d", pos)
	}
}

func TestGuidancePriorityBoundaries(t *testing.T) {
	t.Parallel()
	priority := []string{"z/shop/price.go", "src/price.go"}
	files := []*file{{name: "AGENTS.md"}, {name: "z/CLAUDE.md"}, {name: "z/shop/REVIEW.md"}, {name: "z/sh/REVIEW.md"},
		{name: "src/doc.md"}, {name: "z/shop/checkout/AGENTS.md"}, {name: "src/AGENTS.md"}}
	var selected []string
	prioritizeGuides(priority, files, func(name string) { selected = append(selected, name) })
	if !reflect.DeepEqual(selected, []string{"AGENTS.md", "z/CLAUDE.md", "z/shop/REVIEW.md", "src/AGENTS.md"}) || priority[0] != "z/shop/price.go" {
		t.Fatal("wrong subtree or modified caller order", selected)
	}
}
