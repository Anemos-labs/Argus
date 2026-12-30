package review

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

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
		"blocked.js":              "unavailable(CalculatePrice())\n" + screenedDeclaration(t, "token", 5),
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
		for _, want := range []string{d.Context, "caller.js", "const total = CalculatePrice", "expect(CalculatePrice", "regional discount"} {
			if !strings.Contains(text, want) {
				t.Error("eligible context missing", want)
			}
		}
		for _, exclude := range []string{"old.js", "notadmitted.js", "cases/one", "blocked.js", "unavailable"} {
			if strings.Contains(text, exclude) {
				t.Error("optional source crossed boundary", exclude)
			}
		}
		first := out.Sources
		want := ContextFiles{Edited: 1, Source: 1, Tests: 1, Docs: 1}
		if first == nil || first.Files == nil || *first.Files != want ||
			*first != (ReviewSources{Files: first.Files, Searchable: 4, Changed: 1, Source: 1, Tests: 1, Docs: 1}) {
			t.Fatalf("unexpected counts %+v", first)
		}
		if data, err := json.Marshal(first); err != nil || strings.Contains(string(data), "caller") || strings.Contains(string(data), "CalculatePrice") {
			t.Fatal("report retains source")
		}
		if _, err = cfg.buildEvidence(t.Context(), dir, base, head, d, &out); err != nil || first.Source != 1 || out.Sources.Source != 2 ||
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

func TestTrimmedPassNeverReadsOrReusesOptionalSource(t *testing.T) {
	t.Parallel()
	before := screenedDeclaration(t, "token", 12) + "return 1\n"
	diff, dir, base, head := optionalContextDiff(t, before, strings.Replace(before, "1\n", "2\n", 1))
	passes, c := planPasses(diff, batchPathBytes)
	if len(passes) != 1 || c.ContextTrimmed != 1 {
		t.Fatal("test setup")
	}
	out := Outcome{Head: head, Base: base}
	cfg := Config{FileOnly: true}.forReview(&out)
	cfg.live.scope(diff, passes)
	s, err := cfg.buildEvidence(t.Context(), dir, base, head, passes[0], &out)
	if err != nil || !strings.Contains(s, "+2|return 2") || cfg.live.library != nil || out.Sources != nil || !cfg.live.excluded["widget.js"] {
		t.Fatal("trimmed assignment gained optional context")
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
