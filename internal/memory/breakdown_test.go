package memory

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExplainHealthWindows(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		duration time.Duration
		window   HealthWindows
	}{
		{0, HealthWindows{WithinDay: 1}},
		{day, HealthWindows{WithinDay: 1}},
		{day + time.Nanosecond, HealthWindows{OneToSevenDays: 1}},
		{7 * day, HealthWindows{OneToSevenDays: 1}},
		{7*day + time.Nanosecond, HealthWindows{SevenToThirtyDays: 1}},
		{30 * day, HealthWindows{SevenToThirtyDays: 1}},
		{30*day + time.Nanosecond, HealthWindows{OverThirtyDays: 1}},
		{-time.Nanosecond, HealthWindows{Unknown: 1}},
	} {
		entry := Entry{Status: Active, ConfirmedAt: now.Add(-tc.duration), ExpiresAt: now.Add(tc.duration)}
		got := ExplainHealth([]Entry{entry}, now)
		want := HealthGroup{ConfirmationAge: tc.window}
		if tc.duration > 0 {
			want.Active, want.ActiveExpiry = 1, tc.window
		} else {
			want.Expired = 1
		}
		if got != (HealthBreakdown{Project: want}) {
			t.Errorf("duration %v: got %+v, want project %+v", tc.duration, got, want)
		}
	}
	undated := Entry{Status: Pending, ExpiresAt: now.Add(day)}
	if got := ExplainHealth([]Entry{undated}, now); got.Project.ConfirmationAge.Unknown != 1 {
		t.Fatal("missing confirmation date treated as a known age")
	}
	if ExplainHealth(nil, now) != (HealthBreakdown{}) {
		t.Fatal("nonempty chart without visible records")
	}
}

func TestExplainHealthCountsOnly(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 4, 21, 12, 0, 0, 0, time.UTC)
	first := Entry{
		Input: Input{Text: "sample", Paths: []string{"example"}, TTLDays: 30},
		ID:    "sample-id", Status: Stale, Reason: "changed", ChangedPaths: []string{"example"},
		ConfirmedAt: now.Add(-2 * day), ExpiresAt: now.Add(28 * day), CheckedSHA: strings.Repeat("a", 40),
	}
	later := first
	later.ID, later.Reason = "other-id", "missing"
	later.VerifiedAt, later.BaseSHA = now.Add(-day), strings.Repeat("b", 40)
	later.Evidence = []Evidence{{Path: "example", Mode: "100755", Blob: strings.Repeat("c", 40)}}
	agedOut := later
	agedOut.ConfirmedAt, agedOut.ExpiresAt = now.Add(-30*day), now
	entries := []Entry{
		first, later, agedOut,
		{Status: Active, ConfirmedAt: now.Add(-2 * day), ExpiresAt: now.Add(8 * day)},
		{Status: Pending, ConfirmedAt: now, ExpiresAt: now.Add(day)},
		{Input: Input{Org: true}, Status: Active, ConfirmedAt: now.Add(-30 * day), ExpiresAt: now.Add(day)},
		{Input: Input{Org: true}, Status: Expired, ConfirmedAt: now.Add(-60 * day), ExpiresAt: now.Add(-30 * day)},
	}
	before, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	got := ExplainHealth(entries, now)
	p, o := got.Project, got.Policies
	if h := Health(entries, now); h.Active != p.Active+o.Active || h.Pending != p.Pending+o.Pending ||
		h.Stale != p.Stale+o.Stale || h.Expired != p.Expired+o.Expired || h.Shared != o.Active+o.Expired {
		t.Fatalf("summary %+v does not reconcile with breakdown %+v", h, got)
	}
	after, err := json.Marshal(entries)
	if err != nil || string(before) != string(after) {
		t.Fatal("rendering changed the supplied snapshot")
	}
	// Assert the count-only wire format, including zeros. Free-form reason
	// strings deliberately disagree with what the saved proof establishes.
	const expected = `{
	  "project": {
	    "active":1,"pending":1,"stale":2,"expired":1,
	    "confirmationAge":{"withinDay":1,"oneToSevenDays":3,"sevenToThirtyDays":1,"overThirtyDays":0,"unknown":0},
	    "activeExpiry":{"withinDay":0,"oneToSevenDays":0,"sevenToThirtyDays":1,"overThirtyDays":0,"unknown":0}
	  },
	  "policies": {
	    "active":1,"pending":0,"stale":0,"expired":1,
	    "confirmationAge":{"withinDay":0,"oneToSevenDays":0,"sevenToThirtyDays":1,"overThirtyDays":1,"unknown":0},
	    "activeExpiry":{"withinDay":1,"oneToSevenDays":0,"sevenToThirtyDays":0,"overThirtyDays":0,"unknown":0}
	  },
	  "staleReasons":{"unavailableAtFirstCheck":1,"changedOrUnavailableAfterPin":1}
	}`
	raw, err := json.Marshal(got)
	var actual, want any
	if err != nil || json.Unmarshal(raw, &actual) != nil || json.Unmarshal([]byte(expected), &want) != nil ||
		!reflect.DeepEqual(actual, want) {
		t.Fatalf("unexpected chart JSON %s", raw)
	}
	// Losing granular information such as old modes and changed path names
	// cannot change the reasons, including for a legacy record.
	for i := range entries {
		entries[i].Reason = ""
		entries[i].ChangedPaths = nil
		entries[i].Evidence = nil
	}
	if ExplainHealth(entries, now) != got {
		t.Fatal("chart inferred a specific change from unsupported metadata")
	}
}

