package memoryproof

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/memory"
)

// Every project intentionally has the same files, commit and proof paths.
// The table declares which project and policy each identity should see.
func TestScopeMatrix(t *testing.T) {
	h := newHistory(t)
	dir := filepath.Join(t.TempDir(), "store")
	s := open(t, dir)
	scope := func(installation, repoID int64, name string) memory.Scope {
		return memory.Scope{Installation: installation, RepositoryID: repoID, Repo: name}
	}
	renamed := scope(41, 303, "ATRIUM/Dial")
	sibling := scope(41, 304, "atrium/Bell")
	offline := scope(41, 0, "atrium/clock")
	rows := []struct {
		scope         memory.Scope
		claim, policy string
	}{
		{project, "clock", "handbook"},
		{scope(41, 303, "atrium/CLOCK"), "clock", "handbook"},
		{renamed, "clock", "handbook"},
		{sibling, "bell", "handbook"},
		{scope(41, 305, "Atrium/Clock"), "recreated", "handbook"},
		{scope(41, 303, "Studio/Clock"), "transferred", "studio"},
		{scope(42, 303, "Atrium/Clock"), "reinstalled", "new-install"},
		{offline, "offline", "handbook"},
		{scope(41, 0, "ATRIUM/Clock"), "offline", "handbook"},
		{scope(41, 0, "Atrium/Dial"), "offline-dial", "handbook"},
	}
	ids := map[string]string{}
	for _, row := range rows {
		if ids[row.claim] == "" {
			ids[row.claim] = add(t, s, row.scope, memory.Input{Text: row.claim, Paths: []string{"a/rate"}}).ID
		}
		if ids[row.policy] == "" {
			ids[row.policy] = add(t, s, row.scope, memory.Input{Text: row.policy, Org: true}).ID
		}
	}
	results := make([]memory.Result, len(rows))
	for i, row := range rows {
		s = open(t, dir)
		results[i] = validate(t, s, row.scope, h, "initial")
		expectPrompt(t, results[i], row.claim, row.policy)
		visible := list(t, s, row.scope)
		if len(visible) != 2 || visible[row.claim].ID != ids[row.claim] || visible[row.policy].ID != ids[row.policy] {
			t.Fatalf("incorrect dashboard records for %+v", row.scope)
		}
		for name, id := range ids {
			if name == row.claim || name == row.policy {
				continue
			}
			if _, err := s.Reconfirm(row.scope, id); !errors.Is(err, memory.ErrNotFound) {
				t.Fatalf("renewed %s outside its scope via %v", name, row.scope)
			}
			if err := s.Revoke(row.scope, id); !errors.Is(err, memory.ErrNotFound) {
				t.Fatalf("revoked %s outside its scope via %v", name, row.scope)
			}
		}
	}
	if err := s.RemoveProject(offline); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal("name-only identity accepted for project removal")
	}
	// Removing through the new repository name must keep the sibling, the
	// newly created replacement, both name-only records and every policy.
	for range 2 {
		if err := s.RemoveProject(renamed); err != nil {
			t.Fatal(err)
		}
	}
	for i, row := range rows {
		current(t, s, row.scope, h.tips["initial"], results[i], row.claim != "clock")
		r := validate(t, s, row.scope, h, "initial")
		if row.claim == "clock" {
			expectPrompt(t, r, "handbook")
		} else {
			expectPrompt(t, r, row.claim, row.policy)
		}
		results[i] = r
	}
	// A shared policy may be revoked through any project in its installation
	// and owner. Other owners and other installations keep their policies.
	if err := s.Revoke(sibling, ids["handbook"]); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir)
	for i, row := range rows {
		current(t, s, row.scope, h.tips["initial"], results[i], row.policy != "handbook")
		r := validate(t, s, row.scope, h, "initial")
		switch {
		case row.policy != "handbook":
			expectPrompt(t, r, row.claim, row.policy)
		case row.claim == "clock":
			expectPrompt(t, r)
		default:
			expectPrompt(t, r, row.claim)
		}
	}
}

func TestReconfirmChangedAndMissingFiles(t *testing.T) {
	h := newHistory(t)
	dir := filepath.Join(t.TempDir(), "store")
	s := open(t, dir)
	pair := add(t, s, project, memory.Input{Text: "price calculation", Paths: []string{"a/rate", "b/task"}})
	moved := add(t, s, project, memory.Input{Text: "example", Paths: []string{"c/spec", "e/shape"}})
	expectPrompt(t, validate(t, s, project, h, "initial"), pair.Text, moved.Text)
	expectPrompt(t, validate(t, s, project, h, "main"))
	for _, prev := range []memory.Entry{pair, moved} {
		e, err := s.Reconfirm(project, prev.ID)
		if err != nil || e.Status != memory.Pending || e.ID != prev.ID || e.Text != prev.Text ||
			!slices.Equal(e.Paths, prev.Paths) || e.BaseSHA != "" || e.CheckedSHA != "" || !e.VerifiedAt.IsZero() ||
			len(e.ChangedPaths) != 0 || len(e.Evidence) != 0 {
			t.Fatalf("incomplete reset for %s, %v", prev.Text, err)
		}
	}
	s = open(t, dir)
	second := validate(t, s, project, h, "main")
	expectPrompt(t, second, pair.Text)
	entries := list(t, s, project)
	if e := entries[moved.Text]; e.Status != memory.Stale || e.BaseSHA != "" || len(e.Evidence) != 0 ||
		e.CheckedSHA != h.tips["main"] || !slices.Equal(e.ChangedPaths, []string{"c/spec"}) {
		t.Fatal("renewing a moved file accepted partial evidence")
	}
	if e := entries[pair.Text]; e.BaseSHA != h.tips["main"] || len(e.Evidence) != 2 ||
		e.Evidence[0].Blob == h.blobs["a/rate"] || e.Evidence[1].Mode != "100755" {
		t.Fatal("human renewal did not collect the changed contents and mode")
	}
	if err := s.Revoke(project, moved.ID); err != nil {
		t.Fatal(err)
	}
	replacement := add(t, s, project, memory.Input{Text: moved.Text, Paths: []string{"c/moved", "e/shape"}})
	if replacement.ID == moved.ID {
		t.Fatal("a replacement reused the revoked note ID")
	}
	fresh := validate(t, s, project, h, "main")
	expectPrompt(t, fresh, pair.Text, moved.Text)
	current(t, s, project, h.tips["main"], second, true)
	// Restoring original files is a fresh change against the new pins.
	restored := validate(t, open(t, dir), project, h, "main-restored")
	expectPrompt(t, restored)
	if restored.Stale != 2 {
		t.Fatal("a revert ignored the operator's newer evidence")
	}
	current(t, s, project, h.tips["main"], fresh, false)
}
