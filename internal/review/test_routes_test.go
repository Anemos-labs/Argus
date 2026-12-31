package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func TestLiveReviewFollowsTestThroughRenamedCallers(t *testing.T) {
	t.Parallel()
	padding := strings.Repeat("// unrelated setup\n", 900)
	files := replaySnapshot{
		"price.ts":               "export function EstimatePrice() { return 10 }\n",
		"shop/cart.ts":           "import {EstimatePrice} from '../price';\n" + padding + "export function cartAmount() { return EstimatePrice() }\n",
		"checkout/submit.ts":     "import {cartAmount} from '../shop/cart';\n" + padding + "export function submitOrder() { return cartAmount() }\n",
		"checks/payment.test.ts": "import {submitOrder} from '../checkout/submit';\n" + padding + "expect(submitOrder()).toEqual(10)\n",
	}
	// Names alone would fill the packet and crowd out the middle
	// of the path from the changed function to the assertion.
	for i := range 24 {
		files[fmt.Sprintf("other/similar%d.ts", i)] = padding + "// EstimatePrice()\n"
	}
	next := maps.Clone(files)
	next["price.ts"] = "export function EstimatePrice() { return 11 }\n"
	dir, base, head := replayHistory(t, files, next)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	var routes codemap.ReviewLinks
	m, err := codemap.Analyze(t.Context(), codemap.Request{Dir: dir, Base: base, Head: head,
		Repo: "org/shop", Installation: 1, RepositoryID: 11, CacheDir: t.TempDir(),
		CaptureReviewLinks: func(g codemap.ReviewLinks) { routes = g }})
	if err != nil {
		t.Fatal(err)
	}
	// The UI and provider see only a sample. Verify that routes do not
	// depend on either the sample or a file name match.
	m.Links, m.ImpactedPaths, m.TestPaths, m.Paths = nil, nil, nil, nil
	passes, _ := planPasses(d, batchPathBytes)
	if len(passes) != 1 {
		t.Fatal("expected one assignment")
	}
	for _, excluded := range []string{"", "shop/cart.ts", "checkout/submit.ts", "checks/payment.test.ts"} {
		out := Outcome{Head: head, Base: base, Restricted: true, Map: &m}
		cfg := Config{reviewLinks: routes, FileOnly: true, Models: []string{"heimdallm/example/a"}}.forReview(&out)
		if excluded != "" {
			cfg.FixturePaths = []string{path.Dir(excluded) + "/**"}
		}
		cfg.live.scope(d, passes)
		var search searchRoom
		packet, err := cfg.prepareEvidence(t.Context(), dir, base, head, passes[0], &out, &search)
		if err != nil || !strings.Contains(packet, passes[0].Context) || out.Sources == nil {
			t.Fatal("missing assigned diff", err)
		}
		if excluded != "" {
			if cfg.live.library.Contains(excluded) || strings.Contains(packet, excluded) || strings.Contains(packet, "payment.test.ts") ||
				out.Sources.Tests != 0 || out.Sources.TestRoutes != 0 || strings.Contains(packet, "test_route ") {
				t.Error("route crossed excluded file", excluded)
			}
			continue
		}
		const route = `test_route ["checks/payment.test.ts","checkout/submit.ts","shop/cart.ts","price.ts"]`
		if strings.Count(packet, route) != 1 || out.Sources.TestRoutes != 1 || len(packet)+search.budget+len(extraHeader) > maxEvidenceSource {
			t.Fatal("expected a complete test path without displacing lookup space")
		}
		for _, want := range []string{"return EstimatePrice()", "return cartAmount()", "expect(submitOrder()).toEqual(10)"} {
			if !strings.Contains(packet, want) {
				t.Error("missed behavior behind indirect test", want)
			}
		}
		if len(packet) > maxEvidenceSource || out.Sources.Files == nil || out.Sources.Files.Edited != 1 || out.Sources.Files.Tests != 1 || out.Sources.Files.Source < 2 {
			t.Fatal("incorrect context counts", out.Sources.Files)
		}
		ordinary := out
		ordinary.Restricted = false
		ordinary.Coverage = &ReviewCoverage{Paths: 1, Verified: 1}
		report := &Report{Phase: "done", Commit: head, Base: base, Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1},
			Changes: []Change{{File: "price.ts", Lines: [][2]int{{1, 1}}}}}
		// Missing or unfinished ledger entries cannot be counted, even
		// if the same file already has one verified section.
		out.Coverage = &ReviewCoverage{Paths: 2, Verified: 1}
		out.Status = "partial"
		for _, incomplete := range []map[string]int{nil, {"price.ts": 1}} {
			cfg.live.prepareTestFocus(report, &out, incomplete)
			if out.TestFocus != nil {
				t.Fatal("promoted a partial file")
			}
		}
		verified := map[string]int{"price.ts": 0}
		cfg.live.prepareTestFocus(report, &out, verified)
		if out.TestFocus == nil || *out.TestFocus != (TestFocus{Head: head, Base: base, Tests: 1, Outside: 1, Edits: 1, OutsideEdits: 1}) {
			t.Fatal("missing restricted test action", out.TestFocus)
		}
		thread, e := GitHubThreadPlan("org/shop", 1, out)
		if e != nil || !strings.Contains(thread.Body, "1 test file is outside this PR.") || strings.Contains(thread.Body, ".ts") {
			t.Fatal("expected only a count and revision command", e)
		}
		cfg.live.prepareBrief(report, &ordinary)
		body := Walkthrough("org/shop", 1, report, "")
		if !strings.Contains(body, "Test outside this PR → 2 other files → [`price.ts:1`]") ||
			strings.Contains(body, "payment.test.ts") || strings.Contains(body, "cart.ts") || strings.Contains(body, "submit.ts") || strings.Contains(body, "```mermaid") {
			t.Error("expected a private test hint without supporting filenames", body)
		}
		// A file appearing only in the graph cannot supply a published hint.
		report.brief = reviewBrief{}
		delete(cfg.live.files.paths, "shop/cart.ts")
		cfg.live.prepareTestFocus(report, &out, verified)
		if out.TestFocus != nil {
			t.Fatal("unseen intermediary used in test count")
		}
		cfg.live.prepareBrief(report, &ordinary)
		if len(report.brief.routes) > 0 {
			t.Error("unseen dependency used in suggested test")
		}
		data, err := json.Marshal(out)
		if err != nil || strings.Contains(string(data), "payment.test.ts") || strings.Contains(string(data), "submitOrder") {
			t.Fatal("transient routes or source retained")
		}
	}
}

