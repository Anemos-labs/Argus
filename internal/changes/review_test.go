package changes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestReadReviewIndependentPromptsAndAnchors(t *testing.T) {
	r := fixture(t)
	r.put(t, "b-ending", "unchanged\n")
	base := r.commit(t)
	r.put(t, "a-large", strings.Repeat(strings.Repeat("a", 400)+"\n", 70)+"tail-marker\n")
	r.put(t, "b-ending", "unchanged")
	r.put(t, "c-small", "small-only\n")
	r.put(t, "d-small", "other-only\n")
	head := r.commit(t)
	review, err := ReadReview(t.Context(), string(r), base, head)
	if err != nil || review.Partial || !review.InventoryComplete || !review.Truncated || len(review.Pieces) != 4 {
		t.Fatal("missing independent review inputs")
	}
	large, ending, small, other := review.Pieces[0], review.Pieces[1], review.Pieces[2], review.Pieces[3]
	if !large.Truncated || !strings.HasSuffix(large.Context, clipped) || len(large.Context) > maxPrompt ||
		!ending.Truncated || strings.Contains(ending.Context, clipped) || small.Truncated || other.Truncated {
		t.Fatal("byte clipping or hidden line endings affected the wrong file")
	}
	if line, ok := large.Quote("a-large", 71); !ok || line != "tail-marker" {
		t.Fatal("clipping affected the verified source")
	}
	if _, ok := small.Quote("d-small", 1); ok || strings.Contains(small.Context, "other-only") {
		t.Fatal("an independent piece included another file")
	}
	batch := JoinPieces(review.Pieces[2:])
	if batch.Partial || batch.Truncated || !batch.InventoryComplete || len(batch.Files) != 2 || len(batch.Pieces) != 0 ||
		batch.Context != small.Context+"\n"+other.Context {
		t.Fatal("batch did not preserve the complete selected prompts")
	}
	for path, want := range map[string]string{"c-small": "small-only", "d-small": "other-only"} {
		if line, ok := batch.Quote(path, 1); !ok || line != want {
			t.Fatal("batch lost an included anchor")
		}
	}
	if _, ok := batch.Quote("a-large", 1); ok || !JoinPieces(review.Pieces[:2]).Truncated {
		t.Fatal("batch gained an unrelated anchor or lost a truncation flag")
	}
	batch.Files[0].Lines[0][1] = 100
	small.Files[0].Lines[0][1] = 200
	if review.Files[2].Lines[0][1] != 1 || batch.Files[0].Lines[0][1] != 100 {
		t.Fatal("public line ranges are aliased across summaries")
	}
	if _, ok := batch.Quote("c-small", 2); ok {
		t.Fatal("mutable line ranges must not create anchors")
	}
	encoded, err := json.Marshal(Diff{Pieces: review.Pieces})
	if err != nil || strings.Contains(string(encoded), "small-only") || strings.Contains(string(encoded), "Pieces") {
		t.Fatal("private review pieces reached a serialized summary")
	}
}

func TestReadReviewBinaryAndOmittedInputs(t *testing.T) {
	r := fixture(t)
	r.put(t, "changed", "prior\x00value")
	base := r.commit(t)
	r.put(t, "changed", "current\x00value")
	r.put(t, "invalid", "invalid\xfftext")
	r.put(t, "ordinary", "supported\n")
	head := r.commit(t)
	d, err := ReadReview(t.Context(), string(r), base, head)
	if err != nil || !d.Partial || !d.InventoryComplete || d.BinaryFiles != 2 || len(d.Files) != 3 ||
		len(d.Pieces) != 1 || d.Pieces[0].Files[0].Path != "ordinary" {
		t.Fatal("complete binary inventory was confused with missing objects")
	}
	if err := os.Symlink("ordinary", filepath.Join(string(r), "link")); err != nil {
		t.Fatal(err)
	}
	d, err = ReadReview(t.Context(), string(r), head, r.commit(t))
	if err != nil || !d.Partial || d.InventoryComplete || d.BinaryFiles != 0 || len(d.Pieces) != 0 {
		t.Fatal("unsupported input received a review piece")
	}
	r.put(t, "oversized", strings.Repeat("x", maxBlob+1))
	r.put(t, "overlines", strings.Repeat("\n", maxLines+1))
	r.put(t, "unsafe\npath", "omitted-content")
	d, err = ReadReview(t.Context(), string(r), base, r.commit(t))
	if err != nil || !d.Partial || d.InventoryComplete || d.BinaryFiles != 2 || len(d.Pieces) != 1 ||
		d.Pieces[0].Files[0].Path != "ordinary" || strings.Contains(d.Context, "omitted-content") {
		t.Fatal("unsupported or resource-limited files affected the eligible set")
	}
}

