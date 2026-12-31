package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreRejectsUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	writable := filepath.Join(dir, "writable")
	if err := os.Mkdir(writable, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(writable, 0o777); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", writable, file, link} {
		if _, err := Open(path); !errors.Is(err, ErrStorage) {
			t.Fatalf("unsafe storage location %q returned %v", path, err)
		}
	}
}

func TestDirectoryCannotBeRedirectedAfterOpen(t *testing.T) {
	s := newStore(t)
	if err := os.Rename(s.dir, s.dir+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(project, Input{Text: "project", Paths: []string{"p"}}); !errors.Is(err, ErrStorage) {
		t.Fatalf("followed a replaced storage directory: %v", err)
	}
}

func dataPath(t *testing.T, s *Store, sc Scope, org bool) string {
	t.Helper()
	canon, err := sc.canonical()
	if err != nil {
		t.Fatal(err)
	}
	filename, _ := (&shard{scope: canon}).location(org)
	return filepath.Join(s.dir, filename)
}

func TestRejectsMisdirectedOrCorruptState(t *testing.T) {
	s := newStore(t)
	add(t, s, project, Input{Text: "private fixture", Paths: []string{"p"}})
	src := dataPath(t, s, project, false)
	fi, err := os.Stat(src)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("bad data file permissions: %v %v", fi, err)
	}
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	other := Scope{Installation: 91, Repo: "other/project", RepositoryID: 15}
	dst := dataPath(t, s, other, false)
	for _, tc := range []struct {
		name string
		path string
		data []byte
		sc   Scope
	}{
		{"copy between tenants", dst, original, other},
		{"copy between scopes", dataPath(t, s, other, true), original, other},
		{"truncation", src, original[:len(original)/2], project},
		{"two documents", src, append(original, original...), project},
		{"active with no proof", src, []byte(strings.Replace(string(original), `"pending"`, `"active"`, 1)), project},
		{"invalid status", src, []byte(strings.Replace(string(original), `"pending"`, `"wrong"`, 1)), project},
		{"unsupported version", src, []byte(strings.Replace(string(original), `"version":1`, `"version":2`, 1)), project},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(tc.path, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			es, err := s.List(tc.sc)
			if len(es) != 0 || !errors.Is(err, ErrStorage) || strings.Contains(err.Error(), "private fixture") {
				t.Fatalf("inconsistent data read: %v %v", es, err)
			}
			replacement := Input{Text: "replacement", Paths: []string{"p"}}
			if tc.path == dataPath(t, s, tc.sc, true) {
				replacement.Org, replacement.Paths = true, nil
			}
			if _, err := s.Add(tc.sc, replacement); !errors.Is(err, ErrStorage) {
				t.Fatalf("write over damaged file: %v", err)
			}
			if err := os.Remove(tc.path); err != nil {
				t.Fatal(err)
			}
		})
	}
	if err := os.Symlink(filepath.Base(dst), src); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(project); !errors.Is(err, ErrStorage) {
		t.Fatalf("accepted symlink in place of data: %v", err)
	}
}

func TestCorruptProofAndOversize(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	sha := commit(t, dir, map[string]string{"p": "test"})
	add(t, s, project, Input{Text: "claim", Paths: []string{"p"}})
	validate(t, s, project, dir, sha)
	src := dataPath(t, s, project, false)
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*document){
		func(d *document) { d.Entries[0].Evidence = nil },
		func(d *document) { d.Entries[0].Evidence[0].Path = "other" },
		func(d *document) { d.Entries[0].Evidence[0].Mode = "120000" },
		func(d *document) { d.Entries[0].Evidence[0].Blob = "malformed" },
		func(d *document) { d.Entries[0].BaseSHA = "HEAD" },
		func(d *document) { d.Entries[0].CheckedSHA = d.Entries[0].BaseSHA },
		func(d *document) { d.Entries = append(d.Entries, d.Entries[0]) },
	} {
		var doc document
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		mutate(&doc)
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := s.ValidateFor(t.Context(), project, dir, sha, nil); !errors.Is(err, ErrStorage) || r != (Result{}) {
			t.Fatalf("malformed proof produced %+v %v", r, err)
		}
	}
	if err := os.Truncate(src, 5<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(project); !errors.Is(err, ErrStorage) {
		t.Fatalf("oversized file accepted: %v", err)
	}
}

