package changes

import (
	"reflect"
	"strings"
	"testing"
)

func TestCompactChangeRetainsAnchorsEndingsAndLineNumbers(t *testing.T) {
	r := fixture(t)
	long := strings.Repeat("wide ", 2300)
	cheap := "first\n" + long + "\nsecond\n"
	middle := "stable\n" + long + "\nlast\nend\nnext\n"
	anchor := strings.Repeat("last surviving row ", 80)
	name := "picture.svg"
	r.put(t, name, cheap+"old\n"+middle+"removed\n"+anchor+"\nmore\n"+long+"\nold tail\n")
	base := r.commit(t)
	r.put(t, name, cheap+"new\n"+middle+anchor+"\nmore\n"+long+"\nnew tail")
	d, err := ReadReview(t.Context(), string(r), base, r.commit(t))
	if err != nil || len(d.Pieces) != 1 {
		t.Fatal("fixture", err)
	}
	p := d.Pieces[0]
	q, ok := p.CompactReview()
	if !ok || !p.Truncated || len(p.Segments) < 2 || len(q.Context) > maxPrompt ||
		q.Truncated || len(q.Segments) != 0 || strings.Contains(q.Context, "wide ") ||
		!reflect.DeepEqual(q.Files, p.Files) || !reflect.DeepEqual(q.quotes, p.quotes) {
		t.Fatalf("missing or clipped change %t, %d sections, %d bytes", ok, len(p.Segments), len(q.Context))
	}
	for _, row := range []string{" 3|[LF] second", "-4|[LF] old", "+4|[LF] new", "-10|[LF] removed",
		" 10|[LF] " + anchor, "-14|[LF] old tail", "+13|[NONE] new tail"} {
		if strings.Count(q.Context, "\n"+row+"\n") != 1 {
			t.Errorf("lost row %s", row[:min(16, len(row))])
		}
	}
	if text, ok := q.Quote(name, 10); !ok || text != anchor {
		t.Fatal("lost deletion anchor")
	}
	if _, ok := q.Quote(name, 2); ok {
		t.Fatal("invented quote")
	}
	if _, ok := q.CompactReview(); ok {
		t.Fatal("compacted twice")
	}
	p.Partial = true
	if _, ok := p.CompactReview(); ok {
		t.Fatal("admitted a partial file")
	}
}

func TestCompactChangeCannotDropRequiredRows(t *testing.T) {
	wide := strings.Repeat("x", maxPrompt)
	for _, mark := range []string{"+", "-", " "} {
		if compactContext("header\n", mark+"12|"+wide+"\n", map[int]string{12: wide}) != "" {
			t.Fatal("shortened required row")
		}
	}
	if got := compactContext("header\n", " 11|"+wide+"\n+12|p\n", map[int]string{12: "p"}); strings.Contains(got, wide) || !strings.Contains(got, "+12|p\n") {
		t.Fatal("lost edit")
	}
}
