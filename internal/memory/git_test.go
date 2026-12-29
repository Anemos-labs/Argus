package memory

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v %s", args[0], err, b)
	}
	return strings.TrimSpace(string(b))
}

func initRepo(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	return dir
}

func commit(t testing.TB, dir string, files map[string]string) string {
	t.Helper()
	for k, v := range files {
		p := filepath.Join(dir, k)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "synthetic fixture")
	return git(t, dir, "rev-parse", "HEAD")
}

func TestTrustedEvidenceThroughSkippedChanges(t *testing.T) {
	dir := initRepo(t)
	base := commit(t, dir, map[string]string{"a": "original", "nested/b": "unchanged"})
	baseline := git(t, dir, "rev-parse", base+":a")
	other := commit(t, dir, map[string]string{"other": "irrelevant"})
	commit(t, dir, map[string]string{"a": "changed"})
	later := commit(t, dir, map[string]string{"other": "skipped"})
	// Working copy, HEAD, replacement objects and inherited Git variables
	// must all be irrelevant to checks of the trusted baseline.
	git(t, dir, "replace", base, later)
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("uncommitted"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore(t)
	note := add(t, s, project, Input{Text: "Provenance", Paths: []string{"nested/b", "a"}})
	if r := validate(t, s, project, dir, base); r.Active != 1 || !strings.Contains(r.Context, "Provenance") {
		t.Fatalf("first validation: %+v", r)
	}
	if e := list(t, s, project)[0]; e.BaseSHA != base || e.VerifiedAt.IsZero() ||
		len(e.Evidence) != 2 || e.Evidence[0].Blob != baseline || e.Evidence[0].Mode != "100644" {
		t.Fatalf("did not pin trusted files: %+v", e)
	}
	if r := validate(t, s, project, dir, other); r.Active != 1 {
		t.Fatalf("unrelated commit invalidated evidence: %+v", r)
	}
	reopened, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if r := validate(t, reopened, project, dir, later); r.Stale != 1 || r.Context != "" {
		t.Fatalf("skipped change was not detected: %+v", r)
	}
	if e := list(t, s, project)[0]; e.BaseSHA != other || e.CheckedSHA != later ||
		e.Evidence[0].Blob != baseline || e.Reason == "" || !slices.Equal(e.ChangedPaths, []string{"a"}) {
		t.Fatalf("invalidation lost provenance: %+v", e)
	}
	if r := validate(t, s, project, dir, base); r.Stale != 1 || r.Context != "" {
		t.Fatalf("stale note revived without human confirmation: %+v", r)
	}
	e, err := s.Reconfirm(project, note.ID)
	if err != nil || e.Status != Pending || e.BaseSHA != "" || e.CheckedSHA != "" ||
		len(e.Evidence) != 0 || len(e.ChangedPaths) != 0 {
		t.Fatalf("reconfirmation did not reset evidence: %+v %v", e, err)
	}
	if r := validate(t, reopened, project, dir, later); r.Active != 1 {
		t.Fatalf("could not establish replacement proof: %+v", r)
	}
	if e := list(t, s, project)[0]; e.BaseSHA != later || e.Evidence[0].Blob == baseline {
		t.Fatal("stale evidence survived fresh confirmation")
	}
}

func TestGitLiteralPathsAndFileKinds(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	if err := os.Symlink("src/file", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"src/file": "ok", "src/sibling": "other", "a b": "spaces",
		"--name-only": "flag", ":(glob)*": "literal", "src/λ": "unicode",
	}
	base := commit(t, dir, files)
	git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+base+",nested-project")
	git(t, dir, "commit", "-qm", "synthetic gitlink")
	head := git(t, dir, "rev-parse", "HEAD")
	for _, path := range []string{"src/file", "a b", "--name-only", ":(glob)*", "src/λ"} {
		add(t, s, project, Input{Text: "literal", Paths: []string{path}})
	}
	for _, path := range []string{"src", "missing", "link", "nested-project", "src/file/child", "src/*", "link/child"} {
		add(t, s, project, Input{Text: "unsuitable", Paths: []string{path}})
	}
	r := validate(t, s, project, dir, head)
	if r.Active != 5 || r.Stale != 7 || strings.Contains(r.Context, "unsuitable") {
		t.Fatalf("wrong path handling: %+v entries %+v", r, list(t, s, project))
	}
}

func TestEvidenceRenameDeleteAndModeChange(t *testing.T) {
	s := newStore(t)
	dir := initRepo(t)
	base := commit(t, dir, map[string]string{"a": "same", "b": "same", "c": "same", "d": "same"})
	for _, p := range []string{"a", "b", "c", "d"} {
		add(t, s, project, Input{Text: "check", Paths: []string{p}})
	}
	if r := validate(t, s, project, dir, base); r.Active != 4 {
		t.Fatalf("baseline: %+v", r)
	}
	git(t, dir, "mv", "a", "a_new")
	git(t, dir, "rm", "-q", "b")
	git(t, dir, "update-index", "--chmod=+x", "c")
	git(t, dir, "commit", "-qm", "file changes")
	head := git(t, dir, "rev-parse", "HEAD")
	if r := validate(t, s, project, dir, head); r.Active != 1 || r.Stale != 3 || !strings.Contains(r.Context, `["d"]`) {
		t.Fatalf("expected only d: %+v", r)
	}
}

func TestTreeRejectsMalformedOrUnexpectedOutput(t *testing.T) {
	oid := strings.Repeat("a", 40)
	record := "100644 blob " + oid + "\ta\x00"
	for _, raw := range []string{
		"bad\x00", "bad\ta\x00", record + record, strings.TrimSuffix(record, "\x00"),
		"100644 blob " + oid + "\tb\x00", "100644 blob xyz\ta\x00", "100644 tree " + oid + "\ta\x00",
	} {
		if err := parseTree(raw, []string{"a"}, 40, map[string]Evidence{}); !errors.Is(err, ErrEvidence) {
			t.Fatalf("accepted malformed output %q", raw)
		}
	}
	var out gitOutput
	if _, err := out.Write(make([]byte, 65537)); !errors.Is(err, ErrEvidence) {
		t.Fatal("unbounded git output")
	}
}

func TestGitBatches(t *testing.T) {
	dir := initRepo(t)
	files := make(map[string]string)
	var paths []string
	for i := range 200 {
		p := fmt.Sprintf("fixture/dir%03d/%s", i, strings.Repeat("x", 200))
		paths = append(paths, p)
		files[p] = "same"
	}
	sha := commit(t, dir, files)
	checked := make(map[string]Evidence)
	if err := inspectTree(t.Context(), dir, sha, paths, checked); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if checked[p].Blob == "" {
			t.Fatalf("batch omitted %s", p)
		}
	}
}
