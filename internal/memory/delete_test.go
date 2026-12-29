package memory

import (
	"errors"
	"os"
	"testing"
)

func TestRemoveProjectIdentityAndSharedPolicies(t *testing.T) {
	s := newStore(t)
	p := add(t, s, project, Input{Text: "target", Paths: []string{"file"}})
	org := add(t, s, project, Input{Text: "owner policy", Org: true})
	others := []Scope{
		{Installation: project.Installation, Repo: project.Repo, RepositoryID: 24},
		{Installation: project.Installation, Repo: "Another/olive", RepositoryID: project.RepositoryID},
		{Installation: 25, Repo: project.Repo, RepositoryID: project.RepositoryID},
		{Installation: project.Installation, Repo: project.Repo},
	}
	for _, sc := range others {
		add(t, s, sc, Input{Text: "unrelated", Paths: []string{"path"}})
	}
	for _, invalid := range []Scope{{}, others[3], {Installation: -1, Repo: project.Repo, RepositoryID: 1}} {
		if err := s.RemoveProject(invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid scope %+v", invalid)
		}
	}
	if entries := list(t, s, project); len(entries) != 2 || entries[0].ID != p.ID {
		t.Fatal("invalid removal changed the target")
	}
	renamed := project
	renamed.Repo = "grove/renamed"
	for range 2 {
		if err := s.RemoveProject(renamed); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(dataPath(t, s, project, false)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("project storage key remains")
	}
	if entries := list(t, s, project); len(entries) != 1 || entries[0].ID != org.ID {
		t.Fatal("removed shared policy or retained project data")
	}
	for _, sc := range others {
		if entries := list(t, s, sc); len(entries) == 0 || entries[0].Text != "unrelated" {
			t.Fatalf("cross-scope removal: %+v", sc)
		}
	}
}

func TestRemoveProjectRejectsMisdirectedFile(t *testing.T) {
	s := newStore(t)
	other := Scope{Installation: 23, Repo: "Fixture/other", RepositoryID: 1}
	add(t, s, other, Input{Text: "unrelated", Paths: []string{"file"}})
	src := dataPath(t, s, other, false)
	target := dataPath(t, s, project, false)
	if err := os.Link(src, target); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveProject(project); !errors.Is(err, ErrStorage) {
		t.Fatalf("misdirected project removed: %v", err)
	}
	if _, err := os.Lstat(target); err != nil {
		t.Fatal("removed a record with a foreign identity")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, target); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveProject(project); !errors.Is(err, ErrStorage) {
		t.Fatalf("symlink accepted: %v", err)
	}
	if len(list(t, s, other)) != 1 {
		t.Fatal("foreign note disappeared")
	}
}