func TestQuotaPerScope(t *testing.T) {
	s := newStore(t)
	// Build the large fixture with one durable write.
	if err := s.access(project, func(sh *shard) error {
		entries := make([]Entry, MaxEntries-1)
		for i := range entries {
			entries[i] = Entry{
				Input: Input{Text: fmt.Sprintf("note %d", i), Paths: []string{"file"}, TTLDays: 1},
				ID:    newID(false), CreatedAt: sh.now,
			}
			entries[i].confirm(sh.now)
		}
		return sh.write(false, entries)
	}); err != nil {
		t.Fatal(err)
	}
	add(t, s, project, Input{Text: "final", Paths: []string{"file"}})
	if _, err := s.Add(project, Input{Text: "one more", Paths: []string{"file"}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("expected project quota: %v", err)
	}
	add(t, s, project, Input{Text: "policy", Org: true})
	if n := len(list(t, s, project)); n != MaxEntries+1 {
		t.Fatalf("wrong quota count %d", n)
	}
}

func TestRepeatedValidationReducesWritesButStillRequiresEvidence(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	sha := commit(t, dir, map[string]string{"p": "test"})
	now := time.Now().UTC()
	s.now = func() time.Time { return now }
	add(t, s, project, Input{Text: "claim", Paths: []string{"p"}})
	validate(t, s, project, dir, sha)
	file := dataPath(t, s, project, false)
	prev, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(15 * time.Minute)
	if _, err := s.ValidateFor(t.Context(), project, t.TempDir(), sha, nil); !errors.Is(err, ErrEvidence) {
		t.Fatalf("cached proof bypassed trusted repository: %v", err)
	}
	validate(t, s, project, dir, sha)
	curr, err := os.Stat(file)
	if err != nil || !os.SameFile(prev, curr) {
		t.Fatal("identical evidence should not trigger a second durable write")
	}
	now = now.Add(45 * time.Minute)
	validate(t, s, project, dir, sha)
	if !list(t, s, project)[0].VerifiedAt.Equal(now) {
		t.Fatal("persisted proof timestamp did not refresh")
	}
}

func TestConcurrentTransactionsAndRevocation(t *testing.T) {
	s1 := newStore(t)
	s2, err := Open(s1.dir)
	if err != nil {
		t.Fatal(err)
	}
	dir := initRepo(t)
	sha := commit(t, dir, map[string]string{"file": "evidence"})
	const count = 24
	stores := []*Store{s1, s2}
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			s := stores[i%2]
			e, err := s.Add(project, Input{Text: fmt.Sprintf("note %d", i), Paths: []string{"file"}})
			if err != nil {
				t.Error(err)
				return
			}
			if _, err := s.List(project); err != nil {
				t.Error(err)
			}
			if i%2 == 0 {
				if err := s.Revoke(project, e.ID); err != nil {
					t.Error(err)
				}
			} else if _, err := s.Reconfirm(project, e.ID); err != nil {
				t.Error(err)
			}
		})
		if i%4 == 0 {
			wg.Go(func() {
				if _, err := s1.ValidateFor(t.Context(), project, dir, sha, nil); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	r := validate(t, s1, project, dir, sha)
	if r.Active != count/2 || r.Included != count/2 {
		t.Fatalf("lost write or resurrected record: %+v", r)
	}
	for i := range count {
		found := strings.Contains(r.Context, fmt.Sprintf(`"note %d"`, i))
		if found != (i%2 == 1) {
			t.Errorf("wrong state for note %d", i)
		}
	}
	files, err := os.ReadDir(s1.dir)
	if err != nil || len(files) != 1 || !strings.HasSuffix(files[0].Name(), ".json") {
		t.Fatalf("temporary records left behind: %v %v", files, err)
	}
}

func BenchmarkValidate(b *testing.B) {
	for _, count := range []int{0, 8, 64} {
		b.Run(fmt.Sprintf("%d_notes", count), func(b *testing.B) {
			s := newStore(b)
			dir := initRepo(b)
			files := map[string]string{"manifest": "fixture"}
			for i := range count {
				path := fmt.Sprintf("src/file-%d", i)
				files[path] = "fixture"
				add(b, s, project, Input{Text: fmt.Sprintf("Fixture note %d", i), Paths: []string{path}})
			}
			sha := commit(b, dir, files)
			validate(b, s, project, dir, sha)
			b.ReportAllocs()
			for b.Loop() {
				if r := validate(b, s, project, dir, sha); r.Active != count {
					b.Fatalf("expected %d active, got %d", count, r.Active)
				}
			}
		})
	}
}
