package memoryproof

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/memory"
)

var project = memory.Scope{Installation: 41, RepositoryID: 303, Repo: "Atrium/Clock"}

func open(t *testing.T, dir string) *memory.Store {
	t.Helper()
	s, err := memory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func add(t *testing.T, s *memory.Store, scope memory.Scope, in memory.Input) memory.Entry {
	t.Helper()
	entry, err := s.Add(scope, in)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func list(t *testing.T, s *memory.Store, scope memory.Scope) map[string]memory.Entry {
	t.Helper()
	entries, err := s.List(scope)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]memory.Entry, len(entries))
	for _, entry := range entries {
		if _, duplicate := out[entry.Text]; duplicate {
			t.Fatalf("duplicate fixture note %q", entry.Text)
		}
		out[entry.Text] = entry
	}
	return out
}

func validate(t *testing.T, s *memory.Store, scope memory.Scope, h history, branch string) memory.Result {
	t.Helper()
	r, err := s.ValidateFor(t.Context(), scope, h.dir, h.tips[branch], nil)
	if err != nil {
		t.Fatalf("validate %s: %v", branch, err)
	}
	return r
}

func current(t *testing.T, s *memory.Store, scope memory.Scope, sha string, r memory.Result, want bool) {
	t.Helper()
	if got, err := s.Current(scope, sha, r); err != nil || got != want {
		t.Fatalf("publication for %v at %s: got %v, want %v, err %v", scope, sha, got, want, err)
	}
}

// These small fixtures are designed to fit completely. A missing, duplicated
// or extra record fails the check even if the aggregate counters look right.
func expectPrompt(t *testing.T, r memory.Result, names ...string) {
	t.Helper()
	if r.Active != len(names) || r.Included != len(names) || len(r.Context) > 8192 {
		t.Fatalf("wanted %d complete active records, got %+v", len(names), r.Summary())
	}
	if len(names) == 0 {
		if r.Context != "" {
			t.Fatal("unexpected context with no eligible notes")
		}
		return
	}
	_, body, ok := strings.Cut(r.Context, "\n")
	var records []struct{ Text string }
	if !ok || json.Unmarshal([]byte(body), &records) != nil {
		t.Fatal("expected a complete JSON array of prompt records")
	}
	got := make([]string, len(records))
	for i, rec := range records {
		got[i] = rec.Text
	}
	slices.Sort(got)
	want := slices.Clone(names)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("prompt contained %v, want %v", got, want)
	}
}

func claims() map[string][]string {
	notes := map[string][]string{"eight": paths}
	for mask := 1; mask < 1<<6; mask++ {
		name := fmt.Sprintf("claim-%02d", mask)
		for bit, path := range paths[:6] {
			if mask&(1<<bit) != 0 {
				notes[name] = append(notes[name], path)
			}
		}
	}
	return notes
}