func TestLiveReviewShowsScriptLaunchInLongTest(t *testing.T) {
	t.Parallel()
	padding := strings.Repeat("// other behavior\n", 920)
	before := replaySnapshot{
		"src/round.mjs": "export function roundCost(cost) { return Math.ceil(cost) }\n",
		"cli/show.mjs":  "import {roundCost} from '../src/round.mjs';\n" + padding + "console.log(roundCost(11.2));\n",
		"tests/output.test.cjs": "const {spawnSync} = require('node:child_process');\n" + padding +
			"const result = spawnSync(process.execPath, ['../cli/show.mjs'], {cwd:__dirname});\n" +
			"assert.equal(result.stdout.toString().trim(), '12');\n" + padding,
	}
	next := maps.Clone(before)
	next["src/round.mjs"] = "export function roundCost(cost) { return Math.floor(cost) }\n"
	dir, base, head := replayHistory(t, before, next)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	var routes codemap.ReviewLinks
	m, err := codemap.Analyze(t.Context(), codemap.Request{Dir: dir, Base: base, Head: head,
		Repo: "org/cli", Installation: 1, RepositoryID: 77, CacheDir: t.TempDir(),
		CaptureReviewLinks: func(g codemap.ReviewLinks) { routes = g }})
	if err != nil {
		t.Fatal(err)
	}
	m.Links, m.ImpactedPaths, m.TestPaths, m.Paths = nil, nil, nil, nil
	passes, _ := planPasses(d, batchPathBytes)
	if len(passes) != 1 {
		t.Fatal(len(passes))
	}
	out := Outcome{Head: head, Base: base, Restricted: true, Map: &m}
	cfg := Config{reviewLinks: routes, FileOnly: true, Models: []string{"heimdallm/example/a"}}.forReview(&out)
	cfg.live.scope(d, passes)
	var search searchRoom
	packet, err := cfg.prepareEvidence(t.Context(), dir, base, head, passes[0], &out, &search)
	if err != nil || len(packet) > maxEvidenceSource {
		t.Fatal("bad packet", err, len(packet))
	}
	for _, want := range []string{"console.log(roundCost(11.2))", "spawnSync(process.execPath", "assert.equal(result.stdout",
		`test_route ["tests/output.test.cjs","cli/show.mjs","src/round.mjs"]`} {
		if !strings.Contains(packet, want) {
			t.Error("missed", want)
		}
	}
	data, err := json.Marshal(out)
	if err != nil || strings.Contains(string(data), "output.test.cjs") || strings.Contains(string(data), "spawnSync(") {
		t.Fatal("retained excerpts")
	}
}

