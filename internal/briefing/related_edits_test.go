package briefing

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestSharedLineIsCodeFromTheEditedRange(t *testing.T) {
	const source = "import {Price} from './price'\n" +
		"// Price(quantity)\n" +
		"let fallback = true\n" +
		"const old = Price(1)\n" +
		"const unchanged = Price(2)\n" +
		"const total = Price(3)\n" +
		"}\n"
	edit := changes.File{Evidence: true, Lines: [][2]int{{1, 4}, {6, 7}}, DeletionAnchors: []int{4}}
	weights := map[string]int{"Price": 10}
	data := []byte(source)
	offset, _ := editedLine(data, edit, weights)
	if offset != lineOffset(data, 6) {
		t.Errorf("missed actual changed call at line 6, got offset %d", offset)
	}
	edit.Lines = [][2]int{{1, 2}, {4, 4}, {7, 7}}
	if offset, _ := editedLine(data, edit, weights); offset != -1 {
		t.Error("offered a comment, import, deletion anchor, unchanged row or closing brace")
	}
}

func TestSharedEditsRequireBothScreenedFilesAndCurrentLink(t *testing.T) {
	t.Parallel()
	files := map[string]string{"lib.js": "export function Price() {}\n", "cart.js": "Price()\n", "REVIEW.md": "Review\n"}
	l := lookupLibrary(files)
	assigned := map[string]bool{"lib.js": true}
	line := func(p string) changes.File {
		return changes.File{Path: p, Evidence: true, Lines: [][2]int{{1, 1}}}
	}
	focus := Focus{Changed: []string{"lib.js", "cart.js", "REVIEW.md", "hidden.js"}, Links: func(a, b string) bool { return false }}
	focus.RelatedEdits = []RelatedEdit{{"lib.js", line("cart.js")}}
	check := func(want int) {
		t.Helper()
		got, err := l.relatedChanges(t.Context(), focus, assigned, nil)
		if err != nil || len(got) != want {
			t.Fatalf("got %d linked edits, wanted %d, err %v", len(got), want, err)
		}
	}
	check(0)
	focus.Links = func(a, b string) bool { return a == "cart.js" && b == "lib.js" }
	focus.RelatedEdits = slices.Concat(focus.RelatedEdits, focus.RelatedEdits)
	check(1)
	focus.Links = func(a, b string) bool { return true }
	focus.RelatedEdits = []RelatedEdit{{"lib.js", line("hidden.js")}, {"lib.js", line("REVIEW.md")}, {"other.js", line("cart.js")}, {"lib.js", line("lib.js")}}
	check(0)
	focus.RelatedEdits = []RelatedEdit{{"lib.js", line("cart.js")}}
	focus.Changed = []string{"lib.js"}
	check(0)
	focus.Changed = append(focus.Changed, "cart.js")
	delete(l.byPath, "lib.js")
	check(0)
}

func TestSharedEditsRespectBudgetAndLeaveTests(t *testing.T) {
	t.Parallel()
	lib := changes.File{Path: "lib.ts", Evidence: true, Lines: [][2]int{{1, 1}}}
	files := map[string]string{"lib.ts": "export function OrderTotal() {return 4}\n", "lib.test.ts": "expect(OrderTotal()).toBe(4)\n"}
	f := Focus{Patch: changes.Diff{Files: []changes.File{lib}}, Changed: []string{lib.Path},
		Links: func(a, b string) bool { return b == lib.Path }}
	for i := range 16 {
		p := fmt.Sprintf("screen%02d.ts", i)
		files[p] = "const text = '€'\n" + strings.Repeat("// more code\n", 150) + "const n = OrderTotal()\n"
		f.Changed = append(f.Changed, p)
		f.RelatedEdits = append(f.RelatedEdits, RelatedEdit{lib.Path, changes.File{Path: p, Evidence: true, Lines: [][2]int{{1, 152}}}})
	}
	l := lookupLibrary(files)
	for _, limit := range []int{128, 768, 4096, MaxBytes} {
		s, err := l.Related(t.Context(), f, limit)
		if err != nil || len(s.Context) > limit || len(s.Spans) > maxOutputFiles {
			t.Fatal("invalid selection", err)
		}
		shared, size := 0, 0
		used := map[string]bool{}
		for row := range strings.Lines(s.Context) {
			var v struct {
				Span
				Text string
			}
			if json.Unmarshal([]byte(row), &v) != nil || used[v.Path] {
				t.Fatal("split or repeated record", v.Path)
			}
			used[v.Path] = true
			if v.RelatedTo != "" {
				shared++
				size += len(row)
				if v.RelatedTo != lib.Path || v.ChangedLine != 152 || v.Start > 152 || v.End != 152 || !strings.HasSuffix(v.Text, "const n = OrderTotal()\n") {
					t.Error("wrong range", v.Span)
				}
			}
		}
		if shared > 6 || size > limit/4 || limit == MaxBytes && (shared != 6 || !used["lib.test.ts"]) {
			t.Error("shared edits displaced other context", limit, shared, size)
		}
	}
	f.Patch.OmitExcerpts = true
	if s, err := l.Related(t.Context(), f, MaxBytes); err != nil || s.Context != "" || len(s.Spans) > 0 {
		t.Fatal("a reduced assignment received excerpts")
	}
}
