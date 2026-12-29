package bench

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundledCorpus(t *testing.T) {
	all, err := loadCorpus("../../benchmarks/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 24 {
		t.Fatalf("expected at least 24 cases, got %d", len(all))
	}
	if err := validateDiffs(t.Context(), all, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotIsolation(t *testing.T) {
	all, err := loadCorpus("../../benchmarks/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	var first checkout
	for i := 0; i < 2; i++ {
		p, err := prepare(t.Context(), t.TempDir(), all[0])
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = p
		} else if p.base != first.base || p.head != first.head {
			t.Fatal("nondeterministic history")
		}
		if p.base == p.head || len(p.head) != 40 {
			t.Fatal("missing synthetic history")
		}
		if remote, err := p.git(t.Context(), "remote"); err != nil || remote != "" {
			t.Fatal("unexpected remote")
		}
		for _, name := range []string{"case.json", "proof.py", ".proofs", "base", "head"} {
			if _, err := os.Stat(filepath.Join(p.dir, name)); !os.IsNotExist(err) {
				t.Fatalf("unexpected mounted file %s", name)
			}
		}
	}
}

func TestSnapshotRejectsMetadataAndSymlinks(t *testing.T) {
	for _, name := range []string{"AGENTS.md", ".git/config", ".sleipnir/config.json", "symlink", "empty-link", "no text"} {
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			path := filepath.Join(tmp, "src", name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if name == "symlink" || name == "empty-link" {
				if err := os.Symlink("../other", path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(tmp)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if _, _, err := readSnapshot(root, "src"); err == nil {
				t.Fatal("untrusted snapshot accepted")
			}
		})
	}
}

func TestHunkIntersection(t *testing.T) {
	diff := "@@ -1,2 +1,0 @@\n@@ -4 +2 @@ title\n@@ -6,2 +4,3 @@\n"
	for _, tt := range []struct {
		lo, hi int
		want   bool
	}{{1, 1, false}, {2, 2, true}, {3, 3, false}, {4, 6, true}, {6, 6, true}, {7, 9, false}} {
		if overlap(diff, tt.lo, tt.hi) != tt.want {
			t.Errorf("unexpected hunk match for [%d,%d]", tt.lo, tt.hi)
		}
	}
}

func TestSnapshotRootCannotRedirect(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "labels"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "labels", "case.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("labels", filepath.Join(d, "head")); err != nil {
		t.Fatal(err)
	}
	root := testRoot(t, d)
	if _, _, err := readSnapshot(root, "head"); err == nil {
		t.Fatal("symlinked snapshot root accepted")
	}
}

func TestVisitRemovesCheckoutOnError(t *testing.T) {
	var checkout string
	err := VisitSnapshots(t.Context(), "../../benchmarks/fixtures", func(id, pair, dir, base, head string) error {
		checkout = dir
		return os.ErrInvalid
	})
	if err == nil || checkout == "" {
		t.Fatal("visitor error lost")
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Fatal("temporary checkout survived")
	}
}
