package review

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Build the comment from real Git objects and the same ephemeral HEAD
// graph, worker evidence and coverage ledger used when reviewing a PR.
func exampleImpact(t *testing.T, restricted bool) *Report {
	t.Helper()
	prior := replaySnapshot{
		"price.ts":         "export function Price(n) { return n }\n",
		"cart.ts":          "import {Price} from './price';\nexport function Cart(n) { return Price(n) }\n",
		"checkout.test.ts": "import {Cart} from './cart';\nexpect(Cart(3)).toBe(3)\n",
		"tax.ts":           "import {Price} from './price';\nexport function Tax(n) { return Price(n)/10 }\n",
		"previous.ts":      "import {Price} from './price';\nexport const Previous=Price(1)\n",
	}
	next := maps.Clone(prior)
	next["price.ts"] = "export function Price(n) { return n*2 }\n"
	next["cart.ts"] = "import {Price} from './price';\nexport function Cart(n) { return Price(n)+1 }\n"
	next["checkout.test.ts"] = "import {Cart} from './cart';\nexpect(Cart(3)).toBe(7)\n"
	next["previous.ts"] = "export const Previous=1\n"
	dir, base, head := replayHistory(t, prior, next)
	cfg := evidenceConfig(t.TempDir())
	graph, err := codemap.Analyze(t.Context(), codemap.Request{Dir: dir, Base: base, Head: head,
		Repo: "sample/shop", Installation: 1, RepositoryID: 7, CacheDir: t.TempDir(), CaptureReviewLinks: func(g codemap.ReviewLinks) { cfg.reviewLinks = g }})
	if err != nil {
		t.Fatal(err)
	}
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	out := Outcome{Head: head, Base: base, Map: &graph, Restricted: restricted}
	rn := Runner{Cfg: cfg}
	r, err := rn.reviewPasses(t.Context(), dir, t.TempDir(), base, webhook.Job{Number: 2}, d, &out, func(string) {},
		func(ctx context.Context, c Config, src, _, base, revision, _ string, part *Outcome, input *changes.Diff) (*Report, harness.Stats, error) {
			if _, err := c.buildEvidence(ctx, src, base, revision, *input, part); err != nil {
				t.Fatal(err)
			}
			count := len(input.Files)
			v := &Report{Base: base, Commit: revision, Phase: "done", Counts: Counts{Files: count, Mapped: count, Shards: count, Hunted: count}}
			for _, f := range input.Files {
				v.Changes = append(v.Changes, Change{File: f.Path, Lines: f.Lines})
			}
			return v, harness.Stats{Workers: 2}, nil
		})
	if err != nil || !complete(r) || out.Coverage.Verified != 4 {
		t.Fatal("invalid example", err)
	}
	return r
}

func TestGitHubShowsConnectedEditsOnly(t *testing.T) {
	t.Parallel()
	r := exampleImpact(t, false)
	body := Walkthrough("sample/shop", 2, r, "")
	for _, want := range []string{"No confirmed findings", "### Where to test", "Test path", "checkout.test.ts:2", "cart.ts:2", "price.ts:1",
		"/blob/" + r.Commit + "/price.ts#L1", "Argus didn’t run tests.", "```mermaid\nflowchart TD", "n1 --> n2", "n2 --> n3", "Excerpts from outside the diff"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
	for _, bad := range []string{"tax.ts", "previous.ts", "return n*2", "| Scope |", "| Review coverage", "independent reviewers reported"} {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected %q", bad)
		}
	}
	if strings.Count(body, "<details>") != strings.Count(body, "</details>") {
		t.Error("unbalanced sections")
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "routes") || strings.Contains(string(raw), "outside") {
		t.Error("retained private evidence")
	}
	r.Phase = "partial"
	if strings.Contains(Walkthrough("sample/shop", 2, r, ""), "Where to test") {
		t.Error("showed unverified route")
	}
	r.Phase = "done"
	r.Commit = strings.Repeat("e", 40)
	if strings.Contains(Walkthrough("sample/shop", 2, r, ""), "Where to test") {
		t.Error("wrong revision")
	}
	if v := exampleImpact(t, true); v.brief.head != "" || len(v.brief.routes) > 0 {
		t.Error("built a private walkthrough for a restricted review")
	}
}

func TestGitHubDiagramHasStrictLabels(t *testing.T) {
	t.Parallel()
	for _, label := range []string{"two.ts", "dir/one.ts", "<a>.ts", "x[y].ts", "Q```.ts", "x&y.ts", "a(1).ts", "z\ntwo.ts", strings.Repeat("X", 60)} {
		r := reviewBrief{routes: []impactRoute{{edits: []Cite{{File: "one.ts"}, {File: "two.ts"}, {File: label}}}}}
		if r.diagram() != "" {
			t.Errorf("ambiguous or unsafe diagram %q", label)
		}
	}
}

func TestGitHubSinceLastReviewUsesPinnedCommits(t *testing.T) {
	head := strings.Repeat("a", 40)
	prev := strings.Repeat("b", 40)
	r := sampleReport(t)
	r.Commit = head
	r.brief = reviewBrief{head: head, since: &ReviewUpdate{From: prev, Files: 4, Changed: 1, Dropped: 1, Paths: []string{"not-shared.ts"}}}
	body := Walkthrough("o/r", 1, r, "")
	if !strings.Contains(body, "/compare/"+prev+".."+head+")") || strings.Contains(body, "not-shared") || !strings.Contains(body, "1 left the diff") {
		t.Fatal("comparison missing or exposed filenames")
	}
	r.brief.since.From = "not-a-sha"
	if strings.Contains(Walkthrough("o/r", 1, r, ""), "Since the last") {
		t.Fatal("invalid previous revision")
	}
}

func TestGitHubQuietSummaryAndNoRawEvidence(t *testing.T) {
	out := savedReportExample()
	out.Coverage = &ReviewCoverage{Paths: 1, Verified: 1, Planned: 1, Completed: 1}
	out.Sources = &ReviewSources{Files: &ContextFiles{Source: 2, Tests: 1, Docs: 3}, DiscussionEnabled: true, Decisions: 3, SearchIssue: "example-private"}
	out.Unresolved = 0
	out.PolicyFailures = nil
	out.SupplyChain = nil
	out.Status = "completed"
	out.Findings = nil
	for _, mode := range []string{"summary", "findings", "threads"} {
		var b string
		if mode == "threads" {
			plan, err := GitHubThreadPlan("o/r", 3, out)
			if err != nil {
				t.Fatal(err)
			}
			b = plan.Body
		} else {
			body, _, _, err := GitHubReportBody("o/r", 3, out, mode)
			if err != nil {
				t.Fatal(err)
			}
			b = body
		}
		for _, want := range []string{"No confirmed findings", "1 of 1 changed path verified", "2 source files · 1 test file · 3 documents"} {
			if !strings.Contains(b, want) {
				t.Error("missing", want)
			}
		}
		for _, bad := range []string{"0 withheld", "0 shown", "0 unverified", "example-private", "Discussion", "|---", "/blob/", "<summary>More", "### Findings", "```mermaid"} {
			if strings.Contains(b, bad) {
				t.Error("unexpected", bad)
			}
		}
	}
}
