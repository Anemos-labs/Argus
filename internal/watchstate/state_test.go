package watchstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
)

var (
	headA = strings.Repeat("a", 40)
	headB = strings.Repeat("b", 40)
	headC = strings.Repeat("c", 64)
)

func pull(n int, head string) github.WatchPull {
	return github.WatchPull{Number: n, Head: head, Eligible: true}
}

func observe(t testing.TB, s *State, pulls ...github.WatchPull) []github.WatchPull {
	t.Helper()
	got, err := s.Observe(github.WatchList{Pulls: append([]github.WatchPull{}, pulls...)})
	if err != nil || s.Validate() != nil {
		t.Fatalf("observation failed: %v, state error %v", err, s.Validate())
	}
	return got
}

func reserve(t testing.TB, s *State, p github.WatchPull, want bool) {
	t.Helper()
	if ok, err := s.Reserve(p.Number, p.Head); ok != want || err != nil || s.Validate() != nil {
		t.Fatalf("reservation = %v, %v, want %v and a valid state", ok, err, want)
	}
}

func restart(t *testing.T, s State) State {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := json.Unmarshal(data, &restored); err != nil || restored.Validate() != nil || !reflect.DeepEqual(s, restored) {
		t.Fatal("watch state did not survive catalog round trip")
	}
	return restored
}

func TestBaselineDraftAndDeferredCandidates(t *testing.T) {
	var s State
	first, change, draft := pull(3, headA), pull(3, headB), pull(2, headA)
	draft.Eligible = false
	if got := observe(t, &s, first, draft, pull(1, headA)); len(got) != 0 || !s.Ready ||
		!slices.Equal(s.Seen, []Revision{{1, headA}, {3, headA}}) {
		t.Fatal("baseline must record only eligible heads, in canonical order")
	}
	draft.Eligible = true
	want := []github.WatchPull{change, draft}
	got := observe(t, &s, change, draft, pull(1, headA))
	if !slices.Equal(got, want) {
		t.Fatal("missing changed or newly eligible head")
	}
	reserve(t, &s, got[1], true)
	reserve(t, &s, got[1], false)
	if got := observe(t, &s, change, draft); !slices.Equal(got, []github.WatchPull{change}) {
		t.Fatal("deferred candidate must remain available")
	}
	reserve(t, &s, got[0], true)
	for _, p := range []github.WatchPull{change, first, change} {
		if got := observe(t, &s, p); len(got) != 0 {
			t.Fatal("metadata change or rollback proposed a known head")
		}
	}
	observe(t, &s)
	if got := observe(t, &s, pull(4, headA), first); !slices.Equal(got, []github.WatchPull{pull(4, headA)}) {
		t.Fatal("a reopened known head must stay suppressed, but a distinct PR is independent")
	}
}

func TestDurableReservationAndPause(t *testing.T) {
	var s State
	observe(t, &s)
	s = restart(t, s)
	old := pull(17, headC)
	if got := observe(t, &s, old); !slices.Equal(got, []github.WatchPull{old}) {
		t.Fatal("the first PR after an empty baseline should be eligible")
	}
	next := s.Clone()
	reserve(t, &next, old, true)
	if got := observe(t, &s, old); len(got) != 1 {
		t.Fatal("an uncommitted reservation affected the live state")
	}
	// Simulate a crash after the catalog commit and before queue admission.
	s = restart(t, next)
	if got := observe(t, &s, old); len(got) != 0 {
		t.Fatal("a committed reservation replayed after restart")
	}
	independent := s.Clone()
	independent.Seen[0].Number++
	if s.Seen[0].Number != old.Number {
		t.Fatal("cloned receipts alias live storage")
	}

	s.Pause()
	manual, backlog := pull(19, headC), pull(18, headC)
	reserve(t, &s, manual, true)
	s = restart(t, s)
	if s.Ready || len(observe(t, &s, backlog)) != 0 || !s.Ready {
		t.Fatal("resuming must first absorb current eligible work")
	}
	if got := observe(t, &s, manual, backlog, old); len(got) != 0 {
		t.Fatal("resume lost an earlier receipt")
	}
}

func snapshot(count int) github.WatchList {
	rows := make([]github.WatchPull, count)
	for i := range rows {
		rows[i] = pull(count-i, headA)
	}
	return github.WatchList{Pulls: rows}
}

