package harness

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fixture(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRequestContract(t *testing.T) {
	c := Config{Team: 12, Depth: "standard", Budget: 4.5}
	args, err := c.RunArgs("-")
	if err != nil {
		t.Fatal(err)
	}
	// Keep the entire allowlist visible. In particular, no swappable model,
	// role, project trust, network, credential or publishing options.
	want := []string{
		"run", "--json", "--model", "chatgpt/gpt-6.3-astra", "--agent-model", "chatgpt/gpt-6.3-astra=review",
		"--effort", "medium", "--agents-max", "12", "--agents-depth", "1", "--review", "any", "--git", "local",
		"--sandbox", "docker=golang:1.26.10-bookworm", "--no-mcp", "--no-web", "--no-memory", "--mode", "plan",
		"--budget-usd", "4.5", "--", "-",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("unexpected review invocation %q", args)
	}
	c.Image = "registry.example:5000/argus/offline@sha256:" + strings.Repeat("a", 64)
	c.Budget = 0
	args, err = c.RunArgs("--trust-project")
	if err != nil || !slices.Contains(args, "docker="+c.Image) || slices.Contains(args, "--budget-usd") ||
		!slices.Equal(args[len(args)-2:], []string{"--", "--trust-project"}) {
		t.Fatalf("expected explicit image and end-of-flags marker: %q %v", args, err)
	}
}

func TestRejectInvalidRequests(t *testing.T) {
	cfg := Config{Team: 8, Depth: "survey"}
	for _, goal := range []string{"", "\t", "x\x00y", "x\xff"} {
		if _, err := cfg.RunArgs(goal); err == nil {
			t.Fatalf("accepted invalid goal %q", goal)
		}
	}
	for _, bad := range []Config{
		{Team: 7, Depth: "deep"},
		{Team: 33, Depth: "deep"},
		{Team: 12, Depth: "other"},
		{Team: 8, Depth: "survey", Budget: -0.1},
		{Team: 8, Depth: "survey", Budget: math.Inf(1)},
		{Team: 8, Depth: "survey", Budget: math.NaN()},
		{Team: 8, Depth: "survey", Image: "golang"},
		{Team: 8, Depth: "survey", Image: "--network=host"},
		{Team: 8, Depth: "survey", Image: "  "},
		{Team: 8, Depth: "survey", Image: "node:lts --sandbox-network"},
		{Team: 8, Depth: "survey", Image: "r/n@sha256:ff"},
	} {
		if _, err := bad.RunArgs("-"); err == nil {
			t.Errorf("invalid run policy accepted %+v", bad)
		}
	}
}
