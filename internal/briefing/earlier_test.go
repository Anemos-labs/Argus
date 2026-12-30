package briefing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestEarlierSelectsOneContinuousOlderVersion(t *testing.T) {
	t.Parallel()
	d := newCheckout(t, map[string]string{"price.go": "too old\n", "gone.go": "different file\n"})
	d.commit(t)
	d.put(t, "price.go", "const PreviousPrice = 5\n")
	d.put(t, "privatebase.go", "filtered at base\n")
	d.put(t, "address.go", "// contact@example.invalid\n")
	d.put(t, "notassigned.go", "do not use\n")
	if err := os.Remove(filepath.Join(string(d), "gone.go")); err != nil {
		t.Fatal(err)
	}
	d.commit(t)
	for _, name := range []string{"price.go", "address.go", "gone.go", "notassigned.go"} {
		d.put(t, name, "const Price = 10\n")
	}
	d.put(t, "privatebase.go", "// contact@example.invalid\n")
	d.commit(t)
	d.put(t, "unrelated.go", "package other\n")
	base := d.commit(t)
	names := []string{"price.go", "price.go", "gone.go", "address.go", "privatebase.go", "new.go"}
	for _, name := range names {
		d.put(t, name, "const Price = 15\n")
	}
	head := d.commit(t)
	d.put(t, "price.go", "working copy\n")
	newer := d.commit(t)
	lib, err := OpenLibrary(t.Context(), string(d), head, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := lib.Before(t.Context(), string(d), base, names)
	if err != nil || p.Limited() || len(p.files) != 1 || p.files["price.go"] == nil {
		t.Fatalf("unexpected selection %v, %v", p, err)
	}
	patch := changes.Diff{Files: []changes.File{{Path: "price.go", Lines: [][2]int{{1, 1}}}}}
	s := p.Excerpts(patch, nil, 4096)
	if len(s.Spans) != 1 || s.Spans[0].Revision != "before_merge_base" || !strings.Contains(s.Context, "PreviousPrice = 5") ||
		strings.Contains(s.Context, "working copy") || strings.Contains(s.Context, "too old") {
		t.Fatal("wrong source revision")
	}
	if strings.Contains(string(lib.byPath["price.go"].data), "PreviousPrice") {
		t.Fatal("history entered search")
	}
	patch.OmitExcerpts = true
	if p.Excerpts(patch, nil, 4096).Context != "" {
		t.Fatal("restored withheld source")
	}
	if x, err := lib.Before(t.Context(), string(d), newer, names); err == nil || x != nil {
		t.Fatal("used commit outside approved ancestry")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if x, err := lib.Before(ctx, string(d), base, names); !errors.Is(err, context.Canceled) || x != nil {
		t.Fatal("ignored cancellation")
	}
}

func TestEarlierBudgetsAndPartialSelection(t *testing.T) {
	t.Parallel()
	d := newCheckout(t, nil)
	var names []string
	var patch changes.Diff
	for i := range maxEarlierFiles + 1 {
		name := fmt.Sprintf("src/price%d.go", i)
		names = append(names, name)
		patch.Files = append(patch.Files, changes.File{Path: name, Lines: [][2]int{{1, 1}}})
		d.put(t, name, "const Previous = 7\n")
	}
	d.commit(t)
	for _, name := range names {
		d.put(t, name, "const Current = 8\n")
	}
	base := d.commit(t)
	for _, name := range names {
		d.put(t, name, "const Changed = 9\n")
	}
	head := d.commit(t)
	lib, err := OpenLibrary(t.Context(), string(d), head, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := lib.Before(t.Context(), string(d), base, names)
	if err != nil || !p.Limited() || len(p.files) != maxEarlierFiles || p.files[names[maxEarlierFiles]] != nil {
		t.Fatalf("file cap did not hold, %v %v", p, err)
	}
	selection := p.Excerpts(patch, nil, 512)
	if len(selection.Context) > 512 || len(selection.Spans) == 0 || !selection.Limited {
		t.Fatalf("missing partial result, %v", selection)
	}
	if x := p.Excerpts(patch, nil, 1); x.Context != "" || !x.Limited || len(x.Spans) > 0 {
		t.Fatal("a partial line was selected")
	}
}
