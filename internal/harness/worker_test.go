package harness

import (
	"slices"
	"testing"
)

// Inspect only the constructed commands. Never run the launcher, its capability
// probe or Sleipnir. An absolute dummy path also avoids executable lookup.
func TestWorkerCommandRoutes(t *testing.T) {
	const (
		binary   = "/nonexistent/test-sleipnir"
		launcher = "/usr/local/bin/argus-fileonly"
		astra    = "chatgpt/gpt-6.3-astra"
		mixed    = "heimdallm/example/reviewer"
	)
	if FileOnlyLauncher != launcher || FileOnlyBinary != "/usr/local/bin/sleipnir" {
		t.Fatal("file-only execution paths changed")
	}
	for _, route := range []struct {
		name string
		cfg  Config
	}{
		{"docker", Config{}},
		{"file-only", Config{FileOnly: true}},
		{"restricted", Config{FileOnly: true, EvidenceOnly: true}},
	} {
		cfg := route.cfg
		cfg.Depth, cfg.Team, cfg.Budget = "standard", 9, 1.25
		delegated, err := cfg.RunArgs("-")
		if err != nil {
			t.Fatal(err)
		}
		// Mixed groups inherit the routing policy with their own worker count.
		group := cfg
		group.Team = GroupSize(cfg.Team, 2, 0)
		for _, profile := range []struct {
			name string
			args []string
			want []string
		}{
			{"delegated", delegated, []string{
				"run", "--json", "--model", astra, "--agent-model", astra + "=review",
				"--effort", "medium", "--agents-max", "9", "--agents-depth", "1", "--review", "any",
			}},
			{"panel", panelArgs(cfg), []string{
				"run", "--json", "--no-agents", "--no-recon", "--model", astra, "--effort", "medium",
			}},
			{"mixed", group.runArgs("-", mixed, ""), []string{
				"run", "--json", "--model", mixed, "--agent-model", mixed + "=review",
				"--agents-max", "5", "--agents-depth", "1", "--review", "any",
			}},
		} {
			t.Run(route.name+"/"+profile.name, func(t *testing.T) {
				// Every builder includes the sandbox, even when the final
				// command will be routed to the fixed file-only launcher.
				want := append(profile.want, "--git", "local")
				sandbox := len(want)
				want = append(want, "--sandbox", "docker="+DefaultImage,
					"--no-mcp", "--no-web", "--no-memory", "--mode", "plan")
				if cfg.EvidenceOnly && profile.name != "panel" {
					want = append(want, "--no-recon")
				}
				want = append(want, "--budget-usd", "1.25", "--", "-")
				if !slices.Equal(profile.args, want) {
					t.Fatalf("unexpected input argv %q, want %q", profile.args, want)
				}
				cmd := cfg.Command(t.Context(), binary, profile.args)
				if !slices.Equal(profile.args, want) {
					t.Fatal("routing mutated the reusable argv")
				}
				path := binary
				if cfg.FileOnly {
					path = launcher
					want = slices.Delete(want, sandbox, sandbox+2)
					if cfg.EvidenceOnly {
						want = append([]string{"--evidence-only"}, want...)
					}
				}
				want = append([]string{path}, want...)
				if cmd.Path != path || !slices.Equal(cmd.Args, want) {
					t.Fatalf("unexpected executable %q and argv %q, want %q", cmd.Path, cmd.Args, want)
				}
				if cmd.Process != nil || cmd.ProcessState != nil {
					t.Fatal("command construction started a process")
				}
			})
		}
	}
}

func TestWorkerEvidenceOnlyRejectsOrdinaryRoute(t *testing.T) {
	cfg := Config{EvidenceOnly: true, Team: 8, Depth: "standard"}
	if args, err := cfg.RunArgs("-"); err == nil || args != nil {
		t.Fatal("accepted evidence-only mode without the packaged launcher")
	}
	if cmd := cfg.Command(t.Context(), "/nonexistent/fallback", []string{"run"}); cmd.Err == nil || cmd.Path != "" {
		t.Fatal("selected a fallback executable for evidence-only mode")
	}
}

func TestWorkerFileOnlyHonorsEndOfFlags(t *testing.T) {
	cfg := Config{Team: 8, Depth: "deep", FileOnly: true, EvidenceOnly: true}
	args, err := cfg.RunArgs("--sandbox")
	if err != nil {
		t.Fatal(err)
	}
	cmd := cfg.Command(t.Context(), "/nonexistent/test-sleipnir", args)
	if cmd.Path != FileOnlyLauncher || len(cmd.Args) < 3 ||
		!slices.Equal(cmd.Args[len(cmd.Args)-2:], []string{"--", "--sandbox"}) ||
		slices.Contains(cmd.Args[:len(cmd.Args)-2], "--sandbox") {
		t.Fatalf("misinterpreted a literal goal as an option: %q", cmd.Args)
	}
}

func TestWorkerFileOnlyRejectsExplicitImage(t *testing.T) {
	for _, image := range []string{DefaultImage, "example.test/reviewer:v1"} {
		cfg := Config{Team: 8, Depth: "standard", Image: image}
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		cfg.FileOnly = true
		if cfg.Validate() == nil {
			t.Fatal("accepted explicit Docker image for a file-only worker")
		}
		if args, err := cfg.RunArgs("-"); err == nil || args != nil {
			t.Fatalf("invalid image policy produced a runnable invocation %q", args)
		}
	}
}
