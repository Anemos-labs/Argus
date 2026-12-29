package memory

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLegacyRenewalAcrossClockRollback(t *testing.T) {
	s := newStore(t)
	origin := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	now := origin
	s.now = func() time.Time { return now }
	// Captured schema, independent of the current encoder. The first and
	// third decisions have exactly the same public representation.
	const legacy = `{
	  "version":1,"installation":17,"target":"grove","entries":[{
	    "id":"o_00000000000000000000000000000001",
	    "text":"Check the totals","paths":[],"org":true,"ttlDays":1,
	    "status":"active","reason":"",
	    "createdAt":"2026-03-01T00:00:00Z","confirmedAt":"2026-03-01T00:00:00Z",
	    "verifiedAt":"2026-03-01T00:00:00Z","expiresAt":"2026-03-02T00:00:00Z"
	  }]
	}`
	path := dataPath(t, s, project, true)
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	first := validate(t, s, project, "", sha)
	e := list(t, s, project)[0]
	before, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != legacy {
		t.Fatal("ordinary reads rewrote a v1 policy")
	}
	for _, instant := range []time.Time{origin.Add(time.Minute), origin} {
		now = instant
		if _, err := s.Reconfirm(project, e.ID); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	reopened.now = s.now
	after, err := json.Marshal(list(t, reopened, project)[0])
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("internal counter altered the public record or confirmation times")
	}
	last := validate(t, reopened, project, "", sha)
	if first.Context != last.Context || last.Included != 1 {
		t.Fatal("renewal altered prompt contents")
	}
	expectCurrent(t, reopened, project, sha, first, false)
	expectCurrent(t, reopened, project, sha, last, true)
	if err := reopened.Revoke(project, e.ID); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path); err != nil || bytes.Contains(raw, []byte(e.ID)) {
		t.Fatal("revoked policy left a renewal counter")
	}
}

func TestInvalidRenewalCounters(t *testing.T) {
	s := newStore(t)
	e := add(t, s, project, Input{Text: "Check the totals", Org: true})
	path := dataPath(t, s, project, true)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, counters := range []map[string]uint64{{"missing": 1}, {e.ID: 0}, {e.ID: ^uint64(0)}} {
		doc.Renewals = counters
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Reconfirm(project, e.ID); !errors.Is(err, ErrStorage) {
			t.Fatalf("accepted invalid or exhausted renewal counters: %v", err)
		}
		if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, data) {
			t.Fatal("failed renewal changed a record")
		}
	}
}

func expectCurrent(t *testing.T, s *Store, sc Scope, sha string, r Result, want bool) {
	t.Helper()
	if got, err := s.Current(sc, sha, r); err != nil || got != want {
		t.Fatalf("publication status %t, want %t, err %v", got, want, err)
	}
}

func TestCurrentBindsScopeRevisionAndOriginalNotes(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	base := commit(t, dir, map[string]string{"source": "first", "test": "first"})
	next := commit(t, dir, map[string]string{"test": "changed"})
	now := time.Date(2026, 1, 5, 6, 7, 8, 0, time.UTC)
	s.now = func() time.Time { return now }
	expectCurrent(t, s, project, base, validate(t, s, project, dir, base), true)
	p := add(t, s, project, Input{Text: "prior assertion", Paths: []string{"source", "test"}})
	org := add(t, s, project, Input{Text: "shared policy", Org: true})
	r, err := s.ValidateFor(t.Context(), project, dir, base, []string{"test"})
	if err != nil || r.Included != 2 || r.FocusedIncluded != 1 {
		t.Fatal("expected one project note and one shared policy")
	}
	expectCurrent(t, s, project, base, r, true)
	expectCurrent(t, s, project, next, r, false)
	sibling := Scope{Installation: project.Installation, RepositoryID: 24, Repo: "Grove/fig"}
	expectCurrent(t, s, sibling, base, r, false)
	other := add(t, s, sibling, Input{Text: "sibling", Paths: []string{"test"}})
	unrelated := add(t, s, project, Input{Text: "new", Paths: []string{"source"}})
	now = now.Add(2 * time.Hour)
	// Refresh timestamps and activate a note outside the original prompt.
	validate(t, s, project, dir, base)
	expectCurrent(t, s, project, base, r, true)
	if err := s.Revoke(sibling, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(project, unrelated.ID); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, s, project, base, r, true)
	if _, err := s.Reconfirm(project, p.ID); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, s, project, base, r, false)
	renewed := validate(t, s, project, dir, base)
	expectCurrent(t, s, project, base, r, false)
	expectCurrent(t, s, project, base, renewed, true)
	if err := s.Revoke(sibling, org.ID); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, s, project, base, renewed, false)
	onlyProject := validate(t, s, project, dir, base)
	if changed := validate(t, s, project, dir, next); changed.Stale != 1 {
		t.Fatal("a newly changed dependency must invalidate the note")
	}
	expectCurrent(t, s, project, base, onlyProject, false)
}

