package changes

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncationTracksLineBytesWithoutChangingRenderedText(t *testing.T) {
	r := fixture(t)
	r.put(t, "code", "before\n")
	base := r.commit(t)
	for _, tc := range []struct {
		name, line, rendered string
		truncated            bool
	}{
		{"exact", strings.Repeat("x", 512), strings.Repeat("x", 512), false},
		{"ascii", strings.Repeat("x", 513), strings.Repeat("x", 512) + "…", true},
		{"unicode", strings.Repeat("x", 511) + "語", strings.Repeat("x", 511) + "…", true},
		{"literal marker", strings.TrimSuffix(clipped, "\n"), strings.TrimSuffix(clipped, "\n"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.put(t, "code", tc.line+"\n")
			d := r.read(t, base, r.commit(t))
			want := "--- a/code\n+++ b/code\n@@ -1,1 +1,1 @@\n-1|before\n+1|" + tc.rendered + "\n"
			if d.Partial || d.Truncated != tc.truncated || d.Context != want {
				t.Fatalf("partial=%v truncated=%v context=%q", d.Partial, d.Truncated, d.Context)
			}
			if got, ok := d.Quote("code", 1); !ok || got != tc.line {
				t.Fatal("line abbreviation changed the verified quote")
			}
		})
	}
}

func TestTruncationTracksFileLimitAcrossFlush(t *testing.T) {
	r := fixture(t)
	r.put(t, "after", "early\n")
	base := r.commit(t)
	// Each line fits. The first file exceeds the per-file cap, and the
	// second file fits in the remaining space without global shortening.
	r.put(t, "a", strings.Repeat(strings.Repeat("x", 400)+"\n", 70))
	r.put(t, "b", "late\n")
	d := r.read(t, base, r.commit(t))
	if d.Partial || !d.Truncated || strings.Count(d.Context, clipped) != 1 ||
		!strings.Contains(d.Context, clipped+"--- /dev/null\n+++ b/b\n") || !strings.HasSuffix(d.Context, "+1|late\n") {
		t.Fatalf("lost per-file truncation: partial=%v truncated=%v bytes=%d", d.Partial, d.Truncated, len(d.Context))
	}
	if got, ok := d.Quote("a", 70); !ok || len(got) != 400 {
		t.Fatal("file limit affected verified anchors")
	}
}

func TestTruncationTracksAggregateSharingAndSkippedHeaders(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		files      int
		wantPaths  int
	}{
		{"share", "mod", 3, 3},
		{"no header fits", strings.Repeat("a", 920), 40, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p prompt
			for i := range tc.files {
				p.header(change{path: fmt.Sprintf("%s-%02d", tc.path, i), old: "old", new: "new"})
				for j := range 30 {
					p.line('+', j, strings.Repeat("中", 120))
				}
			}
			if p.truncated {
				t.Fatal("the inputs must fit individually")
			}
			s := p.finish()
			if !p.truncated || !strings.HasSuffix(s, clipped) || !utf8.ValidString(s) || len(s) > maxPrompt ||
				strings.Count(s, "--- a/") != tc.wantPaths {
				t.Fatalf("unexpected global truncation: flag=%v bytes=%d paths=%d", p.truncated, len(s), strings.Count(s, "--- a/"))
			}
		})
	}
}

func TestTruncationTracksOmittedPath(t *testing.T) {
	r := fixture(t)
	r.put(t, "short", "old\n")
	base := r.commit(t)
	dir := strings.Repeat(strings.Repeat("d", 210)+"/", 5)
	if err := os.MkdirAll(filepath.Join(string(r), dir), 0700); err != nil {
		t.Fatal(err)
	}
	r.put(t, dir+"long.go", "hidden\n")
	r.put(t, "short", "visible\n")
	d := r.read(t, base, r.commit(t))
	if !d.Partial || !d.Truncated || !strings.Contains(d.Context, "+1|visible") || strings.Contains(d.Context, "hidden") {
		t.Fatalf("omitted path was silent: partial=%v truncated=%v", d.Partial, d.Truncated)
	}
}

func TestTruncationTracksHiddenLineEndingChanges(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		truncated           bool
	}{
		{"add final newline", "same", "same\n", true},
		{"remove final newline", "same\n", "same", true},
		{"bare final CR", "same", "same\r", true},
		{"LF to CRLF", "same\n", "same\r\n", true},
		{"CRLF to LF", "same\r\n", "same\n", true},
		{"mixed change", "a\nb\n", "x\ny\r\nz\n", true},
		{"normal CRLF", "x\r\n", "y\r\nz\r\n", false},
		{"existing missing newline", "x", "y", false},
		{"insert before unfinished line", "x\r\na", "y\r\nz\r\nb", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := fixture(t)
			r.put(t, "f", tc.before)
			base := r.commit(t)
			r.put(t, "f", tc.after)
			d := r.read(t, base, r.commit(t))
			if d.Partial || d.Truncated != tc.truncated || strings.Contains(d.Context, clipped) {
				t.Fatalf("partial=%v truncated=%v context=%q", d.Partial, d.Truncated, d.Context)
			}
		})
	}
}