// Seed once through Add and Validate. Replay snapshots of the same two
// service-owned files so each branch starts with identical IDs and timestamps.
func snapshotStore(t *testing.T, seed string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !f.Type().IsRegular() {
			t.Fatalf("unexpected fixture store entry %s", f.Name())
		}
		data, err := os.ReadFile(filepath.Join(seed, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f.Name()), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The reference outcomes specify changed path names independently from the
// commit generator. No comparison reads a diff or infers the invalidations
// from a previous memory result.
func TestProofTransitions(t *testing.T) {
	h := newHistory(t)
	seed := filepath.Join(t.TempDir(), "store")
	s := open(t, seed)
	notes := claims()
	var names []string
	for name := range notes {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		e := add(t, s, project, memory.Input{Text: name, Paths: notes[name]})
		if e.Status != memory.Pending || e.BaseSHA != "" || len(e.Evidence) != 0 {
			t.Fatalf("%s became eligible before a check", name)
		}
	}
	add(t, s, project, memory.Input{Text: "policy", Org: true})
	first := validate(t, s, project, h, "initial")
	expectPrompt(t, first, append(names, "policy")...)
	current(t, s, project, h.tips["initial"], first, true)
	pinned := list(t, open(t, seed), project)
	for name, files := range notes {
		n := pinned[name]
		if n.BaseSHA != h.tips["initial"] || len(n.Evidence) != len(files) ||
			n.Status != memory.Active || n.VerifiedAt.IsZero() ||
			n.ExpiresAt.Sub(n.ConfirmedAt) != 30*24*time.Hour {
			t.Fatalf("missing initial proof for %s", name)
		}
		for i, path := range files {
			mode := "100644"
			if path == "f/view" {
				mode = "100755"
			}
			if n.Evidence[i] != (memory.Evidence{Path: path, Mode: mode, Blob: h.blobs[path]}) {
				t.Fatalf("%s did not pin trusted object at %s", name, path)
			}
		}
	}
	for _, scenario := range []struct {
		branch  string
		changed []string
		stale   int
	}{
		{"main", []string{"a/rate", "b/task", "c/spec", "d/table"}, 61},
		{"release", []string{"b/task", "c/spec", "d/table", "e/shape", "f/view"}, 63},
		{"eighth", []string{"y/oracle"}, 1},
		{"unrelated", nil, 0},
	} {
		t.Run(scenario.branch, func(t *testing.T) {
			dir := snapshotStore(t, seed)
			s := open(t, dir)
			current(t, s, project, h.tips["initial"], first, true)
			current(t, s, project, h.tips[scenario.branch], first, false)
			stale := map[string][]string{}
			active := []string{"policy"}
			for name, files := range notes {
				for _, path := range files {
					if slices.Contains(scenario.changed, path) {
						stale[name] = append(stale[name], path)
					}
				}
				if len(stale[name]) == 0 {
					active = append(active, name)
				}
			}
			if len(stale) != scenario.stale {
				t.Fatal("reference table does not match fixture counts")
			}
			// No validations happen between the original and the new tip.
			// A third check sees the original files again in a later commit.
			for _, branch := range []string{scenario.branch, scenario.branch + "-restored"} {
				s = open(t, dir)
				r, err := s.ValidateFor(t.Context(), project, h.dir, h.tips[branch], scenario.changed)
				if err != nil {
					t.Fatal(err)
				}
				expectPrompt(t, r, active...)
				if r.Stale != scenario.stale || r.Expired+r.Pending+r.Focused+r.FocusedIncluded != 0 {
					t.Fatalf("%s: unexpected counters %+v", branch, r.Summary())
				}
				current(t, open(t, dir), project, h.tips[branch], r, true)
				observed := list(t, open(t, dir), project)
				if len(observed) != len(pinned) || !reflect.DeepEqual(observed["policy"], pinned["policy"]) {
					t.Fatalf("%s: project checks changed a policy or lost records", branch)
				}
				for name, old := range pinned {
					if old.Org {
						continue
					}
					n := observed[name]
					if n.ID != old.ID || n.ConfirmedAt != old.ConfirmedAt || n.ExpiresAt != old.ExpiresAt ||
						!slices.Equal(n.Evidence, old.Evidence) || !slices.Equal(n.ChangedPaths, stale[name]) {
						t.Fatalf("%s: %s changed proof or incorrect paths %v, want %v", branch, name, n.ChangedPaths, stale[name])
					}
					if len(stale[name]) > 0 {
						if n.Status != memory.Stale || n.BaseSHA != old.BaseSHA || n.VerifiedAt != old.VerifiedAt ||
							n.CheckedSHA != h.tips[scenario.branch] {
							t.Fatalf("%s: %s lost its last proof or first invalidation", branch, name)
						}
					} else if n.Status != memory.Active || n.BaseSHA != h.tips[branch] || n.CheckedSHA != "" {
						t.Fatalf("%s: %s incorrectly invalidated or unchecked", branch, name)
					}
				}
			}
			t.Logf("64 project notes, %d stale, %d active, one shared policy, two post-change checks", len(stale), len(active)-1)
		})
	}
}

func TestUnavailableRevisionPreservesProof(t *testing.T) {
	h := newHistory(t)
	dir := filepath.Join(t.TempDir(), "store")
	s := open(t, dir)
	add(t, s, project, memory.Input{Text: "project", Paths: paths})
	add(t, s, project, memory.Input{Text: "policy", Org: true})
	first := validate(t, s, project, h, "initial")
	expectPrompt(t, first, "project", "policy")
	before := list(t, s, project)
	for _, tc := range []struct {
		sha string
		err error
	}{
		{"main", memory.ErrInvalid},
		{h.tips["initial"][:12], memory.ErrInvalid},
		{strings.Repeat("0", 40), memory.ErrEvidence},
		{h.blobs["a/rate"], memory.ErrEvidence},
	} {
		r, err := s.ValidateFor(t.Context(), project, h.dir, tc.sha, nil)
		if !errors.Is(err, tc.err) || r != (memory.Result{}) {
			t.Fatalf("revision %s: expected an empty result with %v, got %v", tc.sha, tc.err, err)
		}
		if !reflect.DeepEqual(list(t, open(t, dir), project), before) {
			t.Fatal("failed check altered persisted evidence")
		}
	}
	expectPrompt(t, validate(t, open(t, dir), project, h, "main"), "policy")
	current(t, s, project, h.tips["initial"], first, false)
}

func TestDefaultMovesToDivergentTip(t *testing.T) {
	h := newHistory(t)
	if h.git(t, "", "merge-base", "main", "release") != h.tips["initial"] {
		t.Fatal("the two designated defaults must diverge at the initial revision")
	}
	dir := filepath.Join(t.TempDir(), "store")
	s := open(t, dir)
	add(t, s, project, memory.Input{Text: "rate", Paths: []string{"a/rate"}})
	add(t, s, project, memory.Input{Text: "stable", Paths: []string{"x/cfg"}})
	main := validate(t, s, project, h, "main")
	expectPrompt(t, main, "rate", "stable")
	current(t, s, project, h.tips["release"], main, false)
	for _, branch := range []string{"release", "main"} {
		s = open(t, dir)
		r := validate(t, s, project, h, branch)
		expectPrompt(t, r, "stable")
		entries := list(t, s, project)
		if r.Stale != 1 || entries["rate"].BaseSHA != h.tips["main"] ||
			entries["rate"].CheckedSHA != h.tips["release"] || entries["stable"].BaseSHA != h.tips[branch] {
			t.Fatalf("%s: wrong proof after branch change", branch)
		}
		current(t, s, project, h.tips["main"], main, false)
	}
}
