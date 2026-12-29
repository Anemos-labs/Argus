//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Run only in the disposable test process. Once confined, this process must
// exec the static fixture or exit. Returning to the test runner is unsafe.
func TestConfinementProcess(t *testing.T) {
	mode := os.Getenv("ARGUS_FILEONLY_TEST")
	if mode == "" {
		t.Skip("subprocess only")
	}
	if err := runFixture(mode); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(125)
}

func runFixture(mode string) error {
	t := target{
		program: os.Getenv("TEST_PROGRAM"), digest: os.Getenv("TEST_DIGEST"),
		cert: os.Getenv("TEST_CERT"), login: os.Getenv("TEST_LOGIN"),
		owner: uint32(os.Getuid()),
	}
	if err := syscall.Dup3(3, 99, 0); err != nil {
		return err
	}
	if mode != "network" && mode != "check" {
		return launch(t, fixtureRun(mode), false)
	}
	// The outer production launcher requires a dedicated loopback-only
	// namespace. Exercise just the inner kernel controls on ephemeral local
	// ports in this synthetic test without changing host network settings.
	dir, err := syscall.Getwd()
	if err != nil {
		return err
	}
	p, err := jobPaths(dir, os.Getenv("HOME"), os.Getenv("SLEIPNIR_HOME"))
	if err != nil {
		return err
	}
	port, err := strconv.ParseUint(os.Getenv("TEST_PORT"), 10, 16)
	if err != nil {
		return err
	}
	args := []string{"network", os.Getenv("TEST_ALLOWED"), os.Getenv("TEST_BLOCKED")}
	if mode == "check" {
		p.login = t.login
		if err := ensureLocks(p.login); err != nil {
			return err
		}
		args = []string{"version"}
	}
	return enter(t, p, args, p.env(t, "", false, false), uint16(port), mode == "check")
}

func fixtureRun(mode string) []string {
	args := strings.Fields("run --json --model fixture --git local --no-mcp --no-web --no-memory --mode plan")
	switch mode {
	case "exit":
		args[3] = "fixture-exit"
	case "literal-marker":
		return append(args, "--no-recon", "--no-agents", "--", "--evidence-only")
	case "evidence", "evidence-team", "invalid-team":
		args[3] = "fixture-evidence"
		args = append([]string{"--evidence-only"}, args...)
		args = append(args, "--no-recon")
		if mode == "evidence" {
			args = append(args, "--no-agents")
		} else {
			model := "fixture-evidence=review"
			if mode == "invalid-team" {
				model = "other=review"
			}
			args = append(args, "--agent-model", model, "--agents-depth", "1", "--agents-max", "4", "--review", "any")
		}
	}
	return append(args, "--", "-")
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func harnessTree(t *testing.T) paths {
	t.Helper()
	job := filepath.Join(t.TempDir(), "job-1")
	mkdir(t, job)
	p := paths{src: filepath.Join(job, "src"), home: filepath.Join(job, "argus-home-1"), login: filepath.Join(job, "check-login")}
	p.state = filepath.Join(p.home, "state")
	for _, d := range []string{p.src, p.home, p.login, filepath.Join(job, "other-workspace")} {
		mkdir(t, d)
	}
	put(t, filepath.Join(p.src, "fixture"), "argus")
	put(t, filepath.Join(job, "unrelated"), "private")
	put(t, filepath.Join(job, "other-workspace", "secret"), "private")
	put(t, filepath.Join(p.login, "auth.json"), "synthetic")
	if err := os.Symlink("../unrelated", filepath.Join(p.src, "outside-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.login, filepath.Join(p.home, ".sleipnir")); err != nil {
		t.Fatal(err)
	}
	return p
}

func buildStandIn(t *testing.T) target {
	t.Helper()
	dir := t.TempDir()
	program := filepath.Join(dir, "probe")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-o", program, "./testdata/probe")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"),
		"CGO_ENABLED=0", "GOTOOLCHAIN=local", "GOWORK=off", "GOPROXY=off", "GOENV=off"}
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build static probe: %v %s", err, log)
	}
	if err := os.Chmod(program, 0o555); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	return target{program: program, digest: fmt.Sprintf("%x", sha256.Sum256(data)), cert: filepath.Join(dir, "ca.crt"), owner: uint32(os.Getuid())}
}

