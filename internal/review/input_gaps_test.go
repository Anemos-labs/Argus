package review

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestReviewAroundFileLimits(t *testing.T) {
	t.Parallel()
	// The PR and the target branch both descend from fork. The removed
	// file only belongs to fork, and an over-limit caller remains at HEAD.
	dir, fork, head, tip := replayHistoryWithTarget(t,
		replaySnapshot{"old.ts": strings.Repeat("x", 2<<20+1), "value.ts": "export const sum=1\n"},
		replaySnapshot{"value.ts": "export const sum=2\n", "caller.ts": "import {sum} from './value'; void sum\n// uniqueLargeCaller\n" + strings.Repeat("\n", 400001), "asset.bin": "a\x00b"},
		replaySnapshot{"value.ts": "export const sum=1\n", "later.ts": "export const other=1\n"})
	d, err := changes.ReadReview(t.Context(), dir, fork, head)
	if err != nil || d.InventoryComplete || len(d.Pieces) != 1 || !d.CanPlanReview() {
		t.Fatal(err)
	}
	cfg := evidenceConfig(t.TempDir())
	cfg.Rules = []policy.Rule{{Name: "Need test", When: "old.ts", Require: "caller.ts"}}
	rn := Runner{Cfg: cfg}
	out := Outcome{Base: tip, Head: head, Status: "partial", Restricted: true}
	if !rn.checkRequirements(t.Context(), dir, fork, &out, d) || len(out.PolicyFailures) != 1 {
		t.Fatal("an unread trigger was ignored or an unread companion satisfied it")
	}
	calls := 0
	report, err := rn.reviewPasses(t.Context(), dir, t.TempDir(), fork, webhook.Job{Number: 3}, d, &out, func(string) {},
		func(ctx context.Context, c Config, src, _, base, revision, _ string, part *Outcome, input *changes.Diff) (*Report, harness.Stats, error) {
			calls++
			if len(input.Files) != 1 || input.Files[0].Path != "value.ts" || !input.InventoryComplete || input.Partial || input.Truncated {
				t.Fatal("review received an incomplete assignment")
			}
			for _, p := range []string{"old.ts", "caller.ts", "asset.bin"} {
				if !c.live.excluded[p] {
					t.Fatal("omitted file still eligible for optional context", p)
				}
			}
			packet, err := c.buildEvidence(ctx, src, base, revision, *input, part)
			if err != nil || !strings.Contains(packet, "export const sum=2") || strings.Contains(packet, "uniqueLargeCaller") {
				t.Fatal("unexpected worker input", err)
			}
			return &Report{Base: base, Commit: revision, Phase: "done", Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}}, harness.Stats{Workers: 2}, nil
		})
	c := out.Coverage
	if err != nil || calls != 1 || report == nil || complete(report) || report.Phase != "partial" || c.Verified != 1 || c.Paths != 4 ||
		c.Excluded != 2 || c.OverLimit != 2 || c.Binary != 1 || c.Completed != 1 || c.Stop != "" {
		t.Fatal("lost verified path", err, c)
	}
	if !slices.Equal(c.Omissions, []ReviewOmission{{Path: "asset.bin", Reason: "binary"}, {Path: "caller.ts", Reason: "lines"}, {Path: "old.ts", Reason: "size", Source: fork}}) {
		t.Fatal(c.Omissions)
	}
	if result, _ := gateResult("all", out); result != "failure" {
		t.Fatal("lost an independent policy result")
	}
	out.PolicyFailures = nil
	for _, mode := range []string{"summary", "findings"} {
		body, _, _, err := GitHubReportBody("example/repo", 3, out, mode)
		if err != nil || !strings.Contains(body, "1 of 4 changed paths verified") || !strings.Contains(body, "2 files exceeded a review limit.") ||
			strings.Contains(body, "old.ts") || strings.Contains(body, "caller.ts") {
			t.Fatal("incorrect report", mode, err)
		}
	}
	if result, text := gateResult("all", out); result != "neutral" || strings.Contains(text, "2 files") {
		t.Fatal("restricted check", result, text)
	}
	out.Restricted = false
	if result, text := gateResult("all", out); result != "neutral" || !strings.Contains(text, "2 files exceeded") || strings.Contains(text, "old.ts") {
		t.Fatal(result, text)
	}
}

func TestNoReadablePathStillExplainsTheGap(t *testing.T) {
	dir, base, head := replayHistory(t, replaySnapshot{"gone.ts": strings.Repeat("x", 2<<20+1)}, replaySnapshot{})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	rn := Runner{Cfg: evidenceConfig(t.TempDir())}
	out := Outcome{Head: head, Base: base, Status: "partial", Restricted: true}
	if err != nil || !rn.checkRequirements(t.Context(), dir, base, &out, d) {
		t.Fatal("no inventory", err)
	}
	report, err := rn.reviewPasses(t.Context(), dir, "", base, webhook.Job{Number: 5}, d, &out, nil, nil)
	if err != nil || report != nil || out.Coverage.Started != 0 || out.Coverage.OverLimit != 1 || !strings.Contains(out.Coverage.description(), "1 file exceeded") {
		t.Fatal(err, out.Coverage)
	}
}
