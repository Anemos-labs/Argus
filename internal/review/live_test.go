package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/reviewer/internal/codemap"
	"github.com/anemos-labs/reviewer/internal/github"
	"github.com/anemos-labs/reviewer/internal/harness"
)

// TestLiveSyntheticReview exercises the actual runner on one self-contained
// consent-policy example. This opt-in test has no GitHub connection and can
// never publish a comment. Use argus-bench for comparisons, not this smoke test.
func TestLiveSyntheticReview(t *testing.T) {
	if os.Getenv("ARGUS_TEST_LIVE") != "1" {
		t.Skip("set ARGUS_TEST_LIVE=1 with a dedicated Sleipnir login for the integration test")
	}
	ctx, stop := context.WithTimeout(t.Context(), 12*time.Minute)
	defer stop()
	cap, err := harness.Preflight(ctx, "sleipnir")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = src
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		b, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	run("init", "-q", "--template=")
	snapshot := func(name string) string {
		folder := filepath.Join("..", "..", "benchmarks", "fixtures", "amber-23", name)
		if err := os.CopyFS(src, os.DirFS(folder)); err != nil {
			t.Fatal(err)
		}
		run("add", "-A")
		run("-c", "user.name=Fixture", "-c", "user.email=test@example.test", "commit", "-qm", name)
		return run("rev-parse", "HEAD")
	}
	base := snapshot("base")
	run("rm", "-q", "-r", "--", ".")
	head := snapshot("head")
	pr := new(github.PullRequest)
	pr.Head.SHA, pr.Base.SHA = head, base
	rep, err := codemap.Analyze(ctx, codemap.Request{Dir: src, CacheDir: filepath.Join(dir, "cache"), Installation: 1, Repo: "tests/wall", Base: base, Head: head})
	if err != nil {
		t.Fatal(err)
	}
	rn := Runner{Cfg: Config{Sleipnir: cap.Binary, Team: 8, Depth: "standard", Budget: 4, Timeout: 10 * time.Minute, Image: "python:3.13-bookworm", ChatGPTFile: os.Getenv("REVIEWER_CHATGPT_FILE")}}
	out := Outcome{Map: &rep}
	r, err := rn.scan(ctx, src, dir, pr, base, &out)
	t.Logf("responding workers %d, input tokens %d, output tokens %d", out.Workers, out.InputTokens, out.OutputTokens)
	if err != nil {
		t.Fatal(err)
	}
	items, withheld := r.actionable()
	t.Logf("phase=%s actionable=%d withheld=%d mapped=%d hunted=%d", r.Phase, len(items), withheld, r.Counts.Mapped, r.Counts.Hunted)
	if len(items) != 1 || withheld != 0 || items[0].at().File != "wall.py" || items[0].at().Line != 5 || items[0].Confirms < 2 {
		t.Error("expected one corroborated consent regression at wall.py line 5")
	}
	if !complete(r) {
		t.Error("missing required checks")
	}
}
