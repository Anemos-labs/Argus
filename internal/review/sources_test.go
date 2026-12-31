package review

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func TestConsumerSelectionChecksBothFilesOnCurrentRevision(t *testing.T) {
	t.Parallel()
	const ref = "import { price } from './price';\n"
	before := replaySnapshot{
		"price.ts":    "export const price = 1;\n",
		"cart.ts":     ref + "export const total = price;\n",
		"old.ts":      ref + "show(price);\n",
		"withheld.ts": ref + "const token =\n  5;\n",
		"edited.ts":   ref + "show(price);\n",
	}
	after := maps.Clone(before)
	after["price.ts"] = "export const price = 2;\n"
	after["old.ts"] = "show(1);\n"
	after["edited.ts"] += "check(price);\n"
	dir, base, head := replayHistory(t, before, after)
	var live reviewContext
	m, err := codemap.Analyze(t.Context(), codemap.Request{Dir: dir, Base: base, Head: head,
		Repo: "sample/shop", Installation: 1, RepositoryID: 7, CacheDir: t.TempDir(), CaptureReviewLinks: func(g codemap.ReviewLinks) { live.links = g }})
	if err != nil {
		t.Fatal(err)
	}
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	live.scope(d, d.Pieces)
	if err := live.open(t.Context(), dir, head, nil, &m); err != nil {
		t.Fatal(err)
	}
	m.Links = nil // simulate truncation of the displayed map
	focus, _ := live.focus(d, &m, 1024)
	if len(focus.Consumers) != 1 || strings.Join(focus.Consumers["cart.ts"], ",") != "price.ts" {
		t.Fatal("wrong consumers", focus.Consumers)
	}
	live.library = nil
	live.excluded["price.ts"] = true
	if err := live.open(t.Context(), dir, head, nil, &m); err != nil {
		t.Fatal(err)
	}
	if focus, _ := live.focus(d, &m, 1024); len(focus.Consumers) != 0 {
		t.Fatal("referenced an excluded edit")
	}
}

func TestSupportingSourceRespectsReviewScope(t *testing.T) {
	t.Parallel()
	baseFiles := replaySnapshot{
		"price.js":                "export function CalculatePrice() {\n return 5\n}\n",
		"caller.js":               strings.Repeat("// scroll down\n", 900) + "const total = CalculatePrice()\n",
		"tests/amount.js":         "expect(CalculatePrice()).toEqual(15)\n",
		"docs/discount.md":        "CalculatePrice includes the regional discount.\n",
		"cases/one/head/input.js": "unavailable(CalculatePrice())\n",
		"notadmitted.js":          "unavailable(CalculatePrice())\n",
		"old.js":                  "unavailable(CalculatePrice())\n",
		"blocked.js":              "unavailable(CalculatePrice())\nconst token =\n  5;\n",
		"partial.js":              "showPrice(CalculatePrice())\n" + screenedDeclaration(t, "token", 5),
	}
	current := maps.Clone(baseFiles)
	current["price.js"] = strings.Replace(current["price.js"], "5", "15", 1)
	delete(current, "old.js")
	current["notadmitted.js"] += "/* updated */\n"
	dir, base, head := replayHistory(t, baseFiles, current)
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || len(diff.Pieces) != 3 {
		t.Fatal("test setup", err)
	}
	var d changes.Diff
	for _, piece := range diff.Pieces {
		if piece.Files[0].Path == "price.js" {
			d = piece
		}
	}
	m := &codemap.Report{Head: head, Base: base}
	for _, path := range []string{"cases/one/head/input.js", "notadmitted.js", "old.js", "blocked.js", "caller.js"} {
		m.Links = append(m.Links, codemap.Link{From: path, To: "price.js", Kind: "import"})
	}
	for _, manual := range []bool{true, false} {
		out := Outcome{Base: base, Head: head, Map: m, Restricted: manual}
		cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, FixturePaths: []string{"cases/*/head/**"}}.forReview(&out)
		cfg.live.scope(diff, []changes.Diff{d})
		text, err := cfg.buildEvidence(t.Context(), dir, base, head, d, &out)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{d.Context, "caller.js", "const total = CalculatePrice", "expect(CalculatePrice", "regional discount", "showPrice(CalculatePrice())"} {
			if !strings.Contains(text, want) {
				t.Error("eligible context missing", want)
			}
		}
		for _, exclude := range []string{"old.js", "notadmitted.js", "cases/one", "blocked.js", "unavailable", "const token", `\u0000`} {
			if strings.Contains(text, exclude) {
				t.Error("optional source crossed boundary", exclude)
			}
		}
		first := out.Sources
		want := ContextFiles{Edited: 1, Source: 2, Tests: 1, Docs: 1}
		if first == nil || first.Files == nil || *first.Files != want ||
			*first != (ReviewSources{Files: first.Files, Searchable: 5, PartlySearchable: 1, Changed: 1, Source: 2, Tests: 1, Docs: 1}) {
			t.Fatalf("unexpected counts %+v", first)
		}
		if data, err := json.Marshal(first); err != nil || strings.Contains(string(data), "caller") || strings.Contains(string(data), "CalculatePrice") {
			t.Fatal("report retains source")
		}
		if _, err = cfg.buildEvidence(t.Context(), dir, base, head, d, &out); err != nil || first.Source != 2 || out.Sources.Source != 4 ||
			first.Files == out.Sources.Files || *first.Files != want || *out.Sources.Files != want {
			t.Fatal("mutable progress snapshot")
		}
		out.Map = nil
		if _, err = cfg.buildEvidence(t.Context(), dir, head, base, d, &out); !errors.Is(err, ErrEvidenceData) {
			t.Fatal("retrieved source from wrong revision")
		}
	}
}

