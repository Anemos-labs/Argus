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
		if first == nil || *first != (ReviewSources{Searchable: 4, Changed: 1, Source: 1, Tests: 1, Docs: 1}) {
			t.Fatalf("unexpected counts %+v", first)
		}
		if data, err := json.Marshal(first); err != nil || strings.Contains(string(data), "caller") || strings.Contains(string(data), "CalculatePrice") {
			t.Fatal("report retains source")
		}
		if _, err = cfg.buildEvidence(t.Context(), dir, base, head, d, &out); err != nil || first.Source != 1 || out.Sources.Source != 2 {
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