func TestRestrictedBootstrap(t *testing.T) {
	if _, err := landlockABI(); err != nil {
		t.Skip(err)
	}
	if !unprivileged() {
		t.Skip("test production launch path as a nonroot user without capabilities")
	}
	probe := buildStandIn(t)
	var allowedCalls, blockedCalls atomic.Int32
	allowed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		allowedCalls.Add(1)
		fmt.Fprint(w, "synthetic")
	}))
	defer allowed.Close()
	blocked := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		blockedCalls.Add(1)
	}))
	defer blocked.Close()
	port := allowed.Listener.Addr().(*net.TCPAddr).Port
	put(t, probe.cert, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: allowed.Certificate().Raw})))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	testedNetwork := false
	for _, tc := range []struct {
		mode      string
		code      int
		wantError string
	}{
		{"login", 0, ""}, {"mixed", 0, ""}, {"network", 0, ""}, {"check", 0, ""},
		{"evidence", 0, ""}, {"evidence-team", 0, ""}, {"invalid-team", 125, "supported read-only"},
		{"literal-marker", 0, ""},
		{"exit", 17, ""}, {"wrong-sha", 125, "SHA-256 pin"}, {"bad-proxy", 125, "proxy requires"},
		{"no-login", 125, "authentication method"}, {"unsafe-stdio", 125, "standard streams"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if tc.mode == "network" {
				testedNetwork = true
			}
			p := harnessTree(t)
			digest := probe.digest
			if tc.mode == "wrong-sha" {
				digest = strings.Repeat("0", 64)
			}
			if tc.mode == "no-login" {
				if err := os.Remove(filepath.Join(p.home, ".sleipnir")); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, self, "-test.run=^TestConfinementProcess$")
			cmd.Dir = p.src
			inherited := "1"
			if tc.mode == "evidence" || tc.mode == "evidence-team" {
				inherited = "wrong-parent-value"
			}
			cmd.Env = []string{
				"HOME=" + p.home, "SLEIPNIR_HOME=" + p.state, "ARGUS_FILEONLY_TEST=" + tc.mode,
				"ARGUS_RESTRICTED=" + inherited,
				"TEST_PROGRAM=" + probe.program, "TEST_DIGEST=" + digest, "TEST_CERT=" + probe.cert, "TEST_LOGIN=" + p.login,
				"TEST_ALLOWED=" + allowed.URL, "TEST_BLOCKED=" + blocked.URL, "TEST_PORT=" + strconv.Itoa(port),
				"ARGUS_TEST_SECRET=synthetic", "GITHUB_APP_PRIVATE_KEY=synthetic",
			}
			if tc.mode == "mixed" || tc.mode == "evidence-team" || tc.mode == "literal-marker" {
				cmd.Env = append(cmd.Env, "HEIMDALLM_API_KEY=synthetic")
			}
			if tc.mode == "bad-proxy" {
				cmd.Env = append(cmd.Env, "HTTPS_PROXY=http://127.0.0.1:1")
			}
			other, err := os.Open(filepath.Join(filepath.Dir(p.src), "unrelated"))
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			cmd.ExtraFiles = []*os.File{other}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			cmd.Stdin = strings.NewReader("synthetic goal")
			if tc.mode == "unsafe-stdio" {
				cmd.Stdin = other
			}
			err = cmd.Run()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(stderr.String(), tc.wantError) ||
				(tc.code == 0 && stdout.String() != "probe passed\n") {
				t.Fatalf("wanted status %d with %q, received %v stdout=%q stderr=%q", tc.code, tc.wantError, err, stdout.String(), stderr.String())
			}
			expectedAuth := "synthetic"
			if tc.mode == "login" || tc.mode == "evidence" {
				expectedAuth = "refreshed"
			}
			for file, want := range map[string]string{filepath.Join(p.src, "fixture"): "argus", filepath.Join(p.login, "auth.json"): expectedAuth} {
				data, err := os.ReadFile(file)
				if err != nil || string(data) != want {
					t.Errorf("unexpected %s contents", filepath.Base(file))
				}
			}
		})
	}
	if (testedNetwork && allowedCalls.Load() != 1) || blockedCalls.Load() != 0 {
		t.Fatalf("unexpected TLS hits %d approved / %d blocked", allowedCalls.Load(), blockedCalls.Load())
	}
}