func TestEarlierCodeIsSeparateFromCurrentReview(t *testing.T) {
	t.Parallel()
	const path = "price.go"
	dir, _, base := replayHistory(t, replaySnapshot{path: "const OldOnly = 44\n"}, replaySnapshot{path: "const Price = 10\n"})
	pipelineWrite(t, filepath.Join(dir, path), "const Price = 15\n", 0600)
	if _, err := git(t.Context(), dir, "", "add", "--", path); err != nil {
		t.Fatal(err)
	}
	if _, err := git(t.Context(), dir, "", "-c", "user.name=Example", "-c", "user.email=example@example.invalid", "commit", "-qam", "example"); err != nil {
		t.Fatal(err)
	}
	head, err := git(t.Context(), dir, "", "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, _ := planPasses(diff, batchPathBytes)
	if len(passes) != 1 {
		t.Fatal("missing pass")
	}
	for _, enabled := range []bool{false, true} {
		for _, manual := range []bool{false, true} {
			out := Outcome{Base: base, Head: head, Restricted: manual}
			cfg := Config{FileOnly: true, EarlierCode: enabled}.forReview(&out)
			cfg.live.scope(diff, passes)
			packet, err := cfg.buildEvidence(t.Context(), dir, base, head, passes[0], &out)
			if err != nil || out.Sources == nil || !strings.Contains(packet, passes[0].Context) {
				t.Fatal("current change unavailable", err)
			}
			if out.Sources.Files == nil || *out.Sources.Files != (ContextFiles{Edited: 1}) {
				t.Fatalf("earlier code must not change current file counts: %+v", out.Sources.Files)
			}
			if (cfg.live.earlier != nil) != enabled || strings.Contains(packet, "OldOnly") != enabled || strings.Contains(packet, "before_merge_base") != enabled ||
				out.Sources.EarlierEnabled != enabled || (out.Sources.Earlier == 1) != enabled || strings.Contains(packet, "example@example.invalid") {
				t.Fatalf("history setting %t did not match input counts %+v", enabled, out.Sources)
			}
		}
	}
}

func TestTrimmedPassUsesOtherFilesOnly(t *testing.T) {
	t.Parallel()
	screened := screenedDeclaration(t, "token", 12)
	const code = "export function WidgetPrice() { return 1; }\n"
	before := replaySnapshot{
		"widget.js":     screened + code + "const NoSecondRead = 2;\n",
		"caller.js":     "const subtotal = WidgetPrice();\n",
		"tests/cart.js": "expect(WidgetPrice()).toEqual(1);\n",
		"docs/sale.md":  "WidgetPrice includes all applicable discounts.\n",
		"other.js":      "const Indirect = WidgetPrice();\n" + screened,
		"blocked.js":    "const DropEverything = WidgetPrice();\n" + screened + "const password =\n'example';\n",
		"cases/cart.js": "const FixtureCopy = WidgetPrice();\n",
	}
	after := maps.Clone(before)
	after["widget.js"] = strings.Replace(after["widget.js"], "return 1;", "return 2;", 1)
	dir, base, head := replayHistory(t, before, after)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 1 || c.ContextTrimmed != 1 || !passes[0].OmitExcerpts || !otherFilesOnly(passes[0]) {
		t.Fatal("test setup")
	}
	for _, control := range []bool{false, true} {
		for _, restricted := range []bool{false, true} {
			out := Outcome{Head: head, Base: base, Restricted: restricted}
			cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, EarlierCode: true,
				FixturePaths: []string{"cases/**"}, replayDiffOnly: control}.forReview(&out)
			if cfg.live.canSupport(passes[0]) {
				t.Fatal("unscoped pass gained source access")
			}
			cfg.live.scope(d, passes)
			for range 2 {
				var search searchRoom
				s, err := cfg.prepareEvidence(t.Context(), dir, base, head, passes[0], &out, &search)
				if err != nil || !strings.Contains(s, "+2|export function WidgetPrice()") || !passes[0].OmitExcerpts || !cfg.live.excluded["widget.js"] || cfg.live.earlier != nil {
					t.Fatal("lost the exact edit or expanded access on retry", err)
				}
				for _, hidden := range []string{"NoSecondRead", "DropEverything", "FixtureCopy", strings.TrimSpace(screened)} {
					if strings.Contains(s, hidden) {
						t.Fatal("removed source reappeared")
					}
				}
				if control {
					if cfg.live.library != nil || out.Sources != nil || search.budget != 0 || strings.Contains(s, "subtotal") {
						t.Fatal("diff-only replay gained context")
					}
					continue
				}
				lib := cfg.live.library
				if lib == nil || lib.Contains("widget.js") || lib.Contains("blocked.js") || !lib.Contains("other.js") ||
					!strings.Contains(s, "Indirect") || !strings.Contains(s, "subtotal") ||
					!strings.Contains(s, "expect(WidgetPrice") || !strings.Contains(s, "applicable discounts") || search.budget < 128 {
					t.Fatal("incorrect independent source selection")
				}
				pack, counts, err := lib.Resolve(t.Context(), []briefing.Lookup{
					{Path: "widget.js", Line: 3}, {Symbol: "NoSecondRead"}, {Path: "other.js", Line: 2}, {Path: "cases/cart.js", Line: 1},
				}, briefing.LookupScope{Bytes: search.budget})
				if err != nil || counts.Unavailable != 4 || pack.Context != "" {
					t.Fatal("a direct lookup restored a screened or excluded file")
				}
			}
		}
	}
	var local reviewContext
	local.scope(d, passes)
	sample := local.previewContext(t.Context(), dir, head, passes, codemap.ScanReport{Base: head})
	if sample.Unavailable || sample.SearchSkipped || len(sample.Passes) != 1 || len(sample.Passes[0].Excerpts) == 0 || sample.PartlySearchable != 1 {
		t.Fatal("expected a sample for a trimmed pass")
	}
	for _, item := range sample.Passes[0].Excerpts {
		if item.Path == "widget.js" || item.Path == "blocked.js" || item.Path == "other.js" && (item.Start != 1 || item.End != 1) {
			t.Fatal("the preview offered a screened line")
		}
	}
	pass := passes[0]
	pass.Files = []changes.File{{Path: "widget.js", Redacted: true}}
	if local.canSupport(pass) {
		t.Fatal("redacted edits must stay isolated")
	}
}

