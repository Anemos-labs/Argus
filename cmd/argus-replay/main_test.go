package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpAndInvalidFlags(t *testing.T) {
	for _, args := range [][]string{{"-help"}, {"-bad=private-value"}, {"-budget-usd", "private-value"}, {}, {"-live", "private-value"}} {
		var out, diag bytes.Buffer
		err := run(t.Context(), args, &out, &diag)
		if err == nil || out.Len() != 0 || strings.Contains(diag.String()+err.Error(), "private-value") {
			t.Fatal("malformed argument disclosed")
		}
		if len(args) > 0 && args[0] == "-help" && (!errors.Is(err, flag.ErrHelp) || !strings.Contains(diag.String(), "-live")) {
			t.Fatal("missing opt-in instructions")
		}
	}
}

func TestOfflinePlan(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.CommandContext(t.Context(), "git", args...)
		c.Env = []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_COMMITTER_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		c.Dir = dir
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "-q", "--template=", "-b", "main")
	commit := func(value string) string {
		if err := os.WriteFile(filepath.Join(dir, "amount.py"), []byte("amount = "+value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "amount.py")
		git("commit", "-qm", "test")
		return git("rev-parse", "HEAD")
	}
	args := []string{"-repo", dir, "-base", commit("2"), "-head", commit("3")}
	var out, diag bytes.Buffer
	if err := run(t.Context(), args, &out, &diag); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Status        string
		Coverage      struct{ Paths, Planned, Verified int }
		ProviderTurns int
	}
	if json.Unmarshal(out.Bytes(), &plan) != nil || plan.Status != "planned" || plan.Coverage.Paths != 1 || plan.Coverage.Planned != 1 || plan.Coverage.Verified != 0 || plan.ProviderTurns != 0 || strings.Contains(out.String(), "amount.py") || diag.Len() != 0 {
		t.Fatal("offline replay leaked a path or claimed a live review")
	}
}