func TestLiveReviewTestLossNeedsAnAssignedEditAndScreenedSource(t *testing.T) {
	t.Parallel()
	files := replaySnapshot{
		"test_cart.py": "from checkout import value\nassert value==2\n",
		"checkout.py":  "from core.tax import value\n",
		"core/tax.py":  "value=2\n",
		"unrelated.py": "other=True\n",
	}
	next := maps.Clone(files)
	next["test_cart.py"] = "assert True\n"
	next["checkout.py"] = "from core.tax import value\nready=True\n"
	next["unrelated.py"] = "other=False\n"
	dir, base, head := replayHistory(t, files, next)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || len(d.Pieces) != 3 {
		t.Fatal("invalid fixture", err)
	}
	var routes codemap.ReviewLinks
	m, err := codemap.Analyze(t.Context(), codemap.Request{Dir: dir, Base: base, Head: head, Repo: "org/cart", Installation: 1, RepositoryID: 11, CacheDir: t.TempDir(),
		CaptureReviewLinks: func(g codemap.ReviewLinks) { routes = g }})
	loss := routes.LostTests(base, head)
	if err != nil || loss == nil || loss.Outside != 1 || loss.Files != 2 {
		t.Fatal(err, loss)
	}
	// An empty sample of the dependency map cannot suggest these files.
	m.Links, m.Paths, m.ChangedPaths, m.ImpactedPaths, m.TestPaths = nil, nil, nil, nil, nil
	for _, trial := range []struct {
		name, assignment, fixture string
		withhold                  bool
		want                      bool
	}{
		{"test change", "test_cart.py", "", false, true},
		{"separate assignment", "unrelated.py", "", false, false},
		{"outside the library", "test_cart.py", "core/**", false, false},
		{"withheld intermediary", "test_cart.py", "", true, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			cfg := Config{FileOnly: true, reviewLinks: routes}
			if trial.fixture != "" {
				cfg.FixturePaths = []string{trial.fixture}
			}
			out := Outcome{Base: base, Head: head, Map: &m, Restricted: true}
			cfg = cfg.forReview(&out)
			var assignment changes.Diff
			var admitted []changes.Diff
			for _, piece := range d.Pieces {
				name := piece.Files[0].Path
				if trial.withhold && name == "checkout.py" {
					continue
				}
				if name == trial.assignment {
					assignment = piece
				}
				admitted = append(admitted, piece)
			}
			cfg.live.losses = loss
			cfg.live.scope(d, admitted)
			if trial.withhold && (cfg.live.losses.Files != 2 || len(cfg.live.losses.Examples) != 0 || len(loss.Examples) != 2) {
				t.Fatal("retained a withheld path or changed the underlying map")
			}
			packet, err := cfg.prepareEvidence(t.Context(), dir, base, head, assignment, &out, nil)
			if err != nil || len(packet) > maxEvidenceSource || !strings.Contains(packet, assignment.Context) {
				t.Fatal("wrong packet", err)
			}
			hint := "Static test paths disappeared"
			_, note, found := strings.Cut(packet, hint)
			note, _, _ = strings.Cut(note, "\n")
			if (found && strings.Contains(note, `"core/tax.py"`)) != trial.want {
				t.Fatal("wrong advisory scope", trial)
			}
			if trial.want && (!strings.Contains(packet, "value=2") || strings.Contains(note, "test_cart.py") || !strings.Contains(packet, "missing path alone")) {
				t.Fatal("missing current evidence or confidence limit")
			}
			if trial.withhold && strings.Contains(packet, hint) {
				t.Fatal("advisory crossed a withheld source")
			}
		})
	}
}

