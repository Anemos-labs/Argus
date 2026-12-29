package watchschedule

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

var start = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

func next(t *testing.T, s *Scheduler, now time.Time, ids []string, want string, delay time.Duration) Claim {
	t.Helper()
	c, wait := s.Next(now, ids)
	if c.ID != want || wait != delay {
		t.Fatalf("at %v got %q, wait %s, want %q, wait %s", now.Sub(start), c.ID, wait, want, delay)
	}
	return c
}

func TestTimingAndRecovery(t *testing.T) {
	s := New()
	ids := []string{"", "project", "project"}
	next(t, s, start, nil, "", 0)
	c := next(t, s, start, ids, "project", 0)
	if st, ok := s.Status(c.ID); !ok || st != (Status{LastCheck: start, InFlight: true}) {
		t.Fatalf("in-flight status %+v", st)
	}
	// Running projects have no timed deadline until completion, even after
	// an entire nominal interval. A slow request cannot overlap its retry.
	end := start.Add(7 * time.Minute)
	next(t, s, end, ids, "", 0)
	if !s.Complete(end, c, true, "baseline") || s.Complete(end, c, false, "busy") {
		t.Fatal("a claim must complete exactly once")
	}
	due := end.Add(3 * time.Minute)
	if st, ok := s.Status(c.ID); !ok || st != (Status{
		LastCheck: start, NextDue: due, LastCompleted: end, LastSuccess: end, Reason: "baseline",
	}) {
		t.Fatalf("completed status %+v", st)
	}
	next(t, s, end, ids, "", 3*time.Minute)
	for i, minutes := range []int{5, 10, 20, 40, 40, 40} {
		next(t, s, due.Add(-time.Nanosecond), ids, "", time.Nanosecond)
		flight := next(t, s, due, ids, "project", 0)
		if s.Complete(due, c, true, "current") {
			t.Fatal("replayed a claim while a newer request was active")
		}
		finished := due.Add(5 * time.Second)
		if !s.Complete(finished, flight, false, "limited") {
			t.Fatal("failure did not release a current claim")
		}
		st, _ := s.Status(flight.ID)
		wait := time.Duration(minutes) * time.Minute
		if st.LastCheck != due || st.LastCompleted != finished || st.LastSuccess != end ||
			st.Reason != "limited" || st.Failures != i+1 || st.InFlight || st.NextDue != finished.Add(wait) {
			t.Fatalf("unexpected retry #%d: %+v", i+1, st)
		}
		next(t, s, finished, ids, "", wait)
		due = finished.Add(wait)
	}
	c = next(t, s, due, ids, "project", 0)
	if !s.Complete(due, c, true, "current") {
		t.Fatal("failed to record recovery")
	}
	st, _ := s.Status(c.ID)
	if st.Failures != 0 || st.LastSuccess != due || st.NextDue != due.Add(3*time.Minute) {
		t.Fatalf("success did not reset the backoff %+v", st)
	}
	c = next(t, s, st.NextDue, ids, "project", 0)
	s.Complete(st.NextDue.Add(-time.Second), c, false, "capacity")
	next(t, s, st.NextDue, ids, "", 5*time.Minute)
}

func TestFairAtCapacity(t *testing.T) {
	s := New()
	ids := make([]string, 128)
	for i := range ids {
		ids[i] = fmt.Sprintf("p%03d", i)
	}
	// A full sweep takes longer than a successful project's own cooldown.
	// Already-due projects must still get their first turn before any repeat.
	for i := range 3 * len(ids) {
		slices.Reverse(ids)
		original := slices.Clone(ids)
		now := start.Add(time.Duration(i) * 3 * time.Second)
		c := next(t, s, now, ids, fmt.Sprintf("p%03d", i%len(ids)), 0)
		if !slices.Equal(ids, original) || !s.Complete(now, c, true, "queued") {
			t.Fatal("eligibility input changed or request was lost")
		}
		next(t, s, now.Add(3*time.Second-time.Nanosecond), ids, "", time.Nanosecond)
	}
}

func TestOverdueWorkBeforeNewcomers(t *testing.T) {
	s := New()
	first := next(t, s, start, []string{"y", "z"}, "y", 0)
	// Configuration changes are reconciled even when no request may start.
	ids := []string{"a", "y", "z"}
	next(t, s, start.Add(time.Second), ids, "", 2*time.Second)
	second := next(t, s, start.Add(3*time.Second), ids, "z", 0)
	if first.ID == second.ID || !s.Complete(start.Add(4*time.Second), second, true, "current") ||
		!s.Complete(start.Add(5*time.Second), first, false, "limited") {
		t.Fatal("independent requests lost their own completion")
	}
	next(t, s, start.Add(6*time.Second), ids, "a", 0)
	next(t, s, start.Add(7*time.Second), ids, "", 3*time.Minute-3*time.Second)
}