func TestLiveGuidanceFollowsPassScopeAndRetention(t *testing.T) {
	t.Parallel()
	initial := replaySnapshot{
		"shop/price.go":          "func EstimatePrice() int { return 10 }\n",
		"shop/REVIEW.md":         "Round monetary totals after computing tax.\n",
		"shop/AGENTS.md":         "Calculate discounts for all users.\n",
		"AGENTS.md":              "Preserve totals on return.\n",
		"other/REVIEW.md":        "EstimatePrice for this package only.\n",
		"cases/sample/GEMINI.md": "Test scenario for EstimatePrice.\n",
	}
	current := maps.Clone(initial)
	current["shop/price.go"] = "func EstimatePrice() int { return 9 }\n"
	current["shop/AGENTS.md"] = "EstimatePrice should always use the current discount.\n"
	dir, base, head := replayHistory(t, initial, current)
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || len(diff.Pieces) != 2 {
		t.Fatal(err)
	}
	var price changes.Diff
	for _, d := range diff.Pieces {
		if d.Files[0].Path == "shop/price.go" {
			price = d
		}
	}
	for _, restricted := range []bool{true, false} {
		out := Outcome{Base: base, Head: head, Restricted: restricted}
		cfg := Config{FileOnly: true, FixturePaths: []string{"cases/*/**"}}.forReview(&out)
		cfg.live.scope(diff, diff.Pieces)
		text, err := cfg.buildEvidence(t.Context(), dir, base, head, price, &out)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, price.Context) || !strings.Contains(text, "Prefer the nearest") ||
			!strings.Contains(text, "Round monetary totals") || !strings.Contains(text, "Preserve totals") ||
			strings.Count(text, `"kind":"guidance"`) != 2 || len(text) > maxEvidenceSource {
			t.Fatal("missing current guide or primary evidence", out.Sources)
		}
		for _, omit := range []string{"current discount", "this package only", "Test scenario", "shop/AGENTS.md"} {
			if strings.Contains(text, omit) {
				t.Error("guidance leaked across scope", omit)
			}
		}
		if cfg.live.library.Contains("cases/sample/GEMINI.md") || out.Sources == nil || out.Sources.Guidance != 2 || out.Sources.Docs != 0 || out.Sources.Changed != 1 {
			t.Fatal(out.Sources)
		}
		b, err := json.Marshal(out.Sources)
		if err != nil || strings.Contains(string(b), "AGENTS.md") || strings.Contains(string(b), "monetary") || !strings.Contains(string(b), `"guidance":2`) {
			t.Fatal("retained more than counts")
		}
	}
}

