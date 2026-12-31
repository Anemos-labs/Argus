package changes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewKeepsCompleteInputsOnly(t *testing.T) {
	r := fixture(t)
	r.put(t, "before", "initial")
	base := r.commit(t)
	r.put(t, "archive.md", strings.Repeat("x", maxBlob+1))
	r.put(t, "long.txt", strings.Repeat("\n", maxLines+1))
	r.put(t, "raw.bin", "a\x00b")
	r.put(t, "ready.go", "package example\n")
	if err := os.Symlink("unread-target", filepath.Join(string(r), "link")); err != nil {
		t.Skip(err)
	}
	head := r.commit(t)
	d, err := ReadReview(t.Context(), string(r), base, head)
	if err != nil || !d.Partial || d.InventoryComplete || !d.CanPlanReview() || len(d.Files) != 5 || len(d.Pieces) != 1 || d.BinaryFiles != 1 {
		t.Fatal("known file list and missing bodies confused", err)
	}
	for i, want := range []string{"size", "unsupported", "lines", "binary", ""} {
		f := d.Files[i]
		if f.Omission != want {
			t.Fatalf("%s got %q want %q", f.Path, f.Omission, want)
		}
		if _, ok := d.Quote(f.Path, 1); ok != (want == "") {
			t.Fatal("bad anchor", f.Path)
		}
	}
	if d.Pieces[0].Files[0].Path != "ready.go" || !d.Pieces[0].InventoryComplete || strings.Contains(d.Context, "unread-target") {
		t.Fatal("included unsupported input")
	}
	if r.read(t, base, head).CanPlanReview() {
		t.Fatal("aggregate read authorized a partial change")
	}
	r.put(t, "omitted\npath", "not a valid label")
	blocked, err := ReadReview(t.Context(), string(r), base, r.commit(t))
	if err != nil || blocked.CanPlanReview() || len(blocked.Pieces) != 1 {
		t.Fatal("passed an unlisted change", err)
	}
}

func TestReserveWholeChanges(t *testing.T) {
	inputs := make([]fileInput, 6)
	inputs[3].omission = "unsupported"
	reserveFiles(inputs, []int{9, 4, 4, 1, 2, 0}, 6, "size")
	for i, want := range []string{"size", "", "size", "unsupported", "", ""} {
		if inputs[i].omission != want {
			t.Fatal("unstable byte allocation", i)
		}
	}
	reserveFiles(inputs, []int{1, 4, 0, 1, 3, 1}, 4, "lines")
	for i, want := range []string{"size", "lines", "size", "unsupported", "", ""} {
		if inputs[i].omission != want {
			t.Fatal("lost original gap reason", i)
		}
	}
}