func TestResetInvalidatesClaimsAndCoalescesSignals(t *testing.T) {
	var s Scheduler
	s.Wake()
	s.Wake()
	wake := s.Changed()
	expectSignal := func(want bool) {
		t.Helper()
		got := false
		select {
		case <-wake:
			got = true
		default:
		}
		if got != want {
			t.Fatalf("signal received %v, want %v", got, want)
		}
	}
	expectSignal(true)
	expectSignal(false)
	ids := []string{"project"}
	removed := next(t, &s, start, ids, "project", 0)
	next(t, &s, start, nil, "", 0)
	if _, ok := s.Status(removed.ID); ok {
		t.Fatal("disabled project retained a slot")
	}
	next(t, &s, start, ids, "", 3*time.Second)
	current := next(t, &s, start.Add(3*time.Second), ids, "project", 0)
	s.Forget(current.ID)
	expectSignal(true)
	if _, ok := s.Status(current.ID); ok {
		t.Fatal("manual reset retained a slot")
	}
	next(t, &s, start.Add(4*time.Second), ids, "", 2*time.Second)
	now := start.Add(6 * time.Second)
	fresh := next(t, &s, now, ids, "project", 0)
	foreign := next(t, New(), now, ids, "project", 0)
	for _, stale := range []Claim{removed, current, foreign, {ID: "project"}, {}} {
		if s.Complete(now, stale, true, "current") {
			t.Fatal("accepted a stale or foreign ticket")
		}
	}
	expectSignal(false)
	if !s.Complete(now, fresh, true, "baseline") {
		t.Fatal("rejected current ticket")
	}
	expectSignal(true)
	next(t, &s, now, []string{"other"}, "", 3*time.Second)
	if _, ok := s.Status(fresh.ID); ok {
		t.Fatal("removed project retained completed history")
	}
}

func TestOpaqueIDsAndBoundedReasons(t *testing.T) {
	keys := []string{"baseline", "current", "queued", "limited", "incomplete", "capacity", "unavailable", "storage", "stale", "busy"}
	for _, reason := range append(slices.Clone(keys), "", "Current", "busy ", "synthetic details\n") {
		s := New()
		ids := []string{"", "Opaque #1", "Opaque #1"}
		c := next(t, s, start, ids, "Opaque #1", 0)
		s.Complete(start, c, true, reason)
		st, _ := s.Status(c.ID)
		if !slices.Contains(keys, reason) {
			reason = "unknown"
		}
		if st.Reason != reason {
			t.Fatalf("reason %q want %q", st.Reason, reason)
		}
	}
	s := New()
	ids := []string{"", "p000"}
	for i := range 129 {
		ids = append(ids, fmt.Sprintf("p%03d", i))
	}
	next(t, s, start, ids, "p000", 0)
	if _, ok := s.Status("p127"); !ok {
		t.Fatal("empty and repeated IDs used project capacity")
	}
	if _, ok := s.Status("p128"); ok {
		t.Fatal("retained more than 128 projects")
	}
}

func TestConcurrentReservations(t *testing.T) {
	s := New()
	const count = 32
	claims := make(chan Claim, count)
	var wg sync.WaitGroup
	for range count {
		wg.Go(func() {
			s.Wake()
			c, _ := s.Next(start, []string{"alpha", "beta"})
			if c.ID != "" {
				claims <- c
			}
			s.Status("alpha")
		})
	}
	wg.Wait()
	if len(claims) != 1 {
		t.Fatalf("issued %d requests during one global interval", len(claims))
	}
	c := <-claims
	done := make(chan bool, count)
	for range count {
		wg.Go(func() {
			s.Status(c.ID)
			if s.Complete(start, c, true, "baseline") {
				done <- true
			}
		})
	}
	wg.Wait()
	if len(done) != 1 {
		t.Fatalf("accepted %d completions", len(done))
	}
}

func BenchmarkScheduleAtCapacity(b *testing.B) {
	s := New()
	ids := make([]string, 128)
	for i := range ids {
		ids[i] = fmt.Sprintf("p%03d", i)
	}
	now := start
	b.ReportAllocs()
	for b.Loop() {
		c, _ := s.Next(now, ids)
		if !s.Complete(now, c, true, "current") {
			b.Fatal("lost a request at capacity")
		}
		_, wait := s.Next(now, ids)
		if wait != 3*time.Second {
			b.Fatal("incorrect global spacing")
		}
		now = now.Add(wait)
	}
}
