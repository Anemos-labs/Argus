package changes

import (
	"reflect"
	"testing"
)

func TestObserveOnlyReplacedBaseLines(t *testing.T) {
	r := fixture(t)
	r.put(t, "checkout.go", "package cart\r\nround(price)\r\ntax(amount)\r\nreturn total\r\nend\r\n")
	r.put(t, "removed.go", "removed\n")
	r.put(t, "delete_line.go", "first\nsecond\nlast\n")
	r.put(t, "binary.go", "omit\x00this\n")
	r.put(t, "hidden.go", "before\n")
	base := r.commit(t)
	r.put(t, "checkout.go", "// total\r\npackage cart\r\nconvert(price)\r\nestimate(amount)\r\nledger(amount)\r\nreturn total\r\nend\r\n")
	r.git(t, "rm", "removed.go")
	r.put(t, "delete_line.go", "first\nlast\n")
	r.put(t, "added.go", "added\n")
	r.put(t, "binary.go", "omit\x00that\n")
	r.put(t, "hidden.go", "after")
	head := r.commit(t)
	normal, err := ReadReview(t.Context(), string(r), base, head)
	if err != nil {
		t.Fatal(err)
	}
	type observation struct {
		pos    Position
		before string
		span   [2]int
	}
	var seen []observation
	var pairs int
	o := ReviewObservers{
		Replaced: func(pos Position, before string, span [2]int) {
			seen = append(seen, observation{pos, before, span})
		},
		Edited: func(s Snapshot) {
			pairs++
			if s.Path != "checkout.go" || string(s.Before) != "package cart\r\nround(price)\r\ntax(amount)\r\nreturn total\r\nend\r\n" ||
				string(s.After) != "// total\r\npackage cart\r\nconvert(price)\r\nestimate(amount)\r\nledger(amount)\r\nreturn total\r\nend\r\n" {
				t.Error("expected the unaltered modified pair only")
			}
		},
	}
	observed, err := o.Read(t.Context(), string(r), base, head)
	if pairs != 1 {
		t.Fatal("wrong number of complete pairs", pairs)
	}
	if err != nil || !reflect.DeepEqual(normal, observed) {
		t.Fatal("observing replacements altered the review", err)
	}
	want := []observation{
		{Position{"checkout.go", 2}, "round(price)", [2]int{3, 5}},
		{Position{"checkout.go", 3}, "tax(amount)", [2]int{3, 5}},
	}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("replacement observations: %#v", seen)
	}
}
