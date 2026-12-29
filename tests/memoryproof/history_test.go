// Package memoryproof exercises the public memory store against synthetic
// repositories. Git receives a deterministic stream of commits and no remotes.
package memoryproof

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The first six paths generate 63 distinct combinations. The last two extend
// the full set to the documented maximum of eight.
var paths = []string{"a/rate", "b/task", "c/spec", "d/table", "e/shape", "f/view", "x/cfg", "y/oracle"}

type history struct {
	dir   string
	tips  map[string]string
	blobs map[string]string
}

func (h history) git(t *testing.T, input string, args ...string) string {
	t.Helper()
	flags := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.allow=never", "-c", "core.fsmonitor=false"}
	cmd := exec.CommandContext(t.Context(), "git", append(flags, args...)...)
	cmd.Dir = h.dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + h.dir, "LC_ALL=C",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1",
	}
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func file(mode, path, body string) string {
	return fmt.Sprintf("M %s inline %s\ndata %d\n%s\n", mode, path, len(body), body)
}

func newHistory(t *testing.T) history {
	t.Helper()
	h := history{dir: t.TempDir(), tips: map[string]string{}, blobs: map[string]string{}}
	h.git(t, "", "init", "--quiet", "--template=", "--initial-branch=preview", "--object-format=sha1")

	// Git's import protocol lets us create mode changes, symlinks and gitlinks
	// without needing checkout support or a real submodule.
	var stream strings.Builder
	marks := map[string]int{}
	n := 0
	commit := func(branch, parent string, edits ...string) {
		n++
		fmt.Fprintf(&stream, "commit refs/heads/%s\nmark :%d\n", branch, n)
		fmt.Fprintf(&stream, "committer Fixture <fixture@example.invalid> %d +0000\n", 1_000_000_000+n)
		fmt.Fprintf(&stream, "data %d\n%s\n", len(branch), branch)
		if parent != "" {
			fmt.Fprintf(&stream, "from :%d\n", marks[parent])
		}
		marks[branch] = n
		for _, edit := range edits {
			stream.WriteString(edit)
		}
		stream.WriteByte('\n')
	}
	fresh := []string{"deleteall\n"}
	for _, path := range paths {
		mode := "100644"
		if path == "f/view" {
			mode = "100755"
		}
		fresh = append(fresh, file(mode, path, "original "+path))
	}
	commit("initial", "", fresh...)
	commit("main", "initial", file("100644", "a/rate", "updated"), file("100644", "e/shape", "temporary"))
	commit("main", "main", file("100755", "b/task", "original b/task"), "R c/spec c/moved\n")
	commit("main", "main", "D d/table\n", file("100644", "e/shape", "original e/shape"))
	commit("main", "main", file("100644", "unrelated", "the latest change"))
	commit("release", "initial", file("120000", "b/task", "../f/view"), "M 160000 :1 c/spec\n",
		"D d/table\n", file("100644", "d/table/row", "entry"), file("100644", "e/shape", "release"),
		file("100644", "f/view", "original f/view"))
	commit("eighth", "initial", file("100644", "y/oracle", "updated"))
	commit("unrelated", "initial", file("100644", "more/a/rate", "updated"))
	for _, branch := range []string{"main", "release", "eighth", "unrelated"} {
		commit(branch+"-restored", branch, fresh...)
	}
	commit("preview", "initial", file("100644", "a/rate", "preview only"))
	h.git(t, stream.String(), "fast-import", "--quiet")
	// HEAD, the working file, and the designated trusted commits disagree.
	// Preview is never passed to Validate as a trusted revision.
	if err := os.Mkdir(filepath.Join(h.dir, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, "a", "rate"), []byte("unsaved edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range strings.Split(h.git(t, "", "for-each-ref", "--format=%(refname:short) %(objectname)", "refs/heads"), "\n") {
		name, sha, ok := strings.Cut(ref, " ")
		if !ok || len(sha) != 40 {
			t.Fatalf("unexpected fixture reference %q", ref)
		}
		h.tips[name] = sha
	}
	// Obtain reference object IDs separately, before opening the memory store.
	args := []string{"rev-parse"}
	for _, path := range paths {
		args = append(args, "initial:"+path)
	}
	for i, sha := range strings.Fields(h.git(t, "", args...)) {
		h.blobs[paths[i]] = sha
	}
	if len(h.blobs) != len(paths) || len(h.tips) != len(marks) {
		t.Fatal("incomplete fixture import")
	}
	return h
}
