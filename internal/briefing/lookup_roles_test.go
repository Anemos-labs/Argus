package briefing

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestLookupSelectsMissingRoles(t *testing.T) {
	files := map[string]string{
		"src/charge.go":    "func ChargeAccount() {}\n",
		"src/command.go":   "svc.ChargeAccount()\n",
		"account_test.go":  "func TestHandler(){ svc.ChargeAccount() }\n",
		"test/command.go":  "func ChargeAccount() {}\n",
		"manual.md":        "# Call ChargeAccount with manual approval.\n",
		"other/app.go":     "// ChargeAccount unused\n",
		"other/nothing.ts": "ChargeAccounts()\n",
		"AGENTS.md":        "ChargeAccount.\n",
	}
	d := newCheckout(t, files)
	h := d.commit(t)
	for _, limit := range []int{0, 128} {
		ctx := t.Context()
		l, err := openLibrary(ctx, string(d), h, nil, nil, nil, limit, maxLibraryBytes)
		if err != nil {
			t.Fatal(err)
		}
		lookups := []Lookup{{Symbol: "ChargeAccount", Find: "definition"}, {Symbol: "ChargeAccount", Find: "uses"}, {Symbol: "ChargeAccount", Find: "tests"}, {Symbol: "ChargeAccount", Find: "docs"}}
		for _, q := range lookups {
			k := "source"
			if q.Find == "tests" {
				k = "test"
			} else if q.Find == "docs" {
				k = "docs"
			}
			sel, s, err := l.Resolve(ctx, []Lookup{q}, LookupScope{Bytes: 8192})
			if err != nil || s.Matched != 1 || len(sel.Spans) == 0 || len(sel.Spans) > 2 || strings.Contains(sel.Context, "unused") || strings.Contains(sel.Context, "AGENTS.md") {
				t.Fatal(q.Find, s, err)
			}
			for _, r := range sel.Spans {
				if r.Kind != k || q.Find == "uses" && r.Path != "src/command.go" || q.Find == "definition" && r.Path != "src/charge.go" {
					t.Fatal(q.Find, r)
				}
			}
		}
		scope := LookupScope{Bytes: 8192, Prior: []Span{{Path: "src/charge.go", Start: 1, End: 1}}}
		sel, s, err := l.Resolve(ctx, lookups, scope)
		if err != nil || s.Matched != 3 || s.Included != 1 || s.Repeated != 0 || len(sel.Spans) != 4 {
			t.Fatal(s, sel.Spans, err)
		}
		for _, q := range []Lookup{{Symbol: "ChargeAccount", Find: "do anything"}, {Path: "src/command.go", Line: 1, Find: "uses"}, {Find: "uses"}} {
			if q.Valid() {
				t.Fatal("invalid selector accepted")
			}
		}
	}
}

func TestPopularChangedDeclarationKeepsCallersWithoutGraphLinks(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"prices.go":      "package shop\nfunc CalculatePrice() int { return 5 }\n",
		"comment.go":     "// CalculatePrice() is used on the server\n",
		"other.go":       "func CalculatePrice() int { return 42 }\n",
		"app.ts":         "cart.CalculatePrice()\n",
		"actual_test.go": "func TestCheck(){ CalculatePrice() }\n",
	}
	for i := range 65 {
		files[fmt.Sprintf("order%d.go", i)] = "// CalculatePrice() estimate\nvar total=CalculatePrice()\n"
	}
	l := lookupLibrary(files)
	focus := Focus{Patch: changes.Diff{Files: []changes.File{{Path: "prices.go", Lines: [][2]int{{2, 2}}}}, Context: "+2|func CalculatePrice() int { return 5 }\n"}}
	matches, err := l.related(t.Context(), focus)
	if err != nil || len(matches["source"]) != 65 || len(matches["test"]) != 1 {
		t.Fatalf("unexpected candidates: %d source, %d tests, %v", len(matches["source"]), len(matches["test"]), err)
	}
	for _, c := range matches["source"] {
		if !strings.HasPrefix(c.f.name, "order") || c.line() != 2 || c.linked || c.calls != 0 {
			t.Fatal("a text match fabricated a graph link or selected unrelated code", c.f.name, c.line())
		}
	}
	focus.Links = func(from, to string) bool { return from == "order50.go" && to == "prices.go" }
	matches, err = l.related(t.Context(), focus)
	if err != nil || len(matches["source"]) == 0 || matches["source"][0].f.name != "order50.go" || !matches["source"][0].linked {
		t.Fatal("a guessed caller displaced the linked one")
	}
}
