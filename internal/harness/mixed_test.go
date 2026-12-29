package harness

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateModels(t *testing.T) {
	if ValidateModels(nil) != nil {
		t.Fatal("default subscription profile rejected")
	}
	if err := ValidateModels([]string{"heimdallm/z-ai/glm-5.3-flash", "heimdallm/example/two_0"}); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{
		"", "one", Model, "https://models.example/a/b", "heimdallm/a", "heimdallm/a/b/c",
		"heimdallm/../b", "heimdallm/a/b:custom", "heimdallm/a/b=code", "heimdallm/a/b?route=c",
		"heimdallm/a/b\n", " heimdallm/a/b", "heimdallm/a/b --agent-model", "heimdallm/a/" + strings.Repeat("x", 201),
	} {
		if err := ValidateModels([]string{candidate}); err == nil {
			t.Fatalf("accepted model ID %q", candidate)
		}
	}
	if ValidateModels([]string{"heimdallm/a/b", "heimdallm/a/b"}) == nil || ValidateModels(make([]string, 9)) == nil {
		t.Fatal("accepted duplicate or oversized roster")
	}
}

func testKey(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider-key")
	if err := os.WriteFile(path, []byte("fixture-provider-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckHeimdallmKey(t *testing.T) {
	path := testKey(t)
	if err := CheckHeimdallmKey(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := CheckHeimdallmKey(path); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "relative", link, filepath.Dir(path), filepath.Join(t.TempDir(), "missing")} {
		if CheckHeimdallmKey(bad) == nil {
			t.Fatal("accepted invalid key location")
		}
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if CheckHeimdallmKey(path) == nil {
		t.Fatal("accepted group-readable key")
	}
	for _, bad := range []string{"", " ", "x\nother=value", "\tkey", "x\x00a", strings.Repeat("x", maxKey+1)} {
		file := filepath.Join(t.TempDir(), "bad")
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readKey(file); err == nil {
			t.Fatal("accepted invalid key data")
		}
	}
}

func mixedFixture(t *testing.T) (binary, key, src, parent string) {
	t.Helper()
	// The only executable used in these tests is a local fixture. No actual
	// Sleipnir command, credential, network connection or Docker is involved.
	script := "#!/bin/sh\nif [ \"$1\" != run ] || [ \"$2\" = --help ]; then\n" +
		fixture(t, "probe.sh") + "\nexit 0\nfi\n" + fixture(t, "team.sh")
	binary = testBinary(t, script)
	parent = t.TempDir()
	src = filepath.Join(parent, "src")
	if err := os.MkdirAll(filepath.Join(src, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"GITHUB_TOKEN", "REVIEWER_CHATGPT_FILE", "HEIMDALLM_API_KEY", "OPENAI_API_KEY", "HEIMDALLM_API_KEY_FILE"} {
		t.Setenv(name, "must-not-propagate")
	}
	return binary, testKey(t), src, parent
}

func mixedPrompt(workers int, perspective string) string {
	return fmt.Sprintf("workers=%d\n%s\n", workers, perspective)
}

func TestMixedDistinctConcurrentSessions(t *testing.T) {
	bin, key, src, parent := mixedFixture(t)
	cfg := Config{Team: 11, Depth: "deep", Image: "offline:fixture", Budget: 4}
	var activity activityLog
	cfg.Progress = activity.record
	models := []string{"heimdallm/example/team-a", "heimdallm/example/team-b", "heimdallm/example/team-c"}
	perspectives := map[string]bool{}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	answers, stats, err := Mixed(ctx, cfg, bin, key, src, parent, models, func(workers int, perspective string) string {
		perspectives[perspective] = true
		return mixedPrompt(workers, perspective)
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.CheckMixed(cfg.Team) != nil || stats.Check(cfg.Team) == nil || stats.Workers != 11 || stats.Steps != 3 ||
		stats.InputTokens != 170 || stats.OutputTokens != 17 || stats.CostUSD != 0.75 || stats.Plan || stats.Error {
		t.Fatalf("invalid usage %+v", stats)
	}
	if len(answers) != 14 || len(perspectives) != 3 {
		t.Fatalf("missing answers or perspectives: %d %d", len(answers), len(perspectives))
	}
	if stats.Groups == nil || len(stats.Groups.Items) != 3 {
		t.Fatal("missing per-model accounting")
	}
	completed := activity.completed(t, len(models), stats)
	homes := map[string]bool{}
	for i, workers := range []int{4, 4, 3} {
		group := stats.Groups.Items[i]
		if a := completed[i]; a.Workers != workers || a.InputTokens != group.Usage.InputTokens || a.OutputTokens != group.Usage.OutputTokens {
			t.Error("mixed-model activity did not match roster order")
		}
		agents := completed[i].Agents
		if len(agents) != workers+1 || agents[0] != (AgentActivity{Events: 1, Responses: 1, Replied: true, Main: true}) {
			t.Fatal("incorrect mixed group participants")
		}
		for _, agent := range agents[1:] {
			if agent != (AgentActivity{Events: 2, Responses: 1, Replied: true}) {
				t.Fatal("incorrect mixed worker activity")
			}
		}
		if group.Usage.Groups != nil || group.Usage.Workers != workers || group.Usage.CostUSD != .25 || !perspectives[group.Focus] {
			t.Error("incorrect usage for model", i)
		}
		prefix := fmt.Sprintf("m%d/", i+1)
		if answers[prefix+"main"] != "coordinator "+models[i] || answers[prefix+"review-1"] != "worker "+models[i] {
			t.Fatal("colliding or mislabeled group responses")
		}
		b, err := os.ReadFile(filepath.Join(parent, fmt.Sprintf("part-%c", 'a'+i)))
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(b))
		if len(fields) != 3 || fields[0] != fmt.Sprint(workers) || fields[1] != "1.333333" {
			t.Fatal("wrong worker or budget allocation")
		}
		home := fields[2]
		if homes[home] || filepath.Dir(home) != parent {
			t.Fatal("shared or misplaced state")
		}
		homes[home] = true
		if _, err := os.Lstat(home); !os.IsNotExist(err) {
			t.Fatal("home not cleaned up")
		}
	}
}

func TestMixedAllModelsRequired(t *testing.T) {
	bin, key, src, parent := mixedFixture(t)
	cfg := Config{Team: 8, Depth: "standard", Image: "offline:fixture", Budget: 8}
	for _, bad := range []string{"short", "over", "missing", "echo", "reject", "mismatch", "subscription", "pause"} {
		t.Run(bad, func(t *testing.T) {
			timeout := 3 * time.Second
			if bad == "pause" {
				timeout = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			models := []string{"heimdallm/example/good", "heimdallm/example/" + bad}
			answers, stats, err := Mixed(ctx, cfg, bin, key, src, parent, models, mixedPrompt)
			if err == nil || answers != nil || !stats.Error || strings.Contains(err.Error(), "fixture-provider-key") {
				t.Fatal("failed group was accepted or raw error escaped")
			}
			if bad != "pause" && !strings.HasPrefix(GroupFailure(err), "Heimdallm group 2 failed.") {
				t.Fatal("missing safe group number", GroupFailure(err))
			}
			left, err := filepath.Glob(filepath.Join(parent, "argus-home-*"))
			if err != nil || len(left) != 0 {
				t.Fatal("group state left behind")
			}
		})
	}
}

func TestMixedFullRosterAndSiblingCancellation(t *testing.T) {
	bin, key, src, parent := mixedFixture(t)
	cfg := Config{Team: 8, Depth: "standard", Image: "offline:fixture", Budget: 8}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var models []string
	for i := range 8 {
		models = append(models, fmt.Sprintf("heimdallm/example/model-%d", i))
	}
	answers, stats, err := Mixed(ctx, cfg, bin, key, src, parent, models, mixedPrompt)
	if err != nil || len(answers) != 16 || stats.CheckMixed(8) != nil || stats.Workers != 8 || stats.Steps != 8 {
		t.Fatalf("full roster failed: %+v %v", stats, err)
	}
	// The sleeping fixture cannot finish in the available time. Failure in
	// its sibling must stop both promptly without exhausting the deadline.
	models = []string{"heimdallm/example/pause", "heimdallm/example/reject"}
	answers, stats, err = Mixed(ctx, cfg, bin, key, src, parent, models, mixedPrompt)
	if err == nil || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || answers != nil || !stats.Error {
		t.Fatalf("sibling cancellation failed: %+v %v", stats, err)
	}
}

func TestMixedPreconditions(t *testing.T) {
	bin, key, src, parent := mixedFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cfg := Config{Team: 8, Depth: "survey", Image: "offline:fixture", Budget: 4}
	models := []string{"heimdallm/example/a"}
	if _, _, err := Mixed(ctx, cfg, bin, key, src, parent, models, mixedPrompt); err != nil {
		t.Fatal(err)
	}
	for _, n := range []float64{0, 1e-9, math.Inf(1)} {
		c := cfg
		c.Budget = n
		if _, _, err := Mixed(ctx, c, bin, key, src, parent, models, mixedPrompt); err == nil {
			t.Fatal("unbounded group budget")
		}
	}
	check := func(_ map[string]string, stats Stats, err error) {
		t.Helper()
		if err == nil || !stats.Error {
			t.Fatal("invalid group configuration accepted")
		}
	}
	check(Mixed(context.Background(), cfg, bin, key, src, parent, models, mixedPrompt))
	check(Mixed(ctx, cfg, bin, key, src, parent, nil, mixedPrompt))
	check(Mixed(ctx, cfg, bin, key, src, parent, []string{Model}, mixedPrompt))
	check(Mixed(ctx, cfg, bin, key, src, src, models, mixedPrompt))
	check(Mixed(ctx, cfg, bin, key, src, parent, models, nil))
	check(Mixed(ctx, cfg, bin, key, src, parent, models, func(int, string) string { return "" }))
	if err := os.WriteFile(filepath.Join(src, "key"), []byte("fixture-provider-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	check(Mixed(ctx, cfg, bin, filepath.Join(src, "key"), src, parent, models, mixedPrompt))
}

func TestGroupFailureDiscardsPrivateDetails(t *testing.T) {
	raw := fmt.Errorf("private payload")
	g := group{index: 1, config: Config{Team: 4}, stats: Stats{InputTokens: 120, Workers: 2}}
	if got := GroupFailure(g.failure(raw)); got != "Heimdallm group 2 failed. 2 of 4 required workers returned a finished response." || strings.Contains(GroupFailure(raw), "private") {
		t.Fatal("unexpected public diagnosis", got)
	}
}

func TestHeimdallmLargeRoster(t *testing.T) {
	bin, key, src, parent := mixedFixture(t)
	cfg := Config{Team: 256, Depth: "standard", Image: "offline:fixture", Budget: 25}
	if _, err := cfg.RunArgs("-"); err == nil {
		t.Fatal("subscription route must keep its own limit")
	}
	for _, n := range []int{1, 5, 8} {
		models := make([]string, n)
		for i := range models {
			models[i] = fmt.Sprintf("heimdallm/example/fixture%d", i)
		}
		var activity activityLog
		cfg.Progress = activity.record
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		answers, stats, err := Mixed(ctx, cfg, bin, key, src, parent, models, mixedPrompt)
		cancel()
		if err != nil || len(answers) != 256+n || stats.Workers != 256 || stats.CheckMixed(256) != nil || stats.Check(256) == nil {
			t.Fatalf("%d groups returned %d answers for %d workers: %v", n, len(answers), stats.Workers, err)
		}
		for i, group := range activity.completed(t, n, stats) {
			want := GroupSize(256, n, i)
			if group.Workers != want || len(group.Agents) != want+1 {
				t.Fatalf("group %d: got %d workers and %d signals", i, group.Workers, len(group.Agents))
			}
		}
	}
	cfg.Team++
	if cfg.ValidateMixed() == nil {
		t.Fatal("accepted over-limit team")
	}
}
