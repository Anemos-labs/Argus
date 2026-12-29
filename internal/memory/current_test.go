package memory

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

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
