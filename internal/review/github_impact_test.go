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
	r, out := shopReview(t, restricted, nil)
	if out.TestFocus == nil || out.TestFocus.Tests != 1 || out.TestFocus.Edits != 2 || out.TestFocus.Outside != 0 {
		t.Fatal("expected one edited test with two verified links", out.TestFocus)
	}
	return r
}

func shopReview(t *testing.T, restricted bool, unchanged replaySnapshot) (*Report, Outcome) {
	t.Helper()
	prior := replaySnapshot{
		"price.ts":         "export function Price(n) { return n }\n",
		"cart.ts":          "import {Price} from './price';\nexport function Cart(n) { return Price(n) }\n",
		"checkout.test.ts": "import {Cart} from './cart';\nexpect(Cart(3)).toBe(3)\n",
		"tax.ts":           "import {Price} from './price';\nexport function Tax(n) { return Price(n)/10 }\n",
		"previous.ts":      "import {Price} from './price';\nexport const Previous=Price(1)\n",
	}
	maps.Copy(prior, unchanged)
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
	out.Status = "completed"
	return r, out
}

func TestGitHubShowsWhyToRunExistingTests(t *testing.T) {
	t.Parallel()
	files := replaySnapshot{
		"shipping.test.ts": "import {Cart} from './cart';\nexpect(Cart(2)).toBe(2)\n",
		"cost.test.ts":     "import {Price} from './price';\nexpect(Price(1)).toBe(1)\n",
	}
	report, out := shopReview(t, false, files)
	// The shipping test links to both edits, and the cost test to one.
	// Neither the three paths nor the edited test increase the count of
	// distinct endpoints that have an unchanged test.
	want := TestFocus{Head: out.Head, Base: out.Base, Tests: 3, Edits: 2, Outside: 2, OutsideEdits: 2, SharedEdits: 2}
	if out.TestFocus == nil || *out.TestFocus != want {
		t.Fatal("incorrect test or edit counts", out.TestFocus)
	}
	check := func(body string, ordinary bool) {
		t.Helper()
		tip := strings.Index(body, "**Run the unchanged tests too**")
		if tip < 0 || tip >= strings.Index(body, "<summary>Find tests to run") ||
			strings.Count(body, "[!TIP]") != 1 || !strings.Contains(body, "2 unchanged test files → 2 edited files") ||
			!strings.Contains(body, "Tests in this PR also link to **2** of those edited files.") ||
			!strings.Contains(body, "didn’t run tests") || strings.Contains(body, "shipping.test.ts") ||
			strings.Contains(body, "cost.test.ts") || !ordinary && strings.Contains(body, ".ts") {
			t.Fatal("expected a single visible action with no extra paths", body)
		}
	}
	check(Walkthrough("sample/shop", 2, report, ""), true)
	_, out = shopReview(t, true, files)
	for _, mode := range []string{"summary", "findings"} {
		body, _, _, err := GitHubReportBody("sample/shop", 2, out, mode)
		if err != nil {
			t.Fatal(err)
		}
		check(body, false)
	}
	plan, err := GitHubThreadPlan("sample/shop", 2, out)
	if err != nil {
		t.Fatal(err)
	}
	check(plan.Body, false)
	check(plan.linkedBody(nil), false)
}