func testFocusForPaths() briefing.Focus {
	return briefing.Focus{
		Patch: changes.Diff{Files: []changes.File{{Path: "price.ts"}, {Path: "gone.ts", Deleted: true}}},
		Links: func(from, to string) bool { return to != "filtered.ts" },
		TestRoutes: [][]string{
			{"cart.test.ts", "cart.ts", "price.ts"},
			{"cart.test.ts", "other.ts", "price.ts"},
			{"cart.test.ts", "filtered.ts", "price.ts"},
			{"cart.test.ts", "gone.ts"},
			{"cart.test.ts", "different-assignment.ts"},
		},
	}
}

func TestRouteWaitsForTheMissingCaller(t *testing.T) {
	paths := pathsForTests(testFocusForPaths())
	if len(paths.routes) != 2 {
		t.Fatal("unexpected links to removed, unrelated or excluded files")
	}
	spans := []briefing.Span{
		{Path: "cart.test.ts", Kind: "test"},
		{Path: "cart.ts", Kind: "earlier", Revision: "before_merge_base"},
		{Path: "other.ts", Kind: "source", Revision: "old"},
	}
	if text, n := paths.explain(spans, maxEvidenceSource); text != "" || n != 0 {
		t.Fatal("used an earlier version")
	}
	row := "{\"kind\":\"source\",\"path\":\"cart.ts\"}\n"
	pack := briefing.Selection{Context: row, Spans: []briefing.Span{{Path: "cart.ts", Kind: "source"}}}
	job := batchPass{evidence: "first", search: searchRoom{tests: paths, prior: spans, budget: 512}}
	var r reviewContext
	r.supplement(&job, pack, 0)
	const route = "test_route [\"cart.test.ts\",\"cart.ts\",\"price.ts\"]\n"
	if !strings.HasPrefix(job.evidence, "first"+extraHeader+row) || !strings.HasSuffix(job.evidence, route) || r.counts.TestRoutes != 1 {
		t.Fatal("missing path after the final caller arrived")
	}
	if text, n := job.search.tests.explain([]briefing.Span{{Path: "other.ts"}}, maxEvidenceSource); text != "" || n != 0 {
		t.Fatal("repeated an edit")
	}
	if text, n := pathsForIndependentReview(pack.Spans); text != "" || n != 0 {
		t.Fatal("borrowed the test from another review")
	}
}

func pathsForIndependentReview(spans []briefing.Span) (string, int) {
	paths := pathsForTests(testFocusForPaths())
	return paths.explain(spans, maxEvidenceSource)
}

func TestRouteFitsOnlyInUnusedBytes(t *testing.T) {
	focus := testFocusForPaths()
	given := []briefing.Span{{Path: "cart.test.ts", Kind: "test"}, {Path: "cart.ts", Kind: "source"}}
	full, count := pathsForIndependentReview(given)
	if count != 1 || full == "" {
		t.Fatal("missing route")
	}
	for _, free := range []int{-1, 0, 1, len(full) - 1, len(full)} {
		paths := pathsForTests(focus)
		hint, n := paths.explain(given, free)
		if free < len(full) && (hint != "" || n != 0) || free == len(full) && (hint != full || n != 1) {
			t.Fatal("partial or miscounted route", free)
		}
	}
	// Even a successful lookup might use all the remaining space.
	row := "{\"path\":\"cart.ts\"}\n"
	pack := briefing.Selection{Context: row, Spans: given[1:]}
	paths := pathsForTests(focus)
	paths.explain(given[:1], 0)
	job := batchPass{evidence: strings.Repeat("x", maxEvidenceSource-len(extraHeader)-len(row)), search: searchRoom{tests: paths, budget: len(row)}}
	r := reviewContext{}
	r.supplement(&job, pack, 0)
	if len(job.evidence) != maxEvidenceSource || !strings.HasSuffix(job.evidence, row) || r.counts.TestRoutes != 0 {
		t.Fatal("displaced evidence or counted a missing hint")
	}
}
