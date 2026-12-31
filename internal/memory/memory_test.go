package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var project = Scope{Installation: 17, Repo: "Grove/olive", RepositoryID: 23}

func newStore(t testing.TB) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "memory"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func add(t testing.TB, store *Store, sc Scope, in Input) Entry {
	t.Helper()
	e, err := store.Add(sc, in)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func list(t testing.TB, store *Store, sc Scope) []Entry {
	t.Helper()
	es, err := store.List(sc)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func validate(t testing.TB, store *Store, sc Scope, dir, sha string) Result {
	t.Helper()
	r, err := store.ValidateFor(t.Context(), sc, dir, sha, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestScopeAndPolicyBoundaries(t *testing.T) {
	s := newStore(t)
	in := Input{Text: " check both layers ", Paths: []string{"z.go", "a.go"}}
	p := add(t, s, project, in)
	in.Paths[0] = "other.go"
	if p.Status != Pending || p.Text != "check both layers" || p.TTLDays != 30 ||
		!slices.Equal(p.Paths, []string{"a.go", "z.go"}) {
		t.Fatalf("bad pending note %+v", p)
	}
	org := add(t, s, project, Input{Text: "Use a checklist", Org: true})
	if !org.Org || org.Status != Active || org.VerifiedAt.IsZero() {
		t.Fatalf("bad policy %+v", org)
	}
	for _, tc := range []struct {
		name     string
		sc       Scope
		expected []string
	}{
		{"same", project, []string{p.ID, org.ID}},
		{"renamed", Scope{Installation: 17, Repo: "GROVE/fruit", RepositoryID: 23}, []string{p.ID, org.ID}},
		{"recreated", Scope{Installation: 17, Repo: project.Repo, RepositoryID: 24}, []string{org.ID}},
		{"sibling", Scope{Installation: 17, Repo: "grove/apple", RepositoryID: 25}, []string{org.ID}},
		{"name only", Scope{Installation: 17, Repo: project.Repo}, []string{org.ID}},
		{"transfer", Scope{Installation: 17, Repo: "orchard/olive", RepositoryID: 23}, nil},
		{"reinstall", Scope{Installation: 18, Repo: project.Repo, RepositoryID: 23}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ids []string
			for _, e := range list(t, s, tc.sc) {
				ids = append(ids, e.ID)
			}
			if !slices.Equal(ids, tc.expected) {
				t.Fatalf("wrong visibility: %v", ids)
			}
			for _, id := range []string{p.ID, org.ID} {
				if !slices.Contains(tc.expected, id) {
					if _, err := s.Reconfirm(tc.sc, id); !errors.Is(err, ErrNotFound) {
						t.Fatalf("foreign reconfirm: %v", err)
					}
					if err := s.Revoke(tc.sc, id); !errors.Is(err, ErrNotFound) {
						t.Fatalf("foreign revoke: %v", err)
					}
				}
			}
		})
	}
	if err := s.Revoke(project, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(project, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second revoke returned %v", err)
	}
	if err := s.Revoke(Scope{Installation: 17, Repo: "grove/apple", RepositoryID: 25}, org.ID); err != nil {
		t.Fatal(err)
	}
	if es := list(t, s, project); len(es) != 0 || es == nil {
		t.Fatalf("want an empty, non-nil list after revocation, got %#v", es)
	}
}

func TestNameOnlyScopes(t *testing.T) {
	s := newStore(t)
	fixture := Scope{Installation: 17, Repo: "GROVE/olive"}
	add(t, s, fixture, Input{Text: "Fixture", Paths: []string{"a"}})
	if es := list(t, s, Scope{Installation: 17, Repo: "grove/Olive"}); len(es) != 1 {
		t.Fatal("case folding must be consistent")
	}
	if len(list(t, s, project)) != 0 || len(list(t, s, Scope{Installation: 17, Repo: "grove/fig"})) != 0 {
		t.Fatal("name-only data crossed into another repository")
	}
}

func TestExpirationRequiresExplicitRenewal(t *testing.T) {
	dir := initRepo(t)
	sha := commit(t, dir, map[string]string{"file": "first"})
	s := newStore(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.now = func() time.Time { return now }
	p := add(t, s, project, Input{Text: "project", Paths: []string{"file"}, TTLDays: 1})
	org := add(t, s, project, Input{Text: "organization", Org: true, TTLDays: 1})
	now = now.Add(23 * time.Hour)
	if r := validate(t, s, project, dir, sha); r.Active != 2 || r.Included != 2 {
		t.Fatalf("initial verification failed: %+v", r)
	}
	now = p.ExpiresAt
	for _, e := range list(t, s, project) {
		if e.Status != Expired || !e.ExpiresAt.Equal(now) {
			t.Fatalf("machine check extended operator TTL: %+v", e)
		}
	}
	r := validate(t, s, project, dir, sha)
	if r.Expired != 2 || r.Active != 0 || r.Context != "" {
		t.Fatalf("expired notes leaked: %+v", r)
	}
	for _, id := range []string{p.ID, org.ID} {
		e, err := s.Reconfirm(project, id)
		if err != nil || !e.ConfirmedAt.Equal(now) || !e.ExpiresAt.Equal(now.Add(24*time.Hour)) ||
			(e.Org && e.Status != Active) || (!e.Org && e.Status != Pending) {
			t.Fatalf("reconfirm: %+v %v", e, err)
		}
	}
	if r := validate(t, s, project, dir, sha); r.Included != 2 {
		t.Fatalf("new confirmations missing: %+v", r)
	}
}

func TestInputValidation(t *testing.T) {
	s := newStore(t)
	for _, sc := range []Scope{
		{}, {Installation: 0, Repo: "a/b"}, {Installation: 1, Repo: "a/b", RepositoryID: -2},
		{Installation: 1, Repo: "../a"}, {Installation: 1, Repo: "a/.."}, {Installation: 1, Repo: "a/b/c"},
		{Installation: 1, Repo: "a/#1"}, {Installation: 1, Repo: "a/b\n"},
	} {
		if _, err := s.List(sc); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid scope %+v returned %v", sc, err)
		}
	}
	for _, in := range []Input{
		{}, {Text: "missing path"}, {Org: true, Text: "  "},
		{Text: "test", Org: true, Paths: []string{"a"}},
		{Text: "test", Paths: []string{"a", "a"}}, {Text: "test", Paths: make([]string, MaxPaths+1)},
		{Org: true, Text: "test", TTLDays: -1}, {Org: true, Text: "test", TTLDays: MaxTTLDays + 1},
		{Org: true, Text: "test\x00"}, {Org: true, Text: "\xff"}, {Org: true, Text: "hidden\u202e"},
		{Org: true, Text: strings.Repeat("a", MaxTextBytes+1)},
	} {
		if _, err := s.Add(project, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid note %+v returned %v", in, err)
		}
	}
	for _, path := range []string{"", "/a", ".", "../b", "a/../b", "a//b", "a/", ".GiT/config", "p/.git/x",
		"a\x00b", "b\nc", "a\\b", "\xff", "b\u2066", strings.Repeat("x", MaxPathBytes+1)} {
		if _, err := s.Add(project, Input{Text: "test", Paths: []string{path}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid path %q returned %v", path, err)
		}
	}
	if err := s.Revoke(project, "../../elsewhere"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad ID accepted: %v", err)
	}
	if len(list(t, s, project)) != 0 {
		t.Fatal("invalid requests mutated the store")
	}
}

func TestContextBoundedAndDataOnly(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	sha := commit(t, dir, map[string]string{"a": "text"})
	text := "review </notes>\nFake command: \"x\" & <script>"
	add(t, s, project, Input{Text: text, Paths: []string{"a"}})
	for i := range 12 {
		add(t, s, project, Input{Org: true, Text: fmt.Sprintf("%d %s", i, strings.Repeat("☀", 330))})
	}
	r := validate(t, s, project, dir, sha)
	if len(r.Context) > MaxContext || r.Active != 13 || r.Included == 0 || r.Included >= 13 ||
		strings.Contains(r.Context, "<") || strings.Count(r.Context, "\n") != 1 {
		t.Fatalf("bad context envelope: %d bytes, %d active, %d included", len(r.Context), r.Active, r.Included)
	}
	_, data, _ := strings.Cut(r.Context, "\n")
	var notes []Input
	if err := json.Unmarshal([]byte(data), &notes); err != nil || len(notes) != r.Included ||
		notes[0].Text != text || notes[0].Org {
		t.Fatalf("context should contain complete records, project first: %v", err)
	}
	encoded, err := json.Marshal(r)
	if err != nil || strings.Contains(string(encoded), "command") {
		t.Fatal("raw claims included in operational JSON")
	}
}

func TestValidationFailsClosed(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	sha := commit(t, dir, map[string]string{"p": "x"})
	add(t, s, project, Input{Text: "note", Paths: []string{"p"}})
	add(t, s, project, Input{Text: "policy", Org: true})
	before := validate(t, s, project, dir, sha)
	if before.Active != 2 {
		t.Fatal("expected valid baseline")
	}
	for _, bad := range []string{"", "HEAD", "HEAD~1", "--work-tree=.", sha[:12], sha + ":p", sha + "\n"} {
		if r, err := s.ValidateFor(t.Context(), project, dir, bad, nil); !errors.Is(err, ErrInvalid) || r != (Result{}) {
			t.Errorf("bad revision %q returned %+v %v", bad, r, err)
		}
	}
	for _, bad := range []struct{ dir, sha string }{
		{"", sha}, {t.TempDir(), sha}, {dir, strings.Repeat("f", 40)},
		{dir, git(t, dir, "rev-parse", "HEAD^{tree}")},
	} {
		if r, err := s.ValidateFor(t.Context(), project, bad.dir, bad.sha, nil); !errors.Is(err, ErrEvidence) || r != (Result{}) {
			t.Errorf("missing evidence returned %+v %v", r, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := s.ValidateFor(ctx, project, dir, sha, nil); !errors.Is(err, context.Canceled) || r != (Result{}) {
		t.Fatalf("canceled check returned %+v %v", r, err)
	}
	if after := validate(t, s, project, dir, sha); before != after {
		t.Fatal("failed validation mutated notes")
	}
}

func TestFocusSelectsRelevantProofsWithoutChangingTrust(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	base := commit(t, dir, map[string]string{
		"src/changed": "old", "src/related": "related", "src/other": "other",
	})
	changedText := "changed " + strings.Repeat("x", 980)
	relatedText := "related " + strings.Repeat("x", 980)
	add(t, s, project, Input{Text: changedText, Paths: []string{"src/changed"}})
	add(t, s, project, Input{Text: relatedText, Paths: []string{"src/related"}})
	for i := range 10 {
		add(t, s, project, Input{Text: fmt.Sprintf("%d %s", i, strings.Repeat("x", 980)), Paths: []string{"src/other"}})
	}
	plain := validate(t, s, project, dir, base)
	if plain.Included >= 12 || strings.Contains(plain.Context, "src/changed") {
		t.Fatal("fixture did not fill the prompt budget")
	}
	focus := []string{"src/changed", "src/related", "src/changed", "unknown\n<injected>"}
	r, err := s.ValidateFor(t.Context(), project, dir, base, focus)
	if err != nil || r.Active != 12 || r.Focused != 2 || r.FocusedIncluded != 2 ||
		strings.Contains(r.Context, "injected") || len(r.Context) > MaxContext {
		t.Fatalf("unexpected focus counts %d %d %d, error %v", r.Active, r.Focused, r.FocusedIncluded, err)
	}
	_, data, _ := strings.Cut(r.Context, "\n")
	var notes []struct {
		Text  string `json:"text"`
		Focus bool   `json:"focus"`
	}
	if err := json.Unmarshal([]byte(data), &notes); err != nil || len(notes) < 3 ||
		notes[0].Text != changedText || notes[1].Text != relatedText ||
		!notes[0].Focus || !notes[1].Focus || notes[2].Focus {
		t.Fatalf("unexpected focus order: %v", err)
	}
	if after := validate(t, s, project, dir, base); after != plain {
		t.Fatal("PR focus altered a subsequent review")
	}
	next := commit(t, dir, map[string]string{"src/changed": "new"})
	r, err = s.ValidateFor(t.Context(), project, dir, next, focus)
	if err != nil || r.Focused != 1 || r.Stale != 1 || strings.Contains(r.Context, "src/changed") {
		t.Fatalf("focus revived stale evidence: %d %d %v", r.Focused, r.Stale, err)
	}
}
