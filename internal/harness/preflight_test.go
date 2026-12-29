package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testBinary(t *testing.T, script string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

func TestInstalledCLI(t *testing.T) {
	binary := os.Getenv("ARGUS_TEST_CLI")
	if binary == "" {
		t.Skip("set ARGUS_TEST_CLI to a trusted Sleipnir executable for offline version/help checks")
	}
	caps, err := Preflight(t.Context(), binary)
	if err != nil || caps.Version != Version {
		t.Fatalf("incompatible installation: %v", err)
	}
}

func TestPreflightOnlyVersionAndHelp(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "omitted")
	t.Setenv("HTTPS_PROXY", "omitted")
	t.Setenv("DOCKER_HOST", "omitted")
	t.Setenv("REVIEWER_ADMIN_TOKEN", "omitted")
	script := strings.Replace(fixture(t, "probe.sh"), "case", `
test -z "$GITHUB_TOKEN$REVIEWER_ADMIN_TOKEN$HTTPS_PROXY$DOCKER_HOST" || exit 3
test "$PWD" = "$HOME" && test "$SLEIPNIR_HOME" = "$HOME/state" || exit 4
case`, 1)
	bin := testBinary(t, script)
	caps, err := Preflight(t.Context(), bin)
	if err != nil || caps.Binary != bin || caps.Version != "v1.22.2" {
		t.Fatalf("compatible CLI rejected: %+v %v", caps, err)
	}
	if _, err := Preflight(t.Context(), "./untrusted"); err == nil {
		t.Fatal("relative executable accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Preflight(ctx, bin); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
}

func TestPreflightFailsClosed(t *testing.T) {
	script := fixture(t, "probe.sh")
	for name, broken := range map[string]string{
		"unsupported release":    strings.Replace(script, "v1.22.2", "v0.1.0", 1),
		"no agent selection":     strings.Replace(script, "agent-model", "unused", 1),
		"no sandbox":             strings.Replace(script, "sandbox", "sandbox-network", 1),
		"delegation required":    strings.Replace(script, "no-agents", "allow-agents", 1),
		"no context switch":      strings.Replace(script, "no-recon", "extra-context", 1),
		"no plan mode":           strings.Replace(script, "plan", "default", 1),
		"no review work":         strings.Replace(script, "MODEL=review", "MODEL=plan", 1),
		"no local Git":           strings.Replace(script, "local", "full", 1),
		"missing medium":         strings.Replace(script, "medium", "max", 1),
		"medium in wrong option": strings.Replace(script, "medium", "max\\n  -other medium", 1),
		"invalid version":        "#!/bin/sh\necho 'private diagnostic'\n",
		"failed launch":          "#!/bin/sh\necho 'private diagnostic' >&2\nexit 1\n",
		"too much output":        "#!/bin/sh\nhead -c 262145 /dev/zero\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Preflight(t.Context(), testBinary(t, broken))
			if err == nil || strings.Contains(err.Error(), "private diagnostic") {
				t.Fatalf("expected sanitized preflight failure: %v", err)
			}
		})
	}
}
