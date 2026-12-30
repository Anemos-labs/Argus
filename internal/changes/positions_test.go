package changes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestReviewAtTracksOnlyExactBaseLines(t *testing.T) {
	t.Parallel()
	r := fixture(t)
	r.put(t, "cart.go", "keep\nsmall\nremove\nmiddle\nreplace\nend\n")
	r.put(t, "same name.go", "unchanged\nsecond")
	r.put(t, "same-copy.go", "unchanged\nsecond")
	r.put(t, "gone.go", "removed\n")
	r.put(t, "old.go", "moved\n")
	r.put(t, "data.bin", "\x00\n")
	if err := os.Symlink("same name.go", filepath.Join(string(r), "link.go")); err != nil {
		t.Fatal(err)
	}
	base := r.commit(t)
	r.put(t, "cart.go", "keep\ninsert\nsmall\nmiddle\nnew first\nnew second\nend\n")
	r.git(t, "rm", "-q", "gone.go")
	r.git(t, "mv", "old.go", "renamed.go")
	r.put(t, "new.go", "added\n")
	head := r.commit(t)
	points := []Position{
		{"cart.go", 1}, {"cart.go", 2}, {"cart.go", 3}, {"cart.go", 4}, {"cart.go", 5}, {"cart.go", 6},
		{"cart.go", 7}, {"same name.go", 2}, {"same name.go", 3}, {"same-copy.go", 1},
		{"gone.go", 1}, {"old.go", 1}, {"data.bin", 1}, {"new.go", 1}, {"link.go", 1}, {"absent.go", 1}, {"cart.go", 2},
	}
	want := []LineState{
		{"unchanged", 1}, {"shifted", 3}, {"line_removed", 0}, {"unchanged", 4}, {"edited", 0}, {"shifted", 7},
		{"unknown", 0}, {"unchanged", 2}, {"unknown", 0}, {"unchanged", 1},
		{"path_removed", 0}, {"path_removed", 0}, {"unknown", 0}, {"unknown", 0}, {"unknown", 0}, {"unknown", 0}, {"shifted", 3},
	}
	d, got, err := ReadReviewAt(t.Context(), string(r), base, head, points)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("results %v, error %v", got, err)
	}
	plain, err := ReadReview(t.Context(), string(r), base, head)
	if err != nil || !reflect.DeepEqual(plain, d) {
		t.Fatal("tracking changed the PR evidence", err)
	}
}

func TestReviewAtSameRevisionAndValidation(t *testing.T) {
	t.Parallel()
	r := fixture(t)
	r.put(t, "file.go", "one\ntwo\n")
	head := r.commit(t)
	d, got, err := ReadReviewAt(t.Context(), string(r), head, head, []Position{{"file.go", 2}, {"file.go", 3}})
	if err != nil || len(d.Files) != 0 || !slices.Equal(got, []LineState{{"unchanged", 2}, {"unknown", 0}}) {
		t.Fatal(got, err)
	}
	for _, bad := range [][]Position{nil, {{"../a", 1}}, {{"file.go", 0}}, {{"foo\nbar", 1}}, make([]Position, 101)} {
		if _, got, err := ReadReviewAt(t.Context(), string(r), head, head, bad); err == nil || got != nil {
			t.Fatal("accepted invalid selection")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := ReadReviewAt(ctx, string(r), head, head, []Position{{"file.go", 1}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
