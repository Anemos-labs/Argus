package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"strings"
	"testing"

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
			if cfg.live.library.Contains(excluded) || strings.Contains(packet, excluded) || strings.Contains(packet, "payment.test.ts") || out.Sources.Tests != 0 {
				t.Error("route crossed excluded file", excluded)
			}
			continue
		}
		for _, want := range []string{"return EstimatePrice()", "return cartAmount()", "expect(submitOrder()).toEqual(10)"} {
			if !strings.Contains(packet, want) {
				t.Error("missed behavior behind indirect test", want)
			}
		}
		if len(packet) > maxEvidenceSource || out.Sources.Files == nil || out.Sources.Files.Edited != 1 || out.Sources.Files.Tests != 1 || out.Sources.Files.Source < 2 {
			t.Fatal("incorrect context counts", out.Sources.Files)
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
	for _, want := range []string{"console.log(roundCost(11.2))", "spawnSync(process.execPath", "assert.equal(result.stdout"} {
		if !strings.Contains(packet, want) {
			t.Error("missed", want)
		}
	}
	data, err := json.Marshal(out)
	if err != nil || strings.Contains(string(data), "output.test.cjs") || strings.Contains(string(data), "spawnSync(") {
		t.Fatal("retained excerpts")
	}
}