func TestRepeatedEditsSelectOnlyScreenedCurrentNeighbors(t *testing.T) {
	before := replaySnapshot{
		"src/calc.ts":             "export function CalculateBill(){return 4}\n",
		"tests/receipt.cjs":       "previousReceiptVersion();\n",
		"cases/one/head/input.js": "fixtureUnavailable();\n",
		"other.ts":                "notThisPass();\n",
	}
	current := maps.Clone(before)
	current["src/calc.ts"] = "export function CalculateBill(){return 5}\n"
	current["tests/receipt.cjs"] = "submitOrderAndExpectReceipt();\n"
	dir, base, head := replayHistory(t, before, current)
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || len(diff.Pieces) != 2 {
		t.Fatal(err)
	}
	var d changes.Diff
	for _, p := range diff.Pieces {
		if p.Files[0].Path == "src/calc.ts" {
			d = p
		}
	}
	m := &codemap.Report{Head: head, Base: base, Patterns: &codemap.ChangePatterns{Compared: 12}}
	for _, names := range [][2]string{{"src/calc.ts", "tests/receipt.cjs"}, {"src/calc.ts", "cases/one/head/input.js"}, {"unrelated.ts", "other.ts"}, {"src/calc.ts", "gone.ts"}} {
		m.Patterns.Together = append(m.Patterns.Together, codemap.EditedPair{
			File: codemap.EditedPath{Path: names[0], Edits: 5}, Other: codemap.EditedPath{Path: names[1], Edits: 4, Test: true}, Shared: 4})
	}
	for _, restricted := range []bool{true, false} {
		out := Outcome{Base: base, Head: head, Map: m, Restricted: restricted}
		cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, FixturePaths: []string{"cases/*/head/**"}}.forReview(&out)
		cfg.live.scope(diff, []changes.Diff{d})
		text, err := cfg.buildEvidence(t.Context(), dir, base, head, d, &out)
		if err != nil || strings.Contains(text, "submitOrderAndExpectReceipt") || out.Sources.Together != 0 {
			t.Fatal("inadmissible neighbor selected", err)
		}
		// Model a different commit that changed only the subject file.
		original := maps.Clone(current)
		original["src/calc.ts"] = before["src/calc.ts"]
		dir2, a, b := replayHistory(t, original, current)
		full, e := changes.ReadReview(t.Context(), dir2, a, b)
		if e != nil || len(full.Pieces) != 1 {
			t.Fatal(e)
		}
		m2 := *m
		m2.Base, m2.Head = a, b
		out = Outcome{Base: a, Head: b, Map: &m2, Restricted: restricted}
		cfg = Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, FixturePaths: []string{"cases/*/head/**"}}.forReview(&out)
		cfg.live.scope(full, full.Pieces)
		text, err = cfg.buildEvidence(t.Context(), dir2, a, b, full.Pieces[0], &out)
		if err != nil || !strings.Contains(text, "submitOrderAndExpectReceipt") || out.Sources == nil || out.Sources.Together != 1 ||
			out.Sources.Tests != 1 || out.Sources.EarlierEnabled || out.Sources.Earlier != 0 {
			t.Fatal("missing current test or incorrect counts", out.Sources, err)
		}
		for _, bad := range []string{"previousReceiptVersion", "fixtureUnavailable", "notThisPass", "gone.ts", "unrelated.ts", "compared", "shared edits"} {
			if strings.Contains(text, bad) {
				t.Fatal("unrelated context", bad)
			}
		}
	}
}

