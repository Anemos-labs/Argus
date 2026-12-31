package memory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestVersionOneNoteBesideEightFileEvidence(t *testing.T) {
	s := newStore(t)
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	dir := initRepo(t)
	files := map[string]string{}
	var paths []string
	for i := range 8 {
		p := fmt.Sprintf("src/%d.go", i)
		files[p] = "baseline"
		paths = append(paths, p)
	}
	base := commit(t, dir, files)
	oid := git(t, dir, "rev-parse", base+":src/0.go")
	// Keep this v1 record independent of the package encoder. A one-file
	// note is already a one-element paths array and needs no migration.
	legacy := fmt.Sprintf(`{
	  "version":1,"installation":17,"target":"grove#23","entries":[{
	    "id":"p_00000000000000000000000000000001",
	    "text":"Single path", "paths":["src/0.go"], "org":false, "ttlDays":30,
	    "status":"active", "reason":"",
	    "createdAt":"2026-01-01T00:00:00Z", "confirmedAt":"2026-01-01T00:00:00Z",
	    "verifiedAt":"2026-01-01T00:00:00Z", "expiresAt":"2026-01-31T00:00:00Z",
	    "baseSHA":"%s", "evidence":[{"path":"src/0.go","mode":"100644","blob":"%s"}]
	  }]
	}`, base, oid)
	filename := dataPath(t, s, project, false)
	if err := os.WriteFile(filename, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	original := list(t, s, project)[0]
	if data, err := os.ReadFile(filename); err != nil || string(data) != legacy {
		t.Fatal("reading v1 should not rewrite existing records")
	}
	if _, err := s.Add(project, Input{Text: "too many", Paths: append(slices.Clone(paths), "extra")}); !errors.Is(err, ErrInvalid) {
		t.Fatal("accepted a ninth evidence path")
	}
	add(t, s, project, Input{Text: "All eight", Paths: paths, TTLDays: 1})
	initial := validate(t, s, project, dir, base)
	if initial.Active != 2 || initial.Included != 2 || len(list(t, s, project)[0].Evidence) != 8 {
		t.Fatal("failed to establish the combined proof")
	}
	// A change to the eighth file alone, even across a skipped commit,
	// invalidates just the larger bundle. The original file never changed.
	commit(t, dir, map[string]string{paths[7]: "changed"})
	newer := commit(t, dir, map[string]string{"other": "unrelated"})
	r := validate(t, s, project, dir, newer)
	es := list(t, s, project)
	if r.Active != 1 || r.Stale != 1 || !slices.Equal(es[0].ChangedPaths, []string{paths[7]}) ||
		es[1].ID != original.ID || !es[1].ExpiresAt.Equal(original.ExpiresAt) || es[1].BaseSHA != newer {
		t.Fatal("single-path and eight-path proofs were not independent")
	}
	expectCurrent(t, s, project, base, initial, false)
	if _, err := s.Reconfirm(project, es[0].ID); err != nil {
		t.Fatal(err)
	}
	if r := validate(t, s, project, dir, newer); r.Active != 2 {
		t.Fatal("could not reconfirm all eight pins")
	}
	git(t, dir, "rm", "-q", paths[6])
	git(t, dir, "update-index", "--chmod=+x", paths[5])
	git(t, dir, "commit", "-qm", "remove a file and change another mode")
	last := git(t, dir, "rev-parse", "HEAD")
	r = validate(t, s, project, dir, last)
	if r.Active != 1 || r.Stale != 1 || !slices.Equal(list(t, s, project)[0].ChangedPaths, paths[5:7]) {
		t.Fatal("partial proof accepted or changed evidence omitted")
	}
	now = now.Add(24 * time.Hour)
	if h := Health(list(t, s, project), now); h.Active != 1 || h.Expired != 1 || h.EvidencePaths != 1 {
		t.Fatalf("bundle did not expire independently: %+v", h)
	}
}

// fullStore builds a maximum-size synthetic project without timing 128
// individual administrator actions. All evidence is flat for predictable
// path batching. With shared paths, 1,024 references resolve to 8 files.
func fullStore(t testing.TB, shared bool) (*Store, string, string, int) {
	t.Helper()
	s := newStore(t)
	files := make(map[string]string)
	if err := s.access(project, func(sh *shard) error {
		entries := make([]Entry, MaxEntries)
		for i := range entries {
			var paths []string
			for j := range MaxPaths {
				n := j
				if !shared {
					n += i * MaxPaths
				}
				path := fmt.Sprintf("file-%04d.go", n)
				files[path] = "package fixture"
				paths = append(paths, path)
			}
			entries[i] = Entry{
				ID: fmt.Sprintf("p_%032x", i+1), CreatedAt: sh.now,
				Input: Input{Text: fmt.Sprintf("Claim %d", i), Paths: paths, TTLDays: 30},
			}
			entries[i].confirm(sh.now)
		}
		return sh.write(false, entries)
	}); err != nil {
		t.Fatal(err)
	}
	dir := initRepo(t)
	return s, dir, commit(t, dir, files), len(files)
}

func TestProofCostAndFailureAtCapacity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic invocation counter uses a POSIX shell")
	}
	for _, shared := range []bool{true, false} {
		t.Run(fmt.Sprintf("shared=%t", shared), func(t *testing.T) {
			s, dir, sha, paths := fullStore(t, shared)
			real, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			if err := os.Mkdir(filepath.Join(bin, "real"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, filepath.Join(bin, "real", "git")); err != nil {
				t.Fatal(err)
			}
			const counter = "#!/bin/sh\nprintf . >>\"${0%/*}/calls\"\nexec \"${0%/*}/real/git\" \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(counter), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			r := validate(t, s, project, dir, sha)
			if r.Active != MaxEntries || r.Included <= 0 || len(r.Context) > MaxContext {
				t.Fatal("unexpected maximum-capacity verification result")
			}
			expectCurrent(t, s, project, sha, r, true)
			if h := Health(list(t, s, project), time.Now()); h.EvidencePaths != paths {
				t.Fatalf("wrong distinct path count: %+v", h)
			}
			data, err := os.ReadFile(filepath.Join(bin, "calls"))
			if err != nil || len(data) != (paths+gitBatch-1)/gitBatch {
				t.Fatalf("%d paths required %d Git calls, %v", paths, len(data), err)
			}
			// A failed Git read cannot fall back to a previous active prompt.
			t.Setenv("PATH", t.TempDir())
			failed, err := s.ValidateFor(t.Context(), project, dir, sha, nil)
			if !errors.Is(err, ErrEvidence) || failed != (Result{}) {
				t.Fatal("returned old claims when Git was unavailable")
			}
			t.Setenv("PATH", bin)
			if retry := validate(t, s, project, dir, sha); retry != r {
				t.Fatal("temporary Git failure changed the stored proof")
			}
		})
	}
}

func BenchmarkEvidenceBundles(b *testing.B) {
	for _, shared := range []bool{true, false} {
		s, dir, sha, paths := fullStore(b, shared)
		r := validate(b, s, project, dir, sha)
		b.Run(fmt.Sprintf("%d_files/validate", paths), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if got := validate(b, s, project, dir, sha); got.Active != MaxEntries {
					b.Fatal("missing notes")
				}
			}
		})
		b.Run(fmt.Sprintf("%d_files/publish", paths), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if ok, err := s.Current(project, sha, r); !ok || err != nil {
					b.Fatal("unexpected publication rejection")
				}
			}
		})
	}
}
