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

func TestReviewRecoversSmallEditsInLargeFiles(t *testing.T) {
	r := fixture(t)
	padding := strings.Repeat("// a normal comment about the ordering of items\n", 60000)
	if len(padding) <= maxBlob {
		t.Fatal("fixture under the ordinary limit")
	}
	many := strings.Repeat("a\n", 210000)
	r.put(t, "large.ts", padding+"select(old);\n")
	r.put(t, "short.ts", many+"select(old);\n")
	r.put(t, "readonly.js", padding+"remove();\nkeep();\n")
	r.put(t, "image.bin", padding+"\x00a")
	base := r.commit(t)
	r.put(t, "large.ts", padding+"select(current);\n")
	r.put(t, "short.ts", many+"select(current);\n")
	r.put(t, "readonly.js", padding+"keep();\n")
	r.put(t, "image.bin", padding+"\x00b")
	head := r.commit(t)
	legacy := r.read(t, base, head)
	if legacy.InventoryComplete || !legacy.Partial {
		t.Fatal("aggregate reader changed")
	}
	var observed int
	d, err := ReadReviewEdits(t.Context(), string(r), base, head, func(at Position, s string, replacement [2]int) {
		if s != "select(old);" || at.Line != replacement[0] || replacement[0] != replacement[1] {
			t.Fatal("wrong edit coordinates")
		}
		observed++
	})
	if err != nil || !d.InventoryComplete || !d.Partial || d.BinaryFiles != 1 || len(d.Pieces) != 3 || observed != 2 {
		t.Fatal("lost large edit or read a binary", err)
	}
	for _, check := range []struct {
		path string
		line int
		want string
	}{
		{"large.ts", 60001, "select(current);"}, {"short.ts", 210001, "select(current);"}, {"readonly.js", 60001, "keep();"},
	} {
		if q, ok := d.Quote(check.path, check.line); !ok || q != check.want {
			t.Fatal("lost an exact quote", check.path)
		}
		if _, ok := d.Quote(check.path, check.line-1); ok {
			t.Fatal("expanded permissions to an unchanged line")
		}
	}
	if !strings.Contains(d.Context, "+60001|select(current);") || !strings.Contains(d.Context, "+210001|select(current);") || strings.Contains(d.Context, "\x00") {
		t.Fatal("large edit missing from rendered evidence")
	}
}

func TestRecoveryAccountingReservesWholeChanges(t *testing.T) {
	h := []hunk{{old: 0, new: 0, removed: 1, added: 1}}
	b := editBudget{evidence: 4, rows: 2}
	if b.keep([]string{"old"}, []string{"a"}, h) || b.evidence != 4 || b.rows != 2 {
		t.Fatal("a rejected edit consumed evidence")
	}
	if !b.keep([]string{"x"}, []string{"a"}, h) || b.evidence != 0 || b.rows != 0 {
		t.Fatal("wrong charge")
	}
	b = editBudget{evidence: 10, rows: 1}
	if b.keep([]string{"x"}, []string{"a"}, []hunk{{removed: 1}}) {
		t.Fatal("deletion anchor was free")
	}
	b = newEditBudget()
	no := fileInput{omission: "size"}
	c := change{old: "old", new: "new", oldMode: "100644", newMode: "100644"}
	if got, err := b.recover(git{}, c, map[string]int{"old": maxEditedBlob + 1, "new": 1}, no); err != nil || got.omission != "size" {
		t.Fatal("unbounded expansion")
	}
}