func TestInvalidSnapshotsNeverPartiallyApply(t *testing.T) {
	bad := []github.WatchList{
		{},
		{Pulls: []github.WatchPull{}, Partial: true},
		{Pulls: []github.WatchPull{pull(4, headB)}, Partial: true},
		{Pulls: []github.WatchPull{pull(3, headA), pull(4, headB)}},
		{Pulls: []github.WatchPull{pull(3, headA), pull(3, headB)}},
		snapshot(github.MaxWatchPulls + 1),
	}
	for _, r := range []Revision{
		{0, headA}, {-1, headA}, {2, ""}, {2, headA[:39]}, {2, headA + "0"},
		{2, strings.ToUpper(headA)}, {2, strings.Repeat("0", 64)}, {2, headA[:39] + "\n"},
	} {
		invalidDraft := github.WatchPull{Number: r.Number, Head: r.Head}
		bad = append(bad, github.WatchList{Pulls: []github.WatchPull{pull(7, headA), invalidDraft}})
		var s State
		if ok, err := s.Reserve(r.Number, r.Head); ok || !errors.Is(err, ErrSnapshot) || s.Seen != nil {
			t.Fatal("invalid revision accepted for reservation")
		}
	}
	for _, ready := range []bool{true, false} {
		s := State{Ready: ready, Seen: []Revision{{1, headA}}}
		before := s.Clone()
		for i, list := range bad {
			if got, err := s.Observe(list); got != nil || !errors.Is(err, ErrSnapshot) || !reflect.DeepEqual(s, before) {
				t.Fatalf("invalid snapshot %d modified state or returned candidates", i)
			}
		}
	}
	var s State
	if got, err := s.Observe(snapshot(github.MaxWatchPulls)); err != nil || len(got) != 0 || len(s.Seen) != github.MaxWatchPulls {
		t.Fatal("maximum complete baseline rejected")
	}
}

func fullState() State {
	s := State{Ready: true, Seen: make([]Revision, MaxRevisions)}
	for i := range s.Seen {
		s.Seen[i] = Revision{i + 1, headA}
	}
	return s
}

func TestInvalidStoredStateFailsClosed(t *testing.T) {
	for _, s := range []State{
		{Ready: true},
		{Seen: []Revision{{1, ""}}},
		{Seen: []Revision{{0, headA}}},
		{Seen: []Revision{{1, headA}, {1, headA}}},
		{Seen: []Revision{{2, headA}, {1, headB}}},
		{Seen: []Revision{{1, headB}, {1, headA}}},
		{Seen: append(fullState().Seen, Revision{MaxRevisions + 1, headA})},
	} {
		before := s.Clone()
		if !errors.Is(s.Validate(), ErrState) {
			t.Fatal("corrupt ledger passed validation")
		}
		if got, err := s.Observe(snapshot(1)); got != nil || !errors.Is(err, ErrState) {
			t.Fatal("corrupt ledger allowed observation")
		}
		if ok, err := s.Reserve(7, headB); ok || !errors.Is(err, ErrState) || !reflect.DeepEqual(s, before) {
			t.Fatal("corrupt ledger changed")
		}
	}
}

func TestCapacityNeverEvictsOrPartiallyAccepts(t *testing.T) {
	s := fullState()
	s.Seen = s.Seen[:MaxRevisions-1]
	burst := github.WatchList{Pulls: []github.WatchPull{pull(2, headB), pull(1, headB)}}
	for _, ready := range []bool{true, false} {
		s.Ready = ready
		before := s.Clone()
		if got, err := s.Observe(burst); got != nil || !errors.Is(err, ErrCapacity) || !reflect.DeepEqual(s, before) {
			t.Fatal("oversized burst changed the ledger or yielded candidates")
		}
	}
	reserve(t, &s, pull(1, headB), true)
	s = restart(t, s)
	if got := observe(t, &s, pull(1, headA)); len(got) != 0 {
		t.Fatal("full ledger failed to resume on an already known revision")
	}
	before := s.Clone()
	reserve(t, &s, pull(1, headB), false)
	if ok, err := s.Reserve(2, headB); ok || !errors.Is(err, ErrCapacity) {
		t.Fatal("full ledger allowed a new reservation")
	}
	if got, err := s.Observe(burst); got != nil || !errors.Is(err, ErrCapacity) || !reflect.DeepEqual(s, before) {
		t.Fatal("full ledger evicted an older revision")
	}
}

func TestSinglePullChurnSurvivesRestart(t *testing.T) {
	var s State
	observe(t, &s)
	revision := func(n int) github.WatchPull {
		return pull(42, fmt.Sprintf("%040x", n))
	}
	// Alternate inserting the oldest and newest remaining hashes to exercise
	// both sides of each search within one PR's history.
	for lo, hi := 1, MaxRevisions; lo <= hi; lo, hi = lo+1, hi-1 {
		reserve(t, &s, revision(hi), true)
		if lo != hi {
			reserve(t, &s, revision(lo), true)
		}
	}
	s = restart(t, s)
	for i, r := range s.Seen {
		if r.Number != 42 || r.Head != revision(i+1).Head {
			t.Fatal("single-PR history lost a revision")
		}
	}
	for _, id := range []int{1, MaxRevisions / 2, MaxRevisions} {
		if got := observe(t, &s, revision(id)); len(got) != 0 {
			t.Fatal("a force-push to an earlier known head should stay silent")
		}
	}
	if ok, err := s.Reserve(42, revision(MaxRevisions+1).Head); ok || !errors.Is(err, ErrCapacity) {
		t.Fatal("revision limit must also apply to a single active pull request")
	}
	var other State
	observe(t, &other)
	reserve(t, &other, revision(1), true)
}

func BenchmarkObserveFull(b *testing.B) {
	s, list := fullState(), snapshot(github.MaxWatchPulls)
	b.ReportAllocs()
	for b.Loop() {
		if got, err := s.Observe(list); got != nil || err != nil {
			b.Fatal("unexpected result at capacity")
		}
	}
}