func TestCurrentRejectsExpiredReplayedOrTamperedInput(t *testing.T) {
	s := newStore(t)
	now := time.Date(2026, 2, 7, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	sha := strings.Repeat("a", 40)
	note := add(t, s, project, Input{Org: true, Text: "policy", TTLDays: 1})
	r := validate(t, s, project, "", sha)
	expectCurrent(t, s, project, sha, r, true)
	// Shared policies may be visible from a sibling, but the original
	// publication still belongs to one exact project and one revision.
	sibling := Scope{Installation: project.Installation, RepositoryID: 99, Repo: "grove/pear"}
	expectCurrent(t, s, sibling, sha, r, false)
	expectCurrent(t, s, project, strings.Repeat("b", 40), r, false)
	if _, err := s.Current(project, "HEAD", r); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted a mutable ref")
	}
	if _, err := s.Current(Scope{}, sha, r); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted an empty scope")
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), note.ID) || strings.Contains(string(raw), "policy") {
		t.Fatal("sensitive publication data entered history")
	}
	var replay Result
	if err := json.Unmarshal(raw, &replay); err != nil {
		t.Fatal(err)
	}
	if summary := r.Summary(); summary != replay || summary != summary.Summary() {
		t.Fatal("run summary must retain exactly the public counters")
	}
	expectCurrent(t, s, project, sha, r.Summary(), false)
	expectCurrent(t, s, project, sha, r, true)
	expectCurrent(t, s, project, sha, replay, false)
	modified := r
	modified.Context += "extra"
	expectCurrent(t, s, project, sha, modified, false)
	modified = r
	modified.Included++
	expectCurrent(t, s, project, sha, modified, false)
	now = note.ExpiresAt.Add(-time.Nanosecond)
	expectCurrent(t, s, project, sha, r, true)
	now = note.ExpiresAt
	expectCurrent(t, s, project, sha, r, false)
	if err := os.WriteFile(dataPath(t, s, project, true), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Current(project, sha, r); ok || !errors.Is(err, ErrStorage) {
		t.Fatalf("unreadable confirmation returned %t, %v", ok, err)
	}
}

func TestCurrentIgnoresOmittedNotesOnly(t *testing.T) {
	s := newStore(t)
	now := time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	sha := strings.Repeat("a", 40)
	var ids []string
	for range 10 {
		e := add(t, s, project, Input{Org: true, Text: strings.Repeat("x", 1000)})
		ids = append(ids, e.ID)
		now = now.Add(time.Second)
	}
	r := validate(t, s, project, "", sha)
	if r.Included >= len(ids) || r.Included == 0 {
		t.Fatal("fixture must exceed the context budget")
	}
	if _, err := s.Reconfirm(project, ids[0]); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, s, project, sha, r, true)
	if err := s.Revoke(project, ids[0]); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, s, project, sha, r, true)
	if err := s.Revoke(project, ids[len(ids)-1]); err != nil {
		t.Fatal(err)
	}
	// Identical text from another policy must not stand in for a revoked ID.
	expectCurrent(t, s, project, sha, r, false)
}
