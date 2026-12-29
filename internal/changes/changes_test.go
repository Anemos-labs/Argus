package changes

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type repo string

func fixture(t *testing.T) repo {
	t.Helper()
	r := repo(t.TempDir())
	r.git(t, "init", "-q", "--template=")
	return r
}

func (r repo) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
	cmd.Dir = string(r)
	cmd.Env = []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid", "LC_ALL=C"}
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}

func (r repo) put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(string(r), path), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func (r repo) commit(t *testing.T) string {
	t.Helper()
	r.git(t, "add", "--all")
	r.git(t, "commit", "-qm", "fixture")
	return r.git(t, "rev-parse", "HEAD")
}

func (r repo) read(t *testing.T, base, head string) Diff {
	t.Helper()
	d, err := Read(t.Context(), string(r), base, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Context) > 24_000 || !utf8.ValidString(d.Context) {
		t.Fatal("invalid prompt context")
	}
	return d
}

func assertFile(t *testing.T, d Diff, path string, evidence bool, lines ...[2]int) {
	t.Helper()
	for _, f := range d.Files {
		if f.Path == path {
			if f.Evidence != evidence || !slices.Equal(f.Lines, lines) {
				t.Fatalf("file=%+v want evidence=%v lines=%v", f, evidence, lines)
			}
			return
		}
	}
	t.Fatalf("missing %q in %+v", path, d.Files)
}

func TestSkippedCommitsAndImmutableAnchors(t *testing.T) {
	r := fixture(t)
	r.put(t, "foo", "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n")
	base := r.commit(t)
	r.put(t, "foo", "a\nnew\nc\nd\ne\nf\ng\nh\ni\nj\n")
	r.commit(t)
	r.put(t, "foo", "a\nnew\nextra\nc\nd\ne\nf\ng\nh\ni\n")
	r.put(t, "new file", "first\nsecond")
	head := r.commit(t)
	r.put(t, "foo", "not committed")
	d := r.read(t, base, head)
	if d.Partial || len(d.Files) != 2 {
		t.Fatalf("unexpected coverage: %+v", d)
	}
	assertFile(t, d, "foo", true, [2]int{2, 3}, [2]int{10, 10})
	assertFile(t, d, "new file", true, [2]int{1, 2})
	for line, want := range map[int]string{2: "new", 3: "extra", 10: "i"} {
		if s, ok := d.Quote("foo", line); !ok || s != want {
			t.Fatalf("line %d = %q, %v", line, s, ok)
		}
	}
	for _, line := range []int{-1, 0, 1, 4, 9, 11} {
		if _, ok := d.Quote("foo", line); ok {
			t.Fatalf("unsupported anchor %d", line)
		}
	}
	if !strings.Contains(d.Context, "@@ -1,4 +1,5 @@") || !strings.Contains(d.Context, "+2|new\n+3|extra") {
		t.Fatalf("unexpected context: %s", d.Context)
	}
}