func TestJobPaths(t *testing.T) {
	p := harnessTree(t)
	first, err := jobPaths(p.src, p.home, p.state)
	if err != nil || !private(first.tmp) || filepath.Dir(first.tmp) != p.home {
		t.Fatalf("scratch directory: %v", err)
	}
	second, err := jobPaths(p.src, p.home, p.state)
	if err != nil || first.tmp == second.tmp {
		t.Fatalf("scratch reuse: %v", err)
	}
	for _, candidate := range []paths{
		{src: p.src, home: p.login, state: filepath.Join(p.login, "state")},
		{src: p.src, home: p.home, state: p.login},
		{src: p.login, home: p.home, state: p.state},
	} {
		if _, err := jobPaths(candidate.src, candidate.home, candidate.state); !errors.Is(err, badPaths) {
			t.Error("accepted unexpected job layout")
		}
	}
	if err := os.Remove(p.state); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.login, p.state); err != nil {
		t.Fatal(err)
	}
	if _, err := jobPaths(p.src, p.home, p.state); !errors.Is(err, badPaths) {
		t.Fatal("accepted symlinked state directory")
	}
}

func TestTrustedBootstrap(t *testing.T) {
	f := filepath.Join(t.TempDir(), "stub")
	const contents = "invalid executable"
	put(t, f, contents)
	probe := target{program: f, owner: uint32(os.Getuid()), digest: fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))}
	if _, err := binaryFor(probe); !errors.Is(err, badImage) {
		t.Error("accepted a non-ELF bootstrap")
	}
	if err := os.Symlink(f, f+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedFile(f+".link", probe.owner); !errors.Is(err, badImage) {
		t.Error("accepted symlink")
	}
	if err := os.Chmod(f, 0o770); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedFile(f, probe.owner); !errors.Is(err, badImage) {
		t.Error("accepted group-writable file")
	}
}

func TestEnsureLocks(t *testing.T) {
	p := harnessTree(t)
	dir := filepath.Join(p.login, "locks")
	for range 2 {
		if err := ensureLocks(p.login); err != nil || !private(dir) {
			t.Fatalf("could not provision private locks: %v", err)
		}
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := ensureLocks(p.login); !errors.Is(err, badLogin) {
		t.Fatal("group-readable locks admitted")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.home, dir); err != nil {
		t.Fatal(err)
	}
	if err := ensureLocks(p.login); !errors.Is(err, badLogin) {
		t.Fatal("symlinked locks admitted")
	}
}

func TestIsolatedLoopback(t *testing.T) {
	lo := net.Interface{Flags: net.FlagLoopback | net.FlagUp}
	other := net.Interface{Flags: net.FlagUp}
	ipv4 := &net.IPNet{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(8, 32)}
	ipv6 := &net.IPNet{IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)}
	nonlocal := &net.IPNet{IP: net.IPv4(192, 0, 2, 1), Mask: net.CIDRMask(24, 32)}
	if !isolatedLoopback([]net.Interface{lo}, []net.Addr{ipv4, ipv6}) {
		t.Fatal("rejected active isolated loopback")
	}
	for _, ifaces := range [][]net.Interface{nil, {lo, other}, {other}, {{Flags: net.FlagLoopback}}} {
		if isolatedLoopback(ifaces, []net.Addr{ipv4}) {
			t.Error("accepted interface set without isolated active loopback")
		}
	}
	for _, addrs := range [][]net.Addr{nil, {ipv6}, {ipv4, nonlocal}, {ipv4, &net.IPAddr{}}} {
		if isolatedLoopback([]net.Interface{lo}, addrs) {
			t.Error("accepted unexpected namespace addresses")
		}
	}
}