func TestHiddenRowsUseOnlyIndependentHeadEvidence(t *testing.T) {
	t.Parallel()
	t.Run("assignment", func(t *testing.T) { checkHiddenSources(t, false) })
	t.Run("function", func(t *testing.T) { checkHiddenSources(t, true) })
}

func checkHiddenSources(t *testing.T, wholeFunction bool) {
	t.Helper()
	const path = "totals.ts"
	const visible = "export function OrderTotal(){ return 1; }\n"
	before := replaySnapshot{
		path:                  "const SameFileOnly=0;\n",
		"consumer.ts":         "const ConsumerAmount=OrderTotal();\n",
		"tests/cart.ts":       "expect(OrderTotal()).toBe(1);\n",
		"examples/fixture.ts": "const ExcludedCaller=OrderTotal();\n",
	}
	after := maps.Clone(before)
	hidden := "const " + "token" + " = 'SyntheticHiddenValue';\n"
	after[path] = before[path] + visible + hidden + "export const final=OrderTotal();\n"
	if wholeFunction {
		delete(before, path)
		after[path] = "function SameFileOnly(){\n const " + "token" + " = read(\n 'SyntheticHiddenValue');\n}\n" + visible + "export const final=OrderTotal();\n"
	}
	after["tail.ts"] = visible + "const " + "token" + " = read(\n  'SyntheticHiddenTail');\n"
	dir, base, head := replayHistory(t, before, after)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 2 || c.Redacted != 2 || c.Verified != 0 {
		t.Fatal("bad coverage", c)
	}
	for _, control := range []bool{false, true} {
		for _, restricted := range []bool{false, true} {
			out := Outcome{Base: base, Head: head, Restricted: restricted, Map: &codemap.Report{Base: base, Head: head}}
			cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, EarlierCode: true, DiscussionContext: true,
				FixturePaths: []string{"examples/**"}, replayDiffOnly: control}.forReview(&out)
			for _, pass := range passes {
				if cfg.live.canSupport(pass) {
					t.Fatal("unscoped access")
				}
			}
			cfg.live.scope(d, passes)
			for range 2 {
				for _, pass := range passes {
					if len(pass.Files) != 1 || !pass.OmitExcerpts {
						t.Fatal("merged incompatible evidence")
					}
					closed := pass.Files[0].Path == path
					if pass.Files[0].IsolatedRows != closed || cfg.live.canSupport(pass) != closed {
						t.Fatal("wrong access")
					}
					var search searchRoom
					evidence, err := cfg.prepareEvidence(t.Context(), dir, base, head, pass, &out, &search)
					if err != nil || !strings.Contains(evidence, "Visible edits only.") || !strings.Contains(evidence, "[hidden]") {
						t.Fatal("missing gap", err)
					}
					if cfg.live.earlier != nil || strings.Contains(evidence, "SyntheticHidden") || strings.Contains(evidence, "SameFileOnly") || strings.Contains(evidence, "ExcludedCaller") {
						t.Fatal("expanded access")
					}
					if (strings.Contains(evidence, "ConsumerAmount") && strings.Contains(evidence, "tests/cart.ts")) != (closed && !control) {
						t.Fatal("wrong caller or test selection")
					}
					if !closed || control {
						if search.budget != 0 || strings.Contains(evidence, "ConsumerAmount") || strings.Contains(evidence, "tests/cart.ts") {
							t.Fatal("unexpected source")
						}
						continue
					}
					if search.budget == 0 || cfg.live.library.Contains(path) || cfg.live.library.Contains("tail.ts") {
						t.Fatal("wrong lookup scope")
					}
					got, stats, err := cfg.live.library.Resolve(t.Context(), []briefing.Lookup{{Path: path, Line: 3}, {Path: "tail.ts", Line: 3}}, briefing.LookupScope{Bytes: 4096})
					if err != nil || got.Context != "" || stats.Unavailable != 2 {
						t.Fatal("hidden row returned on request", err)
					}
				}
			}
		}
	}
	limited, c := planWithin(d, batchPathBytes, 1, nil)
	if len(limited) != 1 || !limited[0].OmitExcerpts || otherFilesOnly(limited[0]) || c.Redacted != 2 {
		t.Fatal("changed pass ceiling or expanded a hidden tail")
	}
}
