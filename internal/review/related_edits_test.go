package review

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func TestSharedEditsStayOutsideEachOthersAssignments(t *testing.T) {
	t.Parallel()
	// Each edit fits in a pass. Together they exceed a full diff allowance.
	// The two lines that must agree are far from both imports and headers.
	padding := strings.Repeat("// unchanged behavior elsewhere\n", 480)
	before := replaySnapshot{
		"price.ts":      "export function calculatePrice(cents) { return cents }\n",
		"cart.ts":       "import {calculatePrice} from './price';\nexport const total = calculatePrice(100)\n",
		"price.test.ts": "import {calculatePrice} from './price';\nexpect(calculatePrice(100)).toEqual(100)\n",
	}
	after := replaySnapshot{
		"price.ts":      padding + "export function calculatePrice(cents) { return cents / 100 }\n",
		"cart.ts":       "import {calculatePrice} from './price';\n" + padding + "export const total = calculatePrice(100) / 100\n",
		"price.test.ts": before["price.test.ts"],
	}
	dir, base, head := replayHistory(t, before, after)
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	var index codemap.ReviewLinks
	m, err := codemap.Analyze(t.Context(), codemap.Request{
		Dir: dir, Base: base, Head: head, Repo: "org/shop", Installation: 1, CacheDir: t.TempDir(),
		CaptureReviewLinks: func(g codemap.ReviewLinks) { index = g },
	})
	if err != nil {
		t.Fatal(err)
	}
	links := m.EditLinks()
	// No public link sample can supply the new lines or certify a link.
	m.Links, m.TestPaths, m.ImpactedPaths = nil, nil, nil
	for _, parallel := range []bool{false, true} {
		out := Outcome{Map: &m, Base: base, Head: head, Restricted: parallel}
		cfg := Config{FileOnly: true, reviewLinks: index}
		budget := 0
		if parallel {
			cfg.Models = []string{"heimdallm/example/a"}
			budget = batchPathBytes
		}
		cfg = cfg.forReview(&out)
		passes, c := planPasses(diff, budget, links...)
		if c.Planned != 2 || len(links) != 1 {
			t.Fatal("expected a linked pair in two passes", c.Planned, len(links))
		}
		cfg.live.scope(diff, passes, links...)
		for i, pass := range passes {
			var room searchRoom
			packet, err := cfg.prepareEvidence(t.Context(), dir, base, head, pass, &out, &room)
			if err != nil || !strings.Contains(packet, pass.Context) || len(packet)+room.budget > maxEvidenceSource {
				t.Fatal("assignment exceeded the shared budget or lost its diff", err)
			}
			assigned := pass.Files[0].Path
			other := passes[1-i].Files[0].Path
			line := map[string]int{"price.ts": 481, "cart.ts": 482}[other]
			quote, ok := findingQuote(passes[1-i], other, line)
			if !ok || !strings.Contains(packet, quote) ||
				!strings.Contains(packet, fmt.Sprintf(`"relatedTo":%q,"changedLine":%d`, assigned, line)) ||
				!strings.Contains(packet, "only the assigned changes") || !strings.Contains(packet, "price.test.ts") {
				t.Error("missing changed line, assignment boundary or outside test", assigned)
			}
			if _, ok := findingQuote(pass, other, line); ok || len(pass.Files) != 1 {
				t.Error("peer became a finding target")
			}
			if parallel && (len(room.prior) == 0 || room.prior[0].Path != other || room.prior[0].ChangedLine != line) {
				t.Error("edit missed the initial evidence", room.prior)
			}
			if f := out.Sources.Files; f == nil || f.LinkedEdits != i+1 || f.Edited != 2 || f.Tests != 1 {
				t.Error("wrong distinct counts", f)
			}
		}
		data, err := json.Marshal(out.Sources)
		if err != nil || strings.Contains(string(data), "price") || strings.Contains(string(data), "cart") || strings.Contains(string(data), "changedLine") {
			t.Error("source coordinates persisted")
		}
	}
}

func TestSharedEditsRequireUnambiguousPasses(t *testing.T) {
	one := changes.Diff{Files: []changes.File{{Path: "one", Evidence: true, Lines: [][2]int{{2, 4}}}}}
	other := changes.Diff{Files: []changes.File{{Path: "other", Evidence: true, Lines: [][2]int{{5, 7}}}}}
	joined := changes.Diff{Files: []changes.File{one.Files[0], other.Files[0]}}
	reduced := other
	reduced.OmitExcerpts = true
	large := other
	large.Context = strings.Repeat("x", maxEvidenceDiff+1)
	noText := changes.Diff{Files: []changes.File{{Path: "other", Lines: [][2]int{{7, 7}}}}}
	links := []codemap.Link{{From: "one", To: "other"}}
	for _, passes := range [][]changes.Diff{
		{one}, {one, {}}, {joined, {}}, {one, other, other}, {one, noText}, {one, reduced}, {one, large},
		{one, reduced, other}, {one, other, reduced},
	} {
		if len(relatedEdits(passes, links)) != 0 {
			t.Error("crossed an ambiguous or excluded edit")
		}
	}
}