func TestRunOnly(t *testing.T) {
	base := "run --json --model fixture --git local --no-mcp --no-web --no-memory --mode plan"
	for _, options := range []string{"", " --agent-model fixture=review --effort medium --agents-max 4 --agents-depth 1 --review any",
		" --no-agents --no-recon --budget-usd 0.01"} {
		if !validRun(strings.Fields(base + options + " -- -")) {
			t.Error("rejected JSON model run")
		}
	}
	for _, extra := range []string{"--sandbox docker", "--git local", "--trust-project", "--mode plan", "--unknown",
		"--session-dir /tmp", "--json", "extra", "--no-mcp=false", "--no-mcp", "--model", "--effort --git"} {
		if validRun(strings.Fields(base + " " + extra + " -- -")) {
			t.Errorf("additional argument accepted: %q", extra)
		}
	}
	for _, setting := range []string{"--no-mcp", "--no-web", "--no-memory", "--json", "--model fixture", "--mode plan", "--git local"} {
		if validRun(strings.Fields(strings.Replace(base, setting, "", 1) + " -- -")) {
			t.Errorf("accepted command missing %s", setting)
		}
	}
	for _, args := range [][]string{nil, {"version"}, {"run"}, {"run", "--", "--json"}, {"run", "--json", "--sandbox"}, {"run", "--json", "-sandbox=on"}, {"scan", "--json"}} {
		if validRun(args) {
			t.Errorf("unexpected invocation accepted: %q", args)
		}
	}
}

func TestEvidenceOnlyCLI(t *testing.T) {
	for _, mode := range []string{"login", "literal-marker", "evidence", "evidence-team"} {
		if !validRun(fixtureRun(mode)) {
			t.Fatalf("rejected %s profile", mode)
		}
	}
	single := strings.Join(fixtureRun("evidence"), " ")
	team := strings.Join(fixtureRun("evidence-team"), " ")
	for _, invalid := range []string{
		"--evidence-only", "--evidence-only check", "--evidence-only " + bootstrap,
		"--evidence-only " + single,
		strings.Replace(single, "--evidence-only run", "run --evidence-only", 1),
		strings.Replace(single, "--evidence-only", "--evidence-only=1", 1),
		strings.Replace(single, "--no-agents", "", 1),
		strings.Replace(single, "--no-recon", "--review any", 1),
		strings.Replace(single, "--no-agents", "--no-agents --review any", 1),
		strings.Replace(single, "--no-agents", "--no-agents --agent-model fixture-evidence=review", 1),
		strings.Join(fixtureRun("invalid-team"), " "),
		strings.Replace(team, "--no-recon", "--no-agents --no-recon", 1),
		strings.Replace(team, "=review", "=work", 1),
		strings.Replace(team, "--agents-depth 1", "--agents-depth 2", 1),
		strings.Replace(team, "--agents-max 4", "--agents-max 0", 1),
		strings.Replace(team, "--agents-max 4", "--agents-max many", 1),
		strings.Replace(team, "--agents-max 4", "", 1),
	} {
		args := strings.Fields(invalid)
		if validRun(args) {
			t.Fatalf("accepted %q", invalid)
		}
	}
	for _, setting := range []string{"--no-mcp", "--no-web", "--no-memory", "--no-recon", "--json", "--model fixture-evidence", "--mode plan", "--git local"} {
		for _, profile := range []string{single, team} {
			if validRun(strings.Fields(strings.Replace(profile, setting, "", 1))) {
				t.Fatalf("accepted evidence-only invocation without %s", setting)
			}
		}
	}
}

func TestEvidenceOnlyChildEnvironment(t *testing.T) {
	p := paths{}
	for _, inherited := range []string{"", "1", "0", "other"} {
		t.Setenv("ARGUS_RESTRICTED", inherited)
		for _, proxy := range []bool{true, false} {
			base := p.env(target{}, "", proxy, false)
			marked := p.env(target{}, "", proxy, true)
			if slices.ContainsFunc(base, func(v string) bool { return strings.HasPrefix(v, "ARGUS_RESTRICTED=") }) ||
				!slices.Equal(marked, append(base, "ARGUS_RESTRICTED=1")) {
				t.Fatal("marker must be the only change to the rebuilt child environment")
			}
			if os.Getenv("ARGUS_RESTRICTED") != inherited {
				t.Fatal("launcher environment changed")
			}
		}
	}
}
