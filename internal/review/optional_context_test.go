package review

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func optionalContextDiff(t *testing.T, before, after string) (changes.Diff, string, string, string) {
	t.Helper()
	dir, base, head := replayHistory(t, replaySnapshot{"widget.js": before}, replaySnapshot{"widget.js": after})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || !d.InventoryComplete || d.Partial || len(d.Pieces) != 1 {
		t.Fatalf("failed to construct a single complete change: %v", err)
	}
	return d, dir, base, head
}

// Generate the same kind of synthetic JavaScript row for optional context,
// changed lines and surviving anchors. A change to the real screening rule
// must fail the fixture instead of silently making these tests vacuous.
func screenedDeclaration(t *testing.T, name string, value int) string {
	t.Helper()
	row := fmt.Sprintf("const %s = %d;\n", name, value)
	if !sensitive.MatchString(row) {
		t.Fatal("synthetic declaration did not trigger the evidence filter")
	}
	return row
}

func TestOptionalContextKeepsExactChangedLines(t *testing.T) {
	screened := screenedDeclaration(t, "token", 7)
	before := screened + "const nearby = 8;\nreturn 1;\n// trailing context\n"
	d, dir, base, head := optionalContextDiff(t, before, strings.Replace(before, "return 1;", "return 2;", 1))
	original := d.Pieces[0].Context
	if !strings.Contains(original, " 1|"+screened) || !sensitive.MatchString(original) {
		t.Fatal("expected a screened unchanged numbered line")
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 1 || c.ContextTrimmed != 1 || c.Excluded != 0 || len(c.Omissions) != 0 {
		t.Fatalf("unexpected coverage %+v", c)
	}
	p := passes[0]
	if !p.OmitExcerpts {
		t.Fatal("optional excerpts could be added back to a trimmed packet")
	}
	for _, want := range []string{"--- a/widget.js\n", "+++ b/widget.js\n", "@@ ", "-3|return 1;\n", "+3|return 2;\n"} {
		if !strings.Contains(p.Context, want) {
			t.Fatalf("missing required evidence %q", want)
		}
	}
	for _, omit := range []string{screened, "nearby", "trailing context"} {
		if strings.Contains(p.Context, omit) {
			t.Fatal("optional context remained in the pass")
		}
	}
	if q, ok := p.Quote("widget.js", 3); !ok || q != "return 2;" {
		t.Fatal("lost the original changed-line quote")
	}
	cfg := evidenceConfig(t.TempDir())
	packet, err := cfg.buildEvidence(t.Context(), dir, base, head, p, nil)
	if err != nil || strings.Contains(packet, screened) || !strings.Contains(packet, "+3|return 2;") {
		t.Fatalf("unexpected worker evidence, error %v", err)
	}
	full, ordinary := planPasses(d, 0)
	if len(full) != 1 || !full[0].OmitExcerpts || ordinary.ContextTrimmed != 1 || full[0].Context != p.Context || d.Pieces[0].Context != original {
		t.Fatal("screening depends on the batch backend or mutated the original diff")
	}
}

func TestOptionalContextPreservesSurvivingDeletionAnchor(t *testing.T) {
	screened := screenedDeclaration(t, "token", 7)
	before := screened + "obsolete();\nreturn 2;\n"
	d, _, _, _ := optionalContextDiff(t, before, strings.Replace(before, "obsolete();\n", "", 1))
	passes, c := planPasses(d, batchPathBytes)
	if c.ContextTrimmed != 1 || len(passes) != 1 || !strings.Contains(passes[0].Context, "-2|obsolete();\n") ||
		!strings.Contains(passes[0].Context, " 2|return 2;\n") || strings.Contains(passes[0].Context, screened) {
		t.Fatal("deletion context stripped required evidence")
	}
	if q, ok := passes[0].Quote("widget.js", 2); !ok || q != "return 2;" {
		t.Fatal("missing surviving anchor")
	}
}

func TestOptionalContextWithholdsRequiredEvidence(t *testing.T) {
	screened := screenedDeclaration(t, "token", 7)
	for _, tc := range []struct{ name, before, after string }{
		{"addition", "ok();\n", "ok();\n" + screened},
		{"replacement", screenedDeclaration(t, "token", 6), screened},
		{"deletion", screened + "ok();\n", "ok();\n"},
		{"surviving anchor", "obsolete();\n" + screened, screened},
		{"malformed input", screened + "old();\n", screened + "updated();\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, _, _ := optionalContextDiff(t, tc.before, tc.after)
			if tc.name == "malformed input" {
				d.Pieces[0].Context += " unrecognized record\n"
			}
			passes, c := planPasses(d, batchPathBytes)
			if len(passes) != 0 || c.Excluded != 1 || c.ContextTrimmed != 0 || len(c.Omissions) != 1 || c.Omissions[0].Path != "widget.js" {
				t.Fatalf("required or malformed evidence admitted, coverage %+v", c)
			}
			if tc.name == "deletion" && (c.Omissions[0].Cause != "removed" || c.Omissions[0].Line != 0) {
				t.Fatal("deleted value was linked to the new version", c)
			}
		})
	}
}

func TestOptionalContextScreensEverySegment(t *testing.T) {
	screened := screenedDeclaration(t, "token", 7)
	before := screened + "old();\n// unchanged tail\n"
	const count = 90
	var additions strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&additions, "item(%d); // %s\n", i, strings.Repeat("x", 610))
	}
	for _, blocked := range []bool{false, true} {
		text := additions.String()
		if blocked {
			text += screenedDeclaration(t, "secret", 11)
		}
		d, _, _, _ := optionalContextDiff(t, before, strings.Replace(before, "old();\n", text, 1))
		parts := d.Pieces[0].Segments
		if len(parts) < 2 || !strings.Contains(parts[0].Context, screened) {
			t.Fatal("expected a real split change containing optional context")
		}
		passes, c := planPasses(d, batchPathBytes)
		if !strings.Contains(parts[0].Context, screened) {
			t.Fatal("planning modified the original segment")
		}
		if blocked {
			if len(passes) < 2 || c.ContextTrimmed != 0 || c.Excluded != 1 || c.Redacted != 1 {
				t.Fatal("expected one partial file with all visible sections")
			}
		} else if c.ContextTrimmed != 1 || c.Excluded != 0 || len(passes) < 2 {
			t.Fatalf("expected one trimmed path across multiple passes, got %+v", c)
		}
		seen := make(map[int]int)
		for _, p := range passes {
			if _, ok := p.Quote("widget.js", count+2); ok || p.Files[0].Redacted != blocked {
				t.Fatal("a private row can be cited or an earlier section can claim full coverage")
			}
			if !p.OmitExcerpts || sensitive.MatchString(p.Context) || strings.Contains(p.Context, "unchanged tail") || !strings.Contains(p.Context, "+++ b/widget.js\n") {
				t.Fatal("optional context leaked or section lost its header")
			}
			for n := 2; n <= count+1; n++ {
				if quote, ok := p.Quote("widget.js", n); ok {
					if !strings.Contains(p.Context, fmt.Sprintf("+%d|%s\n", n, quote)) {
						t.Fatal("section contains an anchor outside the supplied text")
					}
					seen[n]++
				}
			}
		}
		for n := 2; n <= count+1; n++ {
			if seen[n] != 1 {
				t.Fatalf("changed line %d appeared %d times", n, seen[n])
			}
		}
	}
}
