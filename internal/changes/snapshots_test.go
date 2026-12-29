package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func manifest(name string) bool {
	switch path.Base(name) {
	case "package.json", "package-lock.json", "go.mod", "go.sum":
		return true
	}
	return false
}

func (r repo) nested(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(string(r), path.Dir(name)), 0700); err != nil {
		t.Fatal(err)
	}
	r.put(t, name, contents)
}

func (r repo) snapshots(t *testing.T, base, head string, wantPartial bool) []Snapshot {
	t.Helper()
	ss, partial, err := Snapshots(t.Context(), string(r), base, head, manifest)
	if err != nil || partial != wantPartial {
		t.Fatalf("snapshots: %v, partial=%v want %v", err, partial, wantPartial)
	}
	n := 0
	for _, s := range ss {
		if !manifest(s.Path) || len(s.Before) > maxSnapshotBlob || len(s.After) > maxSnapshotBlob ||
			!text(s.Before) || !text(s.After) || s.Before == nil && s.After == nil {
			t.Fatalf("invalid snapshot %q", s.Path)
		}
		n += len(s.Before) + len(s.After)
	}
	if n > maxSnapshotBytes {
		t.Fatalf("%d bytes for %d paths", n, len(ss))
	}
	return ss
}

func TestSnapshotsPinnedCommitsRenamesModesAndEmptyFiles(t *testing.T) {
	r := fixture(t)
	const before = "{\"version\":\"1.0.0\"}\r\n"
	const after = "{\"version\":\"2.0.0\",\"name\":\"café\"}"
	const mod = "module example.invalid/demo\n"
	const lock = "{\"lockfileVersion\":3}\n"
	r.put(t, "package.json", before)
	r.put(t, "go.mod", mod)
	r.put(t, "go.sum", "")
	r.nested(t, "old/package-lock.json", lock)
	base := r.commit(t)
	r.put(t, "package.json", "intermediate")
	r.commit(t)
	r.git(t, "rm", "-q", "go.sum")
	r.git(t, "mv", "old/package-lock.json", "package-lock.json")
	if err := os.Chmod(filepath.Join(string(r), "go.mod"), 0700); err != nil {
		t.Fatal(err)
	}
	r.put(t, "package.json", after)
	r.nested(t, "nested/go.sum", "")
	r.put(t, "unrelated", "ignored\x00binary")
	head := r.commit(t)
	r.put(t, "package.json", "later")
	later := r.commit(t)
	r.git(t, "replace", head, later)
	r.put(t, "package.json", "dirty")
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	got := r.snapshots(t, strings.ToUpper(base), strings.ToUpper(head), false)
	want := []Snapshot{
		{Path: "go.mod", Before: []byte(mod), After: []byte(mod)},
		{Path: "go.sum", Before: []byte{}},
		{Path: "nested/go.sum", After: []byte{}},
		{Path: "old/package-lock.json", Before: []byte(lock)},
		{Path: "package-lock.json", After: []byte(lock)},
		{Path: "package.json", Before: []byte(before), After: []byte(after)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("incorrect immutable snapshots: %v", got)
	}
	got[0].Before[0] = '!'
	got[3].Before[0] = '!'
	if string(got[0].After) != mod || string(got[4].After) != lock {
		t.Fatal("repeated blobs share mutable storage")
	}
	meta, err := json.Marshal(got)
	if err != nil || strings.Contains(string(meta), "Before") || strings.Contains(string(meta), "After") ||
		strings.Contains(fmt.Sprintf("%v %#v", got, got), "café") {
		t.Fatal("snapshot body reached serialized or formatted output")
	}
	if ss := r.snapshots(t, base, base, false); len(ss) != 0 {
		t.Fatal("identity diff returned snapshots")
	}
}

func TestSnapshotsOmitUnsupportedAndInvalidPairs(t *testing.T) {
	r := fixture(t)
	r.put(t, "go.sum", "invalid\xff")
	r.put(t, "go.mod", "old\n")
	base := r.commit(t)
	r.put(t, "go.sum", "fixed\n")
	r.put(t, "go.mod", "binary\x00content")
	r.put(t, "package.json", "{}\n")
	if err := os.Symlink("package.json", filepath.Join(string(r), "package-lock.json")); err != nil {
		t.Fatal(err)
	}
	head := r.commit(t)
	got := r.snapshots(t, base, head, true)
	if len(got) != 1 || got[0].Path != "package.json" || string(got[0].After) != "{}\n" {
		t.Fatal("unsupported, binary or invalid entries affected the complete pair")
	}
	for _, name := range []string{"go.sum", "go.mod", "package-lock.json"} {
		ss, partial, err := Snapshots(t.Context(), string(r), base, head, func(p string) bool { return p == name })
		if err != nil || !partial || len(ss) != 0 {
			t.Fatalf("missing partial coverage for %s", name)
		}
	}
	got, partial, err := Snapshots(t.Context(), string(r), base, head, func(p string) bool { return p == "package.json" })
	if err != nil || partial || len(got) != 1 {
		t.Fatal("unselected unsupported files affected coverage")
	}
	r.nested(t, "bad\nname/package.json", "{}")
	bad := r.commit(t)
	if ss := r.snapshots(t, head, bad, true); len(ss) != 0 {
		t.Fatal("accepted an invalid Git path")
	}
}

func TestSnapshotsIncludeAllMatchingPaths(t *testing.T) {
	r := fixture(t)
	r.put(t, "start", "base")
	base := r.commit(t)
	for i := range 530 {
		r.put(t, fmt.Sprintf("a-%03d", i), "ignored")
	}
	const count = 64
	for i := range count {
		r.nested(t, fmt.Sprintf("p-%02d/go.mod", i), "module example.invalid/demo\n")
	}
	full := r.commit(t)
	got := r.snapshots(t, base, full, false)
	if len(got) != count || got[0].Path != "p-00/go.mod" || got[count-1].Path != "p-63/go.mod" {
		t.Fatal("missing matching paths after many unrelated changes")
	}
	r.nested(t, "z/go.mod", "another")
	more := r.snapshots(t, base, r.commit(t), false)
	if len(more) != count+1 || !reflect.DeepEqual(more[:count], got) || string(more[count].After) != "another" {
		t.Fatal("a late manifest was omitted despite fitting the byte budget")
	}
}

func TestSnapshotsLimitBothSidesAndRepeatedBlobs(t *testing.T) {
	r := fixture(t)
	one := strings.Repeat("A", maxSnapshotBlob)
	two := strings.Repeat("B", maxSnapshotBlob)
	r.nested(t, "a/go.mod", strings.Repeat("X", maxSnapshotBlob))
	r.nested(t, "b/go.mod", one)
	base := r.commit(t)
	r.nested(t, "b/go.mod", two)
	r.nested(t, "c/go.mod", two)
	r.nested(t, "d/go.mod", two)
	full := r.commit(t)
	got := r.snapshots(t, base, full, false)
	if len(got) != 3 || string(got[0].Before) != one || string(got[0].After) != two || string(got[2].After) != two {
		t.Fatal("boundary-sized blobs were abbreviated")
	}
	r.nested(t, "e/go.mod", "x")
	if more := r.snapshots(t, base, r.commit(t), true); !reflect.DeepEqual(more, got) {
		t.Fatal("aggregate limit failed to count both sides and repeated IDs")
	}
	r.nested(t, "a/go.mod", one+"x")
	oversize := r.commit(t)
	if more := r.snapshots(t, base, oversize, true); !reflect.DeepEqual(more, got) {
		t.Fatal("oversized file consumed the budget of a complete pair")
	}
	if ss := r.snapshots(t, full, oversize, true); len(ss) != 1 || ss[0].Path != "e/go.mod" {
		t.Fatal("oversized side was treated as absent")
	}
}

func TestSnapshotsRejectInvalidRequests(t *testing.T) {
	r := fixture(t)
	r.put(t, "go.mod", "module example.invalid/demo\n")
	sha := r.commit(t)
	for _, bad := range []string{"HEAD", sha[:10], strings.Repeat("0", 40), r.git(t, "rev-parse", "HEAD:go.mod")} {
		if ss, _, err := Snapshots(t.Context(), string(r), sha, bad, manifest); err == nil || len(ss) != 0 {
			t.Fatal("unverified revision returned evidence")
		}
	}
	if _, _, err := Snapshots(t.Context(), string(r), sha, sha, nil); err == nil {
		t.Fatal("missing selector")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Snapshots(ctx, string(r), sha, sha, manifest); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation error: %v", err)
	}
	r.put(t, "go.sum", "updated\n")
	r.put(t, "package.json", "{}\n")
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	ss, _, err := Snapshots(ctx, string(r), sha, r.commit(t), func(string) bool {
		calls++
		cancel()
		return true
	})
	if !errors.Is(err, context.Canceled) || len(ss) != 0 || calls != 1 {
		t.Fatalf("processing continued after cancellation: calls=%d err=%v", calls, err)
	}
}
