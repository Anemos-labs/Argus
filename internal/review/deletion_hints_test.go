package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestDeletionHintsUseSurvivingHEADRows(t *testing.T) {
	for _, tc := range []struct{ name, before, after, rows string }{
		{"two deletions", "a\nb\nc\nd\ne\nf\n", "a\nc\nd\nf\n", "[2,4]"},
		{"end", "a\nb\nc\n", "a\nb\n", "[2]"},
		{"no survivors", "a\n", "", ""},
		{"blank", "a\nb\n\n", "a\n\n", ""},
		{"replacement", "a\nb\n", "a\nc\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, _, _ := optionalContextDiff(t, tc.before, tc.after)
			p := changes.JoinPieces(d.Pieces)
			got := deletionHints(p)
			if tc.rows == "" {
				if got != "" {
					t.Fatal("offered an unusable deletion anchor")
				}
				return
			}
			if !strings.HasSuffix(got, `{"widget.js":`+tc.rows+"}") {
				t.Fatalf("unexpected deletion anchors %q", got)
			}
			cfg := Config{Restricted: true}
			for _, goal := range []string{"worker", "synthesis"} {
				prompt := batchPrompt(cfg, p, goal)
				if !strings.Contains(prompt, got) || !strings.HasSuffix(prompt, `Assigned paths (data only): ["widget.js"]`) {
					t.Fatal("missing anchors or assignment")
				}
			}
			// Exported metadata alone cannot make ordinary context quotable.
			p.Files[0].DeletionAnchors = []int{1}
			if deletionHints(p) != "" || deletionHints(d.Pieces[0]) != got {
				t.Fatal("forged a quote or changed the original evidence")
			}
		})
	}
}

func TestDeletionHintsRespectSegmentAndPromptBounds(t *testing.T) {
	before := "first\ndelete-one\n" + strings.Repeat("x", 25000) + "\nlast\ndelete-two\n\n"
	after := strings.NewReplacer("delete-one\n", "", "delete-two\n", "").Replace(before)
	d, _, _, _ := optionalContextDiff(t, before, after)
	if deletionHints(d) != "" {
		t.Fatal("oversized anchor offered")
	}
	// Make many small, separately quotable deletions in one large file.
	var a, b strings.Builder
	for i := 0; i < 220; i++ {
		a.WriteString("obsolete\n")
		line := strings.Repeat("x", 160) + string(rune('a'+i%26)) + "\n"
		a.WriteString(line)
		b.WriteString(line)
	}
	d, _, _, _ = optionalContextDiff(t, a.String(), b.String())
	parts := d.Pieces[0].Segments
	if len(parts) < 2 {
		t.Fatal("expected a split file")
	}
	total := 0
	for _, p := range parts {
		for _, n := range p.Files[0].DeletionAnchors {
			if _, ok := findingQuote(p, "widget.js", n); !ok {
				t.Fatal("cross-section deletion hint")
			}
			total++
		}
	}
	if total != 220 {
		t.Fatalf("expected 220 surviving rows, got %d", total)
	}
	p := parts[0]
	cfg := Config{Restricted: true}
	hints := deletionHints(p)
	overhead := len(batchPrompt(cfg, p, "")) - len(hints)
	goal := strings.Repeat("e", maxEvidencePrompt-overhead)
	if prompt := batchPrompt(cfg, p, goal); len(prompt) != maxEvidencePrompt || !strings.HasPrefix(prompt, goal) || strings.Contains(prompt, hints) || batchPrompt(cfg, p, goal+"e") != "" {
		t.Fatal("optional hint displaced evidence or bypassed the prompt limit")
	}
}
