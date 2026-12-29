package mapcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/memory"
)

var start = time.Date(2032, 2, 28, 22, 30, 0, 123456789, time.UTC)

func restart(t *testing.T, s State) State {
	t.Helper()
	if err := s.Validate(); err != nil {
		t.Fatalf("invalid result %+v: %v", s, err)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := json.Unmarshal(data, &restored); err != nil || restored != s || restored.Validate() != nil {
		t.Fatalf("failed to restore %s: %+v, %v", data, restored, err)
	}
	return restored
}

func checkDeadline(t *testing.T, s State, now time.Time, delay time.Duration) {
	t.Helper()
	due := now.Add(delay)
	if !s.LastCheck.Equal(now) || !s.NextDue.Equal(due) || s.Due(due.Add(-1)) || !s.Due(due) || !s.Due(due.Add(1)) {
		t.Fatalf("at %s expected deadline %s, got %+v", now, due, s)
	}
}

func TestDailyCadenceAndCrashRecovery(t *testing.T) {
	empty := restart(t, State{})
	if !empty.Due(start) || empty.Expedite(start) != empty {
		t.Fatal("first check must be immediately eligible")
	}
	local := start.In(time.FixedZone("Other", -5*60*60))
	queued := restart(t, empty.Complete(local, "queued"))
	checkDeadline(t, queued, start, time.Hour)
	if !queued.LastSuccess.IsZero() || queued.Failures != 0 || queued.Reason != "queued" {
		t.Fatalf("admission invented a result: %+v", queued)
	}
	ready := restart(t, queued.Complete(local.Add(time.Minute), "refreshed"))
	checkDeadline(t, ready, start.Add(time.Minute), 24*time.Hour)
	if ready.LastSuccess != start.Add(time.Minute) || ready.Reason != "refreshed" {
		t.Fatalf("wrong UTC success %+v", ready)
	}
	current := restart(t, ready.Complete(ready.NextDue, "current"))
	checkDeadline(t, current, ready.NextDue, 24*time.Hour)
	if current.LastSuccess != current.LastCheck || current.Reason != "current" {
		t.Fatalf("wrong unchanged result %+v", current)
	}
	if empty != (State{}) || ready.LastCheck != start.Add(time.Minute) || queued.NextDue != start.Add(time.Hour) {
		t.Fatal("a transition mutated an earlier snapshot")
	}
}

func TestAdminCancellationWaitsADayWithoutClaimingSuccess(t *testing.T) {
	now := start.Add(48 * time.Hour)
	failed := State{}.Complete(start, "current").Complete(start.Add(24*time.Hour), "storage")
	for _, prior := range []State{{}, failed} {
		queued := prior.Complete(now.Add(-time.Minute), "queued")
		stopped := restart(t, queued.Complete(now, "canceled"))
		checkDeadline(t, stopped, now, 24*time.Hour)
		if stopped.Reason != "canceled" || stopped.LastSuccess != prior.LastSuccess || stopped.Failures != prior.Failures {
			t.Fatalf("cancellation changed prior results %+v", stopped)
		}
		if stopped.Expedite(now.Add(-1)) != stopped || stopped.Expedite(now) != stopped {
			t.Fatal("an earlier edit overrode cancellation")
		}
		edit := now.Add(time.Hour)
		early := restart(t, stopped.Expedite(edit))
		expected := stopped
		expected.NextDue = edit.Add(5 * time.Minute)
		if early != expected || early.Expedite(edit.Add(time.Minute)) != early {
			t.Fatalf("a subsequent edit should only shorten the deadline %+v", early)
		}
		next := restart(t, stopped.Complete(stopped.NextDue, "unavailable"))
		checkDeadline(t, next, stopped.NextDue, (15*time.Minute)<<prior.Failures)
	}
}

func TestBackoffSurvivesNeutralWorkAndRestarts(t *testing.T) {
	s := State{}.Complete(start, "current")
	for i, minutes := range []int{15, 30, 60, 120, 240, 360, 360, 360} {
		now := s.NextDue
		reason := []string{"unavailable", "incomplete", "storage"}[i%3]
		s = restart(t, s.Complete(now, reason))
		checkDeadline(t, s, now, time.Duration(minutes)*time.Minute)
		if s.Reason != reason || s.Failures != i+1 || s.LastSuccess != start {
			t.Fatalf("lost failure history %+v", s)
		}
		if s.Expedite(now.Add(time.Minute)) != s {
			t.Fatal("an edit bypassed error backoff")
		}
		for _, step := range []struct {
			reason string
			delay  time.Duration
		}{{"busy", 5 * time.Minute}, {"queued", time.Hour}} {
			now = s.NextDue
			s = restart(t, s.Complete(now, step.reason))
			checkDeadline(t, s, now, step.delay)
			if s.Reason != step.reason || s.Failures != i+1 || s.LastSuccess != start || s.Expedite(now) != s {
				t.Fatalf("neutral work lost state %+v", s)
			}
		}
	}
	for _, reason := range []string{"current", "refreshed"} {
		recovered := restart(t, s.Complete(s.NextDue, reason))
		if recovered.Failures != 0 || recovered.LastSuccess != s.NextDue {
			t.Fatalf("did not reset failures %+v", recovered)
		}
		retry := restart(t, recovered.Complete(recovered.NextDue, "storage"))
		checkDeadline(t, retry, recovered.NextDue, 15*time.Minute)
	}
	s.Failures = math.MaxInt
	s = restart(t, s.Complete(s.NextDue, "arbitrary diagnostic"))
	if s.Reason != "unavailable" || s.Failures != math.MaxInt || s.NextDue.Sub(s.LastCheck) != 6*time.Hour {
		t.Fatalf("unexpected outcome escaped bounds %+v", s)
	}
}

func TestExpediteKeepsTheEarliestDeadline(t *testing.T) {
	for _, reason := range []string{"current", "refreshed"} {
		s := State{}.Complete(start, reason)
		edit := start.Add(2 * time.Hour)
		early := restart(t, s.Expedite(edit.In(time.FixedZone("Other", 3600))))
		if early.NextDue != edit.Add(5*time.Minute) || early.LastCheck != start || early.LastSuccess != start || early.Reason != reason {
			t.Fatalf("expedite changed history %+v", early)
		}
		for _, at := range []time.Time{edit, edit.Add(time.Second), early.NextDue, early.NextDue.Add(time.Hour)} {
			if early.Expedite(at) != early {
				t.Fatalf("changed the deadline on edit at %s", at)
			}
		}
		if s.Expedite(s.NextDue.Add(-time.Minute)) != s {
			t.Fatal("postponed an imminent check")
		}
		// A backwards clock must not put a deadline before the last observation.
		early = restart(t, s.Expedite(start.Add(-time.Hour)))
		checkDeadline(t, early, start, 5*time.Minute)
		later := restart(t, early.Complete(start.Add(-time.Minute), "incomplete"))
		checkDeadline(t, later, start, 15*time.Minute)
	}
}

func TestInvalidStoredSchedules(t *testing.T) {
	current := State{}.Complete(start, "current")
	cases := []func(*State){
		func(s *State) { s.Reason = "" },
		func(s *State) { s.Reason = "CURRENT" },
		func(s *State) { s.Reason = "future" },
		func(s *State) { s.Failures = 1 },
		func(s *State) { s.LastCheck = time.Time{} },
		func(s *State) { s.LastSuccess = time.Time{} },
		func(s *State) { s.LastSuccess = start.Add(-1) },
		func(s *State) { s.LastSuccess = start.Add(1) },
		func(s *State) { s.NextDue = time.Time{} },
		func(s *State) { s.NextDue = start.Add(5*time.Minute - 1) },
		func(s *State) { s.NextDue = start.Add(24*time.Hour + 1) },
		func(s *State) { s.NextDue = s.NextDue.In(time.FixedZone("Non-UTC", 3600)) },
		func(s *State) { *s = State{}.Complete(time.Date(9999, 12, 31, 12, 0, 0, 0, time.UTC), "current") },
		func(s *State) { s.Reason = "busy" },
		func(s *State) { s.Reason = "queued" },
		func(s *State) { *s = s.Complete(start, "canceled"); s.NextDue = start.Add(5*time.Minute - 1) },
		func(s *State) { *s = s.Complete(start, "canceled"); s.NextDue = s.NextDue.Add(1) },
		func(s *State) { *s = s.Complete(start, "queued"); s.Failures = -1 },
		func(s *State) { *s = s.Complete(start, "storage"); s.Failures = 0 },
		func(s *State) { *s = s.Complete(start, "incomplete"); s.NextDue = s.NextDue.Add(-1) },
		func(s *State) { *s = s.Complete(start, "unavailable"); s.NextDue = s.NextDue.Add(1) },
	}
	for i, change := range cases {
		bad := current
		change(&bad)
		if err := bad.Validate(); !errors.Is(err, ErrState) {
			t.Fatalf("case %d accepted invalid state %+v", i, bad)
		}
	}
}

func TestNeedsRefreshUsesOnlyLiveProjectProofs(t *testing.T) {
	const week = 7 * 24 * time.Hour
	head := strings.Repeat("a", 40)
	other := strings.Repeat("b", 40)
	note := func(status string, org bool, pin string, verified, expires time.Time) memory.Entry {
		return memory.Entry{Input: memory.Input{Org: org}, Status: status, VerifiedAt: verified,
			BaseSHA: pin, ConfirmedAt: start.Add(-week), ExpiresAt: expires}
	}
	later := start.Add(week)
	live := note(memory.Active, false, head, start, later)
	policy := note(memory.Active, true, "", start.Add(-2*week), later)
	for _, tc := range []struct {
		name string
		row  memory.Entry
		want bool
	}{
		{"same revision", live, false},
		{"renewal approaching", note(memory.Active, false, head, start, start.Add(1)), false},
		{"pending", note(memory.Pending, false, "", time.Time{}, later), true},
		{"pending expired", note(memory.Pending, false, "", time.Time{}, start), false},
		{"different revision", note(memory.Active, false, other, start, later), true},
		{"missing pin", note(memory.Active, false, "", start, later), true},
		{"missing check", note(memory.Active, false, head, time.Time{}, later), true},
		{"future check", note(memory.Active, false, head, start.Add(1), later), true},
		{"before deadline", note(memory.Active, false, head, start.Add(-week+1), later), false},
		{"at deadline", note(memory.Active, false, head, start.Add(-week), later), true},
		{"after deadline", note(memory.Active, false, head, start.Add(-week-1), later), true},
		{"expiry overrides deadline", note(memory.Active, false, other, start.Add(-week), start), false},
		{"stale", note(memory.Stale, false, other, time.Time{}, later), false},
		{"expired", note(memory.Expired, false, other, time.Time{}, later), false},
		{"shared policy", policy, false},
		{"shared pending", note(memory.Pending, true, "", time.Time{}, later), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []memory.Entry{policy, live, tc.row}
			before, _ := json.Marshal(entries)
			if got := NeedsRefresh(entries, start, head); got != tc.want {
				t.Fatalf("refresh = %t, want %t", got, tc.want)
			}
			after, _ := json.Marshal(entries)
			if string(before) != string(after) {
				t.Fatal("changed a note while planning")
			}
		})
	}
	if NeedsRefresh(nil, start, head) || NeedsRefresh([]memory.Entry{policy}, start, "") ||
		!NeedsRefresh([]memory.Entry{live}, start, "") {
		t.Fatal("a missing revision matters only for active project proofs")
	}
}