func TestReviewLongFileSegmentsKeepOnlySuppliedQuotes(t *testing.T) {
	r := fixture(t)
	r.put(t, "base", "original")
	base := r.commit(t)
	r.put(t, "long.go", strings.Repeat(strings.Repeat("a", 600)+"\n", 90)+"final-line\n")
	d, err := ReadReview(t.Context(), string(r), base, r.commit(t))
	if err != nil || len(d.Pieces) != 1 || !d.Pieces[0].Truncated || len(d.Pieces[0].Segments) < 2 {
		t.Fatal("missing long-file evidence")
	}
	seen := map[int]int{}
	for _, s := range d.Pieces[0].Segments {
		if s.Truncated || len(s.Context) > maxPrompt || !strings.Contains(s.Context, "+++ b/long.go") {
			t.Fatal("unsafe section")
		}
		if s.ContextOnly || len(s.Files[0].Lines) != 1 {
			t.Fatal("unexpected segment range")
		}
		bounds := s.Files[0].Lines[0]
		for i := 1; i <= 91; i++ {
			_, supplied := s.Quote("long.go", i)
			if supplied != (i >= bounds[0] && i <= bounds[1]) {
				t.Fatal("segment claimed lines outside its own evidence")
			}
			if line, ok := s.Quote("long.go", i); ok {
				if !strings.Contains(s.Context, "+"+strconv.Itoa(i)+"|"+line+"\n") {
					t.Fatal("anchor outside evidence")
				}
				seen[i]++
			}
		}
	}
	for i := 1; i <= 91; i++ {
		if seen[i] != 1 {
			t.Fatal("missing or repeated changed line")
		}
	}
}

func TestSplitIdentifiesOnlyUnchangedContext(t *testing.T) {
	r := fixture(t)
	line := strings.Repeat("x", 100) + "\n"
	r.put(t, "x", strings.Repeat("b"+line[1:], 2))
	base := r.commit(t)
	r.put(t, "x", strings.Repeat(line, 226)+strings.Repeat("b"+line[1:], 2))
	d, err := ReadReview(t.Context(), string(r), base, r.commit(t))
	if err != nil || len(d.Pieces) != 1 || len(d.Pieces[0].Segments) != 2 {
		t.Fatal("expected a trailing unchanged section")
	}
	sections := d.Pieces[0].Segments
	if sections[0].ContextOnly || !sections[1].ContextOnly || len(sections[1].Files[0].Lines) > 0 || !strings.Contains(sections[1].Context, " 228|") {
		t.Fatal("lost trailing context or classified it as changed")
	}
	for _, test := range []struct {
		body string
		want bool
	}{
		{"@@ -1,1 +1,0 @@\n-1|deleted\n", false},
		{" 1|surviving deletion anchor\n", false},
		{"@@ -2,1 +2,1 @@\n 2|context\n", true},
	} {
		parts := splitEvidence("", test.body, File{Path: "x"}, map[int]string{1: "surviving deletion anchor"})
		if len(parts) != 1 || parts[0].ContextOnly != test.want {
			t.Fatal("lost a deletion or anchor")
		}
	}
}

func TestReviewPreservesChangedLineEndingsAndQuotes(t *testing.T) {
	r := fixture(t)
	wide := strings.Repeat("q", 800)
	cases := []struct {
		before, after         string
		removed, added, quote string
	}{
		{"title\n", "title", "[LF] title", "[NONE] title", "title"},
		{"title", "title\n", "[NONE] title", "[LF] title", "title"},
		{"a\r\nb\n", "a\nb\r\n", "[CRLF] a", "[LF] a", "a"},
		{"before\n", "after\r", "[LF] before", `[NONE] "after\r"`, "after\r"},
		{"short\r\n", wide, "[CRLF] short", "[NONE] " + wide, wide},
	}
	path := func(i int) string { return strconv.Itoa(i) + ".txt" }
	for i, c := range cases {
		r.put(t, path(i), c.before)
	}
	base := r.commit(t)
	for i, c := range cases {
		r.put(t, path(i), c.after)
	}
	d, err := ReadReview(t.Context(), string(r), base, r.commit(t))
	if err != nil || d.Partial || !d.Truncated || len(d.Pieces) != len(cases) {
		t.Fatal("missing line-ending changes", err)
	}
	for i, c := range cases {
		p := d.Pieces[i]
		if !p.Truncated || len(p.Segments) != 1 {
			t.Fatalf("case %d has no complete fallback", i)
		}
		s := p.Segments[0]
		if s.Partial || s.Truncated || !s.InventoryComplete || s.ContextOnly ||
			!strings.Contains(s.Context, "-1|"+c.removed+"\n") || !strings.Contains(s.Context, "+1|"+c.added+"\n") {
			t.Fatalf("wrong ending label for case %d", i)
		}
		if v, ok := s.Quote(path(i), 1); !ok || v != c.quote {
			t.Fatal("line-ending labels contaminated a citeable quote")
		}
		if _, ok := s.Quote(path(i), 3); ok {
			t.Fatal("invented anchor")
		}
	}
}
