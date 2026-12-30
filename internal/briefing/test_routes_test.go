package briefing

import (
	"reflect"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestReferencesPreferChangedFunctionInConnectedFile(t *testing.T) {
	t.Parallel()
	padding := strings.Repeat("// unchanged setup\n", 800)
	dir := newCheckout(t, map[string]string{
		"cost.go":          "package shop\n//line other.go:99\nfunc (c cart) Amount() int {\n" + padding + "return 42\n}\n",
		"a.go":             "package shop\nfunc (d draft) Amount() int {return 0}\n",
		"a_test.go":        "package shop\nfunc TestAmount(){check(draft{}.Amount())}\n",
		"shipping.go":      "package shop\n// example: cart{}.Amount()\n" + padding + "func ship(c cart){save(c.Amount())}\n",
		"shipping_test.go": "package shop\n// cart{}.Amount()\n" + padding + "func TestPrice(){check(cart{}.Amount())}\n",
	})
	lib, err := OpenLibrary(t.Context(), string(dir), dir.commit(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	focus := Focus{
		Patch:      changes.Diff{Files: []changes.File{{Path: "cost.go", Lines: [][2]int{{804, 804}}}}, Context: "+804|return 42\n"},
		Links:      func(from, to string) bool { return to == "cost.go" && strings.HasPrefix(from, "shipping") },
		TestRoutes: [][]string{{"shipping_test.go", "cost.go"}},
	}
	result, err := lib.Related(t.Context(), focus, 4096)
	if err != nil || len(result.Context) > 4096 || !strings.Contains(result.Context, "save(c.Amount())") || !strings.Contains(result.Context, "check(cart{}.Amount())") {
		t.Fatalf("missed linked call in a long function %v %v", err, result.Spans)
	}
	if len(result.Spans) < 3 || result.Spans[1].Path != "shipping.go" || result.Spans[2].Path != "shipping_test.go" {
		t.Fatal("unrelated name displaced the caller", result.Spans)
	}
}

func TestConnectedTestsGiveDifferentEditsRoom(t *testing.T) {
	t.Parallel()
	dir := newCheckout(t, map[string]string{
		"a.ts": "const first=1\n", "b.ts": "const second=1\n", "c.ts": "const third=2\n",
		"a.test.ts": "check(first)\n", "together.test.ts": "check(total)\n", "c.test.ts": "check(last)\n",
		"editing.test.ts": "check(total)\n", "outside.test.ts": "check(other)\n",
		"AGENTS.md": "Read these guidelines\n",
	})
	lib, err := OpenLibrary(t.Context(), string(dir), dir.commit(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := Focus{Changed: []string{"a.ts", "b.ts", "c.ts", "editing.test.ts"}, TestRoutes: [][]string{
		{"a.test.ts", "a.ts"}, {"together.test.ts", "a.ts"}, {"together.test.ts", "b.ts"}, {"c.test.ts", "c.ts"},
		{"editing.test.ts", "a.ts"}, {"editing.test.ts", "b.ts"}, {"editing.test.ts", "c.ts"},
		nil, {"outside.test.ts"}, {"outside.test.ts", "missing.ts", "c.ts"}, {"outside.test.ts", "AGENTS.md", "a.ts"}, {"outside.test.ts", "a.test.ts"},
	}}
	for _, p := range f.Changed[:3] {
		f.Patch.Files = append(f.Patch.Files, changes.File{Path: p, Lines: [][2]int{{1, 1}}})
	}
	got, err := lib.Related(t.Context(), f, 8192)
	if err != nil {
		t.Fatal(err)
	}
	var tests []string
	for _, s := range got.Spans {
		if s.Kind == "test" {
			tests = append(tests, s.Path)
		}
	}
	if !reflect.DeepEqual(tests, []string{"together.test.ts", "c.test.ts", "a.test.ts", "editing.test.ts"}) {
		t.Fatal("picked an invalid path or missed an edit", tests)
	}
	repeat, err := lib.Related(t.Context(), f, 8192)
	if err != nil || !reflect.DeepEqual(got, repeat) {
		t.Fatal("unstable selection", err)
	}
}

func TestCallerSelectionCoversDifferentNamesBeforeRepeats(t *testing.T) {
	t.Parallel()
	list := []candidate{{score: 8, calls: 1}, {score: 7, calls: 1}, {score: 6, calls: 3}, {score: 5, calls: 1 << (maxSymbols - 1)}, {score: 4, calls: 3}}
	distinctCalls(list)
	for i, want := range []int{6, 5, 8, 7, 4} {
		if list[i].score != want {
			t.Fatal("lost original order on a tie", i)
		}
	}
}

func TestLinkedTestCanBorrowRoomForOneLongLine(t *testing.T) {
	t.Parallel()
	line := "assert.equal(cost, '" + strings.Repeat("x", 1900) + "')"
	dir := newCheckout(t, map[string]string{
		"price.ts":  "export const cost=5\n",
		"a.test.ts": line + "\n",
		"b.test.ts": "check(alternative)\n",
	})
	lib, err := OpenLibrary(t.Context(), string(dir), dir.commit(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := Focus{
		Patch:      changes.Diff{Files: []changes.File{{Path: "price.ts", Lines: [][2]int{{1, 1}}}}},
		TestRoutes: [][]string{{"a.test.ts", "price.ts"}, {"b.test.ts", "price.ts"}},
	}
	full, err := lib.Related(t.Context(), f, MaxBytes)
	if err != nil || full.Limited || len(full.Spans) != 3 || !strings.Contains(full.Context, line) {
		t.Fatal("lost whole line", err, full.Spans)
	}
	small, err := lib.Related(t.Context(), f, 1300)
	if err != nil || !small.Limited || len(small.Context) > 1300 || strings.Contains(small.Context, "assert.equal") || !strings.Contains(small.Context, "alternative") {
		t.Fatal("split a line or lost the fallback", err, small.Spans)
	}
}