func TestOldestProofMatchesFullHealthAcrossMixedScopes(t *testing.T) {
	head := strings.Repeat("a", 40)
	threshold := start.Add(-7 * 24 * time.Hour)
	row := func(verified time.Time) memory.Entry {
		return memory.Entry{Status: memory.Active, BaseSHA: head, VerifiedAt: verified, ExpiresAt: start.Add(time.Hour)}
	}
	shared, expired, stale := row(threshold), row(threshold), row(threshold)
	shared.Org, shared.BaseSHA = true, ""
	expired.ExpiresAt = start
	stale.Status = memory.Stale
	variants := []memory.Entry{row(start), row(threshold.Add(1)), row(threshold), row(threshold.Add(-1)),
		row(time.Time{}), shared, expired, stale}
	// Compare every four-entry ordering against the complete health summary.
	for _, a := range variants {
		for _, b := range variants {
			for _, c := range variants {
				for _, d := range variants {
					entries := []memory.Entry{a, b, c, d}
					want := memory.Health(entries, start).VerificationDue > 0
					if NeedsRefresh(entries, start, head) != want {
						t.Fatalf("verification deadline disagrees with health on %+v", entries)
					}
				}
			}
		}
	}
}

// Exercise the full saved-note limits, including 1,024 distinct evidence
// paths. Neither the input generation nor storage I/O belongs in the timing.
func BenchmarkNeedsRefresh(b *testing.B) {
	head := strings.Repeat("a", 40)
	notes := make([]memory.Entry, 2*memory.MaxEntries)
	for i := range notes {
		e := &notes[i]
		e.Status, e.ConfirmedAt, e.VerifiedAt = memory.Active, start, start
		e.ExpiresAt = start.Add(30 * 24 * time.Hour)
		e.Org = i >= memory.MaxEntries
		if !e.Org {
			e.BaseSHA = head
			for j := range memory.MaxPaths {
				e.Paths = append(e.Paths, fmt.Sprintf("module%d/file%d.go", i, j))
			}
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if NeedsRefresh(notes, start, head) {
			b.Fatal("unexpected work for a fully checked project")
		}
	}
}