func BenchmarkExplainHealth(b *testing.B) {
	now := time.Date(2026, 4, 21, 12, 0, 0, 0, time.UTC)
	entries := make([]Entry, 2*MaxEntries)
	for i := range entries {
		e := &entries[i]
		e.Org = i >= MaxEntries
		e.Status = Active
		e.ConfirmedAt = now.Add(-time.Duration(i%45) * 24 * time.Hour)
		e.ExpiresAt = e.ConfirmedAt.Add(30 * 24 * time.Hour)
		if !e.Org {
			e.Status = [...]string{Active, Stale, Pending}[i%3]
			if e.Status == Stale && i%2 == 0 {
				e.VerifiedAt = e.ConfirmedAt
			}
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		ExplainHealth(entries, now)
	}
}

func TestExplainHealthScopedSnapshots(t *testing.T) {
	s := newStore(t)
	now := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	sibling := Scope{Installation: 17, RepositoryID: 24, Repo: "grove/pear"}
	add(t, s, project, Input{Text: "one", Paths: []string{"p"}})
	add(t, s, project, Input{Text: "two", Paths: []string{"q"}})
	add(t, s, sibling, Input{Text: "sibling", Paths: []string{"p"}})
	add(t, s, sibling, Input{Text: "shared", Org: true, TTLDays: 1})
	for _, tc := range []struct {
		scope             Scope
		project, policies int
	}{
		{project, 2, 1},
		{sibling, 1, 1},
		{Scope{Installation: 17, RepositoryID: 23, Repo: "GROVE/renamed"}, 2, 1},
		{Scope{Installation: 17, RepositoryID: 25, Repo: "Grove/olive"}, 0, 1},
		{Scope{Installation: 17, Repo: "Grove/olive"}, 0, 1},
		{Scope{Installation: 17, RepositoryID: 23, Repo: "forest/olive"}, 0, 0},
		{Scope{Installation: 18, RepositoryID: 23, Repo: "Grove/olive"}, 0, 0},
	} {
		entries := list(t, s, tc.scope)
		want := HealthBreakdown{
			Project: HealthGroup{Pending: tc.project, ConfirmationAge: HealthWindows{WithinDay: tc.project}},
			Policies: HealthGroup{
				Active: tc.policies, ConfirmationAge: HealthWindows{WithinDay: tc.policies},
				ActiveExpiry: HealthWindows{WithinDay: tc.policies},
			},
		}
		if got := ExplainHealth(entries, now); got != want {
			t.Fatalf("unexpected chart for %v: %+v", tc.scope, got)
		}
		want.Policies.ActiveExpiry = HealthWindows{}
		want.Policies.Active, want.Policies.Expired = 0, tc.policies
		if got := ExplainHealth(entries, now.Add(24*time.Hour)); got != want {
			t.Fatalf("unexpected policy expiration for %v: %+v", tc.scope, got)
		}
		if !reflect.DeepEqual(entries, list(t, s, tc.scope)) {
			t.Fatal("a future view modified this scope")
		}
	}
}
