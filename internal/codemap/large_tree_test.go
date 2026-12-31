package codemap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestMapFailureOnlyDisclosesTheStep(t *testing.T) {
	for cause, label := range map[error]string{errTree: "list", errObject: "invalid data", context.DeadlineExceeded: "time", errors.New("not for display"): "verified dependency map"} {
		message := Failure(fmt.Errorf("private payload: %w", cause))
		if !strings.Contains(message, label) || strings.Contains(message, "private") || strings.Contains(message, "not for display") {
			t.Fatal("unexpected diagnostic", message)
		}
	}
}

func TestLargeBaseStreamsPastMetadataLimits(t *testing.T) {
	r := synthetic(t)
	snapshot := r.commit(map[string]string{"view.html": "test", "z.go": "package app\n"})
	web := r.git("rev-parse", snapshot+":view.html")
	code := r.git("rev-parse", snapshot+":z.go")
	// Reuse one small subtree to exercise both limits without creating
	// hundreds of thousands of files in the checkout or parsing them.
	tree := func(entries *strings.Builder) string {
		t.Helper()
		cmd := exec.Command("git", "mktree")
		cmd.Dir = r.req.Dir
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		cmd.Stdin = strings.NewReader(entries.String())
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	var leaves, dirs strings.Builder
	for i := range 400 {
		fmt.Fprintf(&leaves, "100644 blob %s\t%s%04d.html\n", web, strings.Repeat("a", 175), i)
	}
	sub := tree(&leaves)
	for i := range 400 {
		fmt.Fprintf(&dirs, "040000 tree %s\ta%04d\n", sub, i)
	}
	fmt.Fprintf(&dirs, "100644 blob %s\tz.go\n", code)
	base := r.git("commit-tree", tree(&dirs), "-m", "large base")
	g, err := openGit(r.req.Dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.tree(t.Context(), base, "")
	if err != nil || got.total != 160001 || got.skipped != got.total-maxFiles || len(got.files) != maxFiles ||
		got.files[0].path != "z.go" || !strings.HasPrefix(got.files[1].path, "a0000/") {
		t.Fatal("lost application code or retained extra paths", got.total, got.skipped, len(got.files), err)
	}
	if _, err := g.tree(t.Context(), snapshot, base); err != errTree {
		t.Fatal("a diff must still be inventoried in full or refused", err)
	}
}
