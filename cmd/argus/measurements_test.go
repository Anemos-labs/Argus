package main

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/testcoverage"
)

func TestCoverageSummaryKeepsMissesAheadOfAbsentFiles(t *testing.T) {
	c := &testcoverage.Report{Reports: 1, Formats: []string{"Go"}, NoData: 14, Unmatched: 3, Ambiguous: 1, OutOfRange: 1,
		Blocks: testcoverage.Counts{Hit: 3, Missed: 1}, Lines: testcoverage.Counts{Missed: 3},
		Files: []testcoverage.File{{Path: "unknown.go", State: "out_of_range"}, {Path: "deferred.js", State: "no_overlap"}}}
	for range 13 {
		c.Files = append(c.Files, testcoverage.File{Path: "untested.c", State: "missing"})
	}
	c.Files = append(c.Files,
		testcoverage.File{Path: "edited.go", State: "measured", Blocks: c.Blocks, Regions: []testcoverage.Region{
			{Start: 12, StartColumn: 7, End: 16, EndColumn: 3}, {Start: 18, StartColumn: 1, End: 19, EndColumn: 6, Hit: true},
		}},
		testcoverage.File{Path: "edited.py", State: "measured", Lines: c.Lines, Regions: []testcoverage.Region{{Start: 3, End: 5}}},
	)
	var b strings.Builder
	measurements(&b, c, true)
	out := b.String()
	for _, label := range []string{"3 hit  ·  1 missed", "3 unmatched", "1 ambiguous", "edited.go  ·  Missed block 12.7–16.3",
		"edited.py  ·  Missed lines 3–5", "Reported line past the end", "No measurements in scope", "9 more in --json"} {
		if !strings.Contains(out, label) {
			t.Errorf("missing %q in %s", label, out)
		}
	}
	if strings.Contains(out, "18.1") || strings.Index(out, "untested.c") < strings.Index(out, "edited.go") {
		t.Error(out)
	}
}
