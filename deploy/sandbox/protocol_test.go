//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testName = "sleipnir-sbx-aabbccddeeff"

var (
	testImage = "example.invalid/worker@sha256:" + strings.Repeat("a", 64)
	testID    = "sha256:" + strings.Repeat("c", 64)
)

// Representative invocation from Sleipnir v1.22.2 with one checkout and the
// unconditional, empty child worktree directory. Every extra argument must
// fail closed until a pinned version of the integration has been reviewed.
func runArgs(src, state string, uid, gid int) []string {
	trees := state + "/worktrees/20260101-000000-abcdef"
	git := src + "/.git"
	return []string{
		"run", "--detach", "--rm", "--name", testName,
		"--label", "io.sleipnir.sandbox=1", "--label", "io.sleipnir.sandbox.owner=83",
		"--label", "io.sleipnir.sandbox.host=reviewer-7",
		"--init", "--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", "2048", "--memory", "8g", "--tmpfs", "/tmp:rw,exec,nosuid,size=4g",
		"--env", "HOME=/tmp/home", "--env", "TMPDIR=/tmp", "--user", fmt.Sprintf("%d:%d", uid, gid),
		"--volume", src + ":" + src, "--volume", trees + ":" + trees,
		"--volume", git + ":" + git, "--volume", git + "/config:" + git + "/config:ro",
		"--volume", git + "/hooks:" + git + "/hooks:ro", "--volume", git + "/info:" + git + "/info:ro",
		"--workdir", src, "--entrypoint", "sleep", testImage, "infinity",
	}
}

func execArgs(src string) []string {
	return []string{"exec", "--interactive", "--workdir", src, "--env", "TERM=dumb", "--env", "GIT_CONFIG_COUNT=1",
		"--env", "GIT_CONFIG_KEY_0=sample", "--env", "GIT_CONFIG_VALUE_0=discard-me",
		"--env", "SLEIPNIR_SANDBOX_RUN=0123456789abcdef", testName, "bash", "-lc", "echo example"}
}

func TestTranslateAllowlist(t *testing.T) {
	const src = "/work/job-9/src"
	const state = "/work/job-9/argus-home-6/state"
	run := runArgs(src, state, 1000, 1000)
	for _, tc := range []struct {
		args []string
		op   string
	}{
		{[]string{"version", "--format", "{{.Server.Version}}"}, "ready"},
		{[]string{"image", "inspect", "--format", "{{.Id}}", testImage}, "image"},
		{[]string{"ps", "--all", "--filter", "label=io.sleipnir.sandbox=1", "--filter",
			"label=io.sleipnir.sandbox.host=reviewer-7", "--format", `{{.Names}} {{.Label "io.sleipnir.sandbox.owner"}}`}, "empty"},
		{run, "create"},
		{[]string{"exec", testName, "mkdir", "-p", "/tmp/home"}, "exec"},
		{[]string{"exec", testName, "sh", "-c", `command -v "$1" >/dev/null`, "sh", "bash"}, "exec"},
		{execArgs(src + "/pkg"), "exec"},
		{[]string{"rm", "--force", testName}, "remove"},
	} {
		r, err := translate(tc.args, state, 1000, 1000)
		if err != nil || r.Op != tc.op {
			t.Fatalf("expected operation %s: %v", tc.op, err)
		}
		if r.Name != "" {
			r.Token = nonce()
		}
		if r.Op != "empty" && !r.valid("/work", testImage) {
			t.Errorf("server rejected %s", r.Op)
		}
		if strings.Contains(fmt.Sprint(r), "discard-me") || strings.Contains(fmt.Sprint(r), "argus-home") {
			t.Fatalf("leaked env or worktree in %s", r.Op)
		}
	}
	for i := range run {
		mutated := slices.Clone(run)
		mutated[i] = "--unsupported"
		if _, err := translate(mutated, state, 1000, 1000); err == nil {
			t.Errorf("slot %d allowed an unknown option", i)
		}
	}
	for _, args := range [][]string{
		nil, {"image", "inspect", "--format", "{{.Id}}", "worker:latest"}, {"pull", "--quiet", testImage},
		{"rm", "--force", "other"}, {"exec", "--user", "0", testName, "anything"},
		{"exec", testName, "--privileged"}, {"network", "connect", "bridge", testName},
		append(slices.Clone(run), "--privileged"), slices.Insert(slices.Clone(run), 35, "--volume", "/other:/other"),
		execArgs(src + "/../argus-home-6"), execArgs("/work/job-10/src"), execArgs(src + "-other"),
		slices.Insert(execArgs(src), 4, "--env", "EXTRA=value"),
	} {
		if _, err := translate(args, state, 1000, 1000); err == nil {
			t.Error("unsupported invocation admitted")
		}
	}
	for _, state := range []string{"", "/work/job-9/state", "/other/job-9/argus-home-6/state", state + "/../state"} {
		if _, err := translate(run, state, 1000, 1000); err == nil {
			t.Error("accepted worktree outside the harness home")
		}
	}
}

func TestCapability(t *testing.T) {
	home := t.TempDir()
	r := request{Op: "create", Name: testName}
	if r.capability(home) != nil || !hexRE.MatchString(r.Token) {
		t.Fatal("capability missing")
	}
	token := r.Token
	if r.capability(home) == nil {
		t.Fatal("overwrote existing capability")
	}
	r.Op, r.Token = "exec", ""
	if r.capability(home) != nil || r.Token != token {
		t.Fatal("failed to read original capability")
	}
	if r.capability(t.TempDir()) == nil {
		t.Fatal("another harness home read the capability")
	}
	file := filepath.Join(home, ".argus-"+testName)
	if os.Chmod(file, 0o644) != nil || r.capability(home) == nil {
		t.Fatal("accepted world-readable capability")
	}
}

func FuzzTranslate(f *testing.F) {
	f.Add("exec", testName, "mkdir")
	f.Add("rm", "--force", testName)
	f.Add("ps", "", "")
	f.Fuzz(func(t *testing.T, op, a, b string) {
		r, err := translate([]string{op, a, b}, "/work/job-1/argus-home-1/state", 1000, 1000)
		if err == nil && r.Op != "remove" && r.Op != "ready" {
			t.Fatal("unexpected short invocation admitted")
		}
	})
}