func TestGitHubShowsConnectedEditsOnly(t *testing.T) {
	t.Parallel()
	r := exampleImpact(t, false)
	r.brief.citations = &ContextCitations{Edits: 2, Source: 1}
	body := Walkthrough("sample/shop", 2, r, "")
	for _, want := range []string{"No confirmed findings", "### Where to test", "Find tests to run · 1 test file → 2 edited files", "argus check --base " + r.Base + " --head " + r.Commit + " --tests=first", "Test path", "checkout.test.ts:2", "cart.ts:2", "price.ts:1",
		"/blob/" + r.Commit + "/price.ts#L1", "Argus didn’t run tests.", "```mermaid\nflowchart TD", "n1 --> n2", "n2 --> n3", "Excerpts from outside the diff", "Reviewers cited 1 of 1 outside file in predictions about 2 edited lines."} {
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

func TestImpactLinksPreferEvidenceOverImport(t *testing.T) {
	locations := map[string]Cite{}
	var changes []Change
	for _, file := range []string{"a.ts", "b.ts", "c.ts", "d.ts"} {
		locations[file] = Cite{File: file, Line: 2}
		changes = append(changes, Change{File: file, Lines: [][2]int{{2, 2}, {32, 41}}},
			Change{File: file, Lines: [][2]int{{97, 98}}})
	}
	items := []Finding{
		{Anchor: &Cite{File: "omitted.ts", Line: 2}},
		{Anchor: &Cite{File: "b.ts", Line: 10}},
		{Anchor: &Cite{File: "a.ts", Line: 98, Quote: "do not retain"}},
		{Anchor: &Cite{File: "a.ts", Line: 32}},
	}
	var cited citations
	for _, at := range []caseLocation{{"a.ts", 34}, {"b.ts", 41}, {"b.ts", 36}, {"c.ts", 8}, {"omitted.ts", 2}} {
		cited.add(at, "support.ts")
	}
	priority := impactLines(locations, changes, items, cited)
	if len(locations) != 4 || priority["a.ts"] <= priority["b.ts"] || priority["b.ts"] <= priority["c.ts"] || len(priority) != 2 {
		t.Fatal("unexpected priorities", priority)
	}
	for file, line := range map[string]int{"a.ts": 98, "b.ts": 36, "c.ts": 2, "d.ts": 2} {
		if locations[file] != (Cite{File: file, Line: line}) {
			t.Errorf("unexpected target for %s", file)
		}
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
	r.brief = reviewBrief{head: head, locations: &LocationChanges{Moved: 1, PriorOnly: 2}, since: &ReviewUpdate{From: prev, Files: 4, Changed: 1, Dropped: 1, Paths: []string{"not-shared.ts"}}}
	body := Walkthrough("o/r", 1, r, "")
	if !strings.Contains(body, "/compare/"+prev+".."+head+")") || strings.Contains(body, "not-shared") || !strings.Contains(body, "1 left the diff") {
		t.Fatal("comparison missing or exposed filenames")
	}
	if !strings.Contains(body, "1 possible move") || !strings.Contains(body, "2 no longer flagged") {
		t.Fatal("missing comparison counts")
	}
	r.brief.since.From = "not-a-sha"
	if v := Walkthrough("o/r", 1, r, ""); strings.Contains(v, "Since the last") || strings.Contains(v, "Finding locations") {
		t.Fatal("invalid previous revision")
	}
}

func TestGitHubQuietSummaryAndNoRawEvidence(t *testing.T) {
	out := savedReportExample()
	out.Coverage = &ReviewCoverage{Paths: 1, Verified: 1, Planned: 1, Completed: 1}
	out.Sources = &ReviewSources{Files: &ContextFiles{Source: 2, Tests: 1, Docs: 3}, Citations: &ContextCitations{Source: 2, Tests: 1, Edits: 1}, DiscussionEnabled: true, Decisions: 3, SearchIssue: "example-private"}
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
		for _, want := range []string{"No confirmed findings", "1 of 1 changed path verified", "2 source files · 1 test file · 3 documents", "Reviewers cited 3 of 6 outside files in predictions about 1 edited line."} {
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

func TestLocationChangeSummaryLimits(t *testing.T) {
	t.Parallel()
	for _, c := range []LocationChanges{{New: 1, Same: 1}, {PriorOnly: -1, New: 1}, {Same: 1, PriorOnly: MaxFindingSummaries}, {New: -1, Same: 2}} {
		if c.markdown(1) != "" {
			t.Error("inconsistent comparison", c)
		}
	}
	if v := (&LocationChanges{PriorOnly: 2}).markdown(0); !strings.Contains(v, "2 no longer flagged") || strings.Contains(v, "fixed") {
		t.Error(v)
	}
	if (&LocationChanges{}).markdown(0) != "" {
		t.Fatal("empty comparison")
	}
}