func TestRejectedRevisions(t *testing.T) {
	r := fixture(t)
	r.put(t, "a", "x")
	sha := r.commit(t)
	for _, bad := range []string{"HEAD", "--help", sha[:12], strings.Repeat("0", 40), r.git(t, "rev-parse", "HEAD:a")} {
		if _, err := Read(t.Context(), string(r), sha, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, string(r), sha, sha); err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestRenameModeAndRemoval(t *testing.T) {
	r := fixture(t)
	r.put(t, "old.go", "package a\n// same\n")
	r.put(t, "gone", "removed\n")
	r.put(t, "permissions", "no changes\n")
	r.put(t, "empty", "remove all\n")
	r.put(t, "shrink", "drop\nkeep\ndrop\nnext\nlast\ndrop\n")
	base := r.commit(t)
	r.git(t, "mv", "old.go", "new.go")
	r.git(t, "rm", "-q", "gone")
	if err := os.Chmod(filepath.Join(string(r), "permissions"), 0700); err != nil {
		t.Fatal(err)
	}
	r.put(t, "empty", "")
	r.put(t, "shrink", "keep\nnext\nlast\n")
	head := r.commit(t)
	d := r.read(t, base, head)
	if d.Partial || len(d.Files) != 6 {
		t.Fatalf("bad tree: %+v", d)
	}
	assertFile(t, d, "old.go", false)
	assertFile(t, d, "new.go", false, [2]int{1, 2})
	assertFile(t, d, "permissions", false)
	assertFile(t, d, "gone", false)
	assertFile(t, d, "empty", false)
	assertFile(t, d, "shrink", false, [2]int{1, 3})
	for i, word := range []string{"keep", "next", "last"} {
		if got, ok := d.Quote("shrink", i+1); !ok || got != word {
			t.Fatalf("deletion %d: %q, %t", i+1, got, ok)
		}
	}
	for _, p := range []string{"old.go", "permissions", "gone", "empty"} {
		if _, ok := d.Quote(p, 1); ok {
			t.Fatalf("quoted nonexistent edit in %q", p)
		}
	}
	if !strings.Contains(d.Context, "mode 100644 -> 100755") || !strings.Contains(d.Context, "-1|removed") {
		t.Fatalf("missing summary: %s", d.Context)
	}
}

func TestBinaryInvalidAndUnsupported(t *testing.T) {
	r := fixture(t)
	r.put(t, "valid", "before")
	base := r.commit(t)
	r.put(t, "valid", "after")
	r.put(t, "binary", "one\x00two")
	r.put(t, "invalid", "bad\xffencoding")
	r.put(t, "newline\nname", "hidden")
	r.put(t, "--option", "safe file")
	if err := os.Symlink("valid", filepath.Join(string(r), "link")); err != nil {
		t.Fatal(err)
	}
	head := r.commit(t)
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	t.Setenv("GIT_DIFF_OPTS", "--unified=999")
	d := r.read(t, base, head)
	if !d.Partial || d.InventoryComplete || d.BinaryFiles != 2 || len(d.Files) != 5 {
		t.Fatalf("unexpected coverage: %+v", d)
	}
	for _, p := range []string{"binary", "invalid", "link"} {
		assertFile(t, d, p, false)
		if _, ok := d.Quote(p, 1); ok {
			t.Fatalf("unexpected quote for %q", p)
		}
	}
	assertFile(t, d, "--option", true, [2]int{1, 1})
	assertFile(t, d, "valid", true, [2]int{1, 1})
	if strings.Contains(d.Context, "hidden") || strings.Contains(d.Context, "one\x00two") {
		t.Fatal("unsupported payload in context")
	}
}

func TestPromptClippingPreservesCompleteEvidence(t *testing.T) {
	r := fixture(t)
	r.put(t, "foo", "start\n")
	base := r.commit(t)
	wide := strings.Repeat("語", 300)
	r.put(t, "foo", "start\n"+strings.Repeat(wide+"\n", 70)+"the end\n")
	r.put(t, "bar", "@@ -1,3 +1,4 @@\r\n\r\n-\r\n+\nlast\r")
	r.put(t, "later", "small change after a large file")
	head := r.commit(t)
	d := r.read(t, base, head)
	if d.Partial || !strings.Contains(d.Context, "diff clipped") || strings.Contains(d.Context, "the end") {
		t.Fatalf("unexpected clipping: partial=%v bytes=%d", d.Partial, len(d.Context))
	}
	if !strings.Contains(d.Context, "+1|small change after a large file") {
		t.Fatal("large file crowded out a small subsequent change")
	}
	assertFile(t, d, "foo", true, [2]int{2, 72})
	assertFile(t, d, "bar", true, [2]int{1, 5})
	for i, want := range []string{"@@ -1,3 +1,4 @@", "", "-", "+", "last\r"} {
		if got, ok := d.Quote("bar", i+1); !ok || got != want {
			t.Fatalf("literal line %d: %q, %t", i+1, got, ok)
		}
	}
	if got, ok := d.Quote("foo", 2); !ok || got != wide {
		t.Fatal("truncated quote")
	}
	if got, ok := d.Quote("foo", 72); !ok || got != "the end" {
		t.Fatal("lost quote after clipping")
	}

	// Mutating the public summary cannot add trusted anchors.
	d.Context = ""
	for i := range d.Files {
		d.Files[i].Lines = [][2]int{{1, 99999}}
	}
	if _, ok := d.Quote("foo", 1); ok {
		t.Fatal("unverified line gained an anchor")
	}
	if _, ok := d.Quote("foo", 73); ok {
		t.Fatal("end of file gained an anchor")
	}
}

func TestCoverageLimits(t *testing.T) {
	r := fixture(t)
	r.put(t, "reference", "base")
	base := r.commit(t)
	r.put(t, "too-large", strings.Repeat("x", maxBlob+1))
	r.put(t, "too-many-lines", strings.Repeat("\n", maxLines+1))
	r.put(t, "valid", "small")
	d := r.read(t, base, r.commit(t))
	if !d.Partial || d.InventoryComplete || d.BinaryFiles != 0 {
		t.Fatal("limits were silent or treated as binary source")
	}
	assertFile(t, d, "too-large", false)
	assertFile(t, d, "too-many-lines", false)
	assertFile(t, d, "valid", true, [2]int{1, 1})
}

func TestUnchangedAndLargeInventory(t *testing.T) {
	r := fixture(t)
	r.put(t, "reference", "base")
	base := r.commit(t)
	d := r.read(t, base, base)
	if d.Partial || !d.InventoryComplete || d.Context != "" || len(d.Files) != 0 {
		t.Fatalf("nonempty identity diff: %+v", d)
	}
	const count = 600
	for i := range count {
		r.put(t, fmt.Sprintf("copy-%03d", i), "same")
	}
	head := r.commit(t)
	d = r.read(t, base, head)
	if d.Partial || !d.InventoryComplete || !d.Truncated || len(d.Files) != count || d.Pieces != nil {
		t.Fatalf("inventory: %d, partial=%v", len(d.Files), d.Partial)
	}
	if v, ok := d.Quote(fmt.Sprintf("copy-%03d", count-1), 1); !ok || v != "same" {
		t.Fatal("missing late anchor")
	}
	review, err := ReadReview(t.Context(), string(r), base, head)
	if err != nil || len(review.Pieces) != count || review.Context != d.Context || !review.InventoryComplete {
		t.Fatal("batched reader changed the aggregate or omitted a file")
	}
	for i, part := range review.Pieces {
		name := fmt.Sprintf("copy-%03d", i)
		if len(part.Files) != 1 || part.Files[0].Path != name || !part.InventoryComplete || part.Partial ||
			part.Truncated || len(part.Pieces) != 0 || !strings.Contains(part.Context, "+++ b/"+name+"\n") {
			t.Fatalf("missing or clipped individual piece %d", i)
		}
		if v, ok := part.Quote(name, 1); !ok || v != "same" {
			t.Fatal("piece lost a verified source line")
		}
	}
}

func TestIndependentHunksAndLiteralHeaders(t *testing.T) {
	r := fixture(t)
	r.put(t, "source", "A\nB\nC\nD\nE\nF\nG\nH\nI\nJ\nK\nL\nM\nN\n")
	base := r.commit(t)
	// Added text that looks like patch metadata remains literal source.
	r.put(t, "source", "@@ -999 +999 @@\nA\nB\nC\nD\nE\nF\n--- a/file\n+++ b/file\nH\nI\nJ\nK\nL\nM\nN\nend")
	d := r.read(t, base, r.commit(t))
	assertFile(t, d, "source", true, [2]int{1, 1}, [2]int{8, 9}, [2]int{17, 17})
	for n, want := range map[int]string{1: "@@ -999 +999 @@", 8: "--- a/file", 9: "+++ b/file", 17: "end"} {
		if got, ok := d.Quote("source", n); !ok || got != want {
			t.Fatalf("line %d: %q, %t", n, got, ok)
		}
	}
	if _, ok := d.Quote("source", 999); ok {
		t.Fatal("source text affected anchors")
	}
	if strings.Count(d.Context, "\n@@ ") != 3 {
		t.Fatalf("expected three context windows: %s", d.Context)
	}
}

func TestRepeatedBlobsStayBounded(t *testing.T) {
	r := fixture(t)
	r.put(t, "start", "present")
	base := r.commit(t)
	large := strings.Repeat("z", maxBlob)
	for i := range maxTotal/maxBlob + 1 {
		r.put(t, fmt.Sprintf("copy-%d", i), large)
	}
	d := r.read(t, base, r.commit(t))
	if !d.Partial || d.InventoryComplete || d.BinaryFiles != 0 {
		t.Fatal("unique-blob accounting did not bound expanded bytes")
	}
	assertFile(t, d, "copy-0", true, [2]int{1, 1})
	assertFile(t, d, fmt.Sprintf("copy-%d", maxTotal/maxBlob), false)
}
