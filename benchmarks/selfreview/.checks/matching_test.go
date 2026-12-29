package bench

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/anemos-labs/argus/internal/review"
)

func TestExamples(t *testing.T) {
	var o oracle
	defer o.finish()
	type counters struct{ truePos, falsePos, miss, text, dupes, unproven int }
	// Each reference accepts the same piece of review language. Only the
	// requested changed-line interval distinguishes these references.
	cases := []struct {
		name        string
		labels      [][2]int
		lines       []int
		want        counters
		alternateFP int
	}{
		{"no labels or comments", nil, nil, counters{}, 0},
		{"clean control alarm", nil, []int{10}, counters{falsePos: 1}, 1},
		{"one miss", [][2]int{{10, 11}}, nil, counters{miss: 1}, 0},
		{"one hit", [][2]int{{10, 11}}, []int{10}, counters{truePos: 1, text: 1}, 0},
		{"two distinct anchors for one label", [][2]int{{10, 11}}, []int{10, 11}, counters{1, 1, 0, 1, 1, 0}, 0},
		{"three reports for one label", [][2]int{{10, 12}}, []int{12, 11, 10}, counters{1, 2, 0, 1, 2, 0}, 0},
		{"one duplicate and one unrelated location", [][2]int{{10, 11}, {20, 20}}, []int{10, 11, 30}, counters{1, 2, 1, 2, 1, 0}, 1},
		{"overlapping labels can both match", [][2]int{{10, 11}, {10, 10}}, []int{10, 11}, counters{2, 0, 0, 2, 0, 0}, 0},
		{"overlap plus a duplicate", [][2]int{{10, 12}, {10, 10}}, []int{10, 11, 12}, counters{2, 1, 0, 2, 1, 0}, 0},
		{"unproven is separate", [][2]int{{10, 12}}, []int{-10}, counters{miss: 1, unproven: 1}, 0},
		{"same anchor collapses upstream", [][2]int{{10, 12}}, []int{10, 10}, counters{truePos: 1, text: 1}, 0},
	}
	for _, r := range cases {
		var c fixture
		for _, span := range r.labels {
			c.Expected = append(c.Expected, expectation{Path: "plan.go", Start: span[0], End: span[1], re: regexp.MustCompile("quota")})
		}
		var report review.Report
		for _, line := range r.lines {
			status := "confirmed"
			if line < 0 {
				status = "unproven"
				line = -line
			}
			item := review.Finding{Status: status, Confirms: 2, Severity: "medium", Claim: "quota is rounded twice",
				Anchor: &review.Cite{File: "plan.go", Line: line, Quote: fmt.Sprintf("return %d", line)}}
			report.Findings = append(report.Findings, item)
		}
		got := evaluate(c, &report)
		counts := counters{got.TruePositives, got.FalsePositives, got.FalseNegatives, got.TextMatches, got.Duplicates, got.Unproven}
		alt := r.want
		alt.falsePos = r.alternateFP
		o.compare(t, r.name, counts, r.want, alt)
	}
}
