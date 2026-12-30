package changes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFollowShiftsOnlyUniqueSurvivingLines(t *testing.T) {
	r := fixture(t)
	original := map[string]string{
		"insert.go":     "first\n\tround(amount)\nend\n",
		"remove.go":     "temporary\nfirst\nround(amount)\nend\n",
		"replaced.go":   "before\nround(amount)\nend\n",
		"dup-old.go":    "first\nround(amount)\nother\nround(amount)\nend\n",
		"dup-new.go":    "first\nround(amount)\nend\n",
		"same.go":       "first\nround(amount)\nend\n",
		"gone.go":       "first\nround(amount)\nend\n",
		"moved.go":      "first\nround(amount)\nend\n",
		"crlf.go":       "first\r\nround(amount)\r\nend\r\n",
		"unrelated.bin": "\x00",
	}
	for name, text := range original {
		r.put(t, name, text)
	}
	base := r.commit(t)
	r.git(t, "rm", "-q", "gone.go")
	r.git(t, "mv", "moved.go", "renamed.go")
	r.put(t, "insert.go", "banner\n"+original["insert.go"])
	r.put(t, "remove.go", strings.TrimPrefix(original["remove.go"], "temporary\n"))
	r.put(t, "replaced.go", "one\ntwo\nround( amount )\nend\n")
	r.put(t, "dup-old.go", "banner\nfirst\nround(amount)\nother\nend\n")
	r.put(t, "dup-new.go", "banner\n"+original["dup-new.go"]+"round(amount)\n")
	r.put(t, "crlf.go", "banner\r\n"+original["crlf.go"])
	r.put(t, "unrelated.bin", "\x00\x01")
	now := r.commit(t)
	r.put(t, "insert.go", "working copy\n")
	points := []Position{{"remove.go", 3}, {"insert.go", 20}, {"dup-old.go", 4}}
	for name := range original {
		if name != "unrelated.bin" && name != "remove.go" {
			points = append(points, Position{name, 2})
		}
	}
	want := map[string]int{"insert.go": 3, "remove.go": 2, "crlf.go": 3}
	err := FollowShifts(t.Context(), string(r), base, now, points, func(was, moved Position, line string) {
		if was.Path != moved.Path || want[was.Path] != moved.Line || strings.TrimSpace(line) != "round(amount)" {
			t.Fatalf("incorrect line %v -> %v", was, moved)
		}
		delete(want, was.Path)
	})
	if err != nil || len(want) > 0 {
		t.Fatalf("missed %v, error %v", want, err)
	}
}

func TestFollowShiftsNeedsBoundedLocalAncestry(t *testing.T) {
	r := fixture(t)
	r.put(t, "file.ts", "return floor(amount)\n")
	root := r.commit(t)
	r.put(t, "file.ts", "left\nreturn floor(amount)\n")
	left := r.commit(t)
	r.git(t, "checkout", "-q", "--detach", root)
	r.put(t, "file.ts", "right\nheader\nreturn floor(amount)\n")
	right := r.commit(t)
	point := []Position{{"file.ts", 2}}
	reject := func(Position, Position, string) { t.Error("accepted an unrelated or incomplete line") }
	if err := FollowShifts(t.Context(), string(r), left, right, point, reject); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][]Position{nil, {{"../file.ts", 2}}, {{"file.ts", 0}}, make([]Position, 101)} {
		if err := FollowShifts(t.Context(), string(r), root, right, p, reject); err == nil {
			t.Fatal("invalid locations")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := FollowShifts(ctx, string(r), root, right, point, reject); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := FollowShifts(t.Context(), string(r), strings.Repeat("a", 40), right, point, reject); err == nil {
		t.Fatal("missing commit")
	}
	r.put(t, "file.ts", strings.Repeat("a", maxSnapshotBlob+1))
	big := r.commit(t)
	if err := FollowShifts(t.Context(), string(r), right, big, point, reject); err == nil {
		t.Fatal("oversized file")
	}
	r.git(t, "rm", "-q", "file.ts")
	if err := os.Symlink("moved.ts", filepath.Join(string(r), "file.ts")); err != nil {
		t.Fatal(err)
	}
	if err := FollowShifts(t.Context(), string(r), right, r.commit(t), point, reject); err == nil {
		t.Fatal("symlink")
	}
}
