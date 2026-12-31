package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/localcheck"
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

func TestFocusedScanExplainsStaticSignalsWithoutInventingTests(t *testing.T) {
	report := localcheck.Report{
		Scope: localcheck.Scan, Head: strings.Repeat("a", 40), Map: &localcheck.MapStats{Partial: true},
		Files: []codemap.ScanFile{
			{Path: "a.ts", Consumers: 3, RecentEdits: 6},
			{Path: "b.ts", RecentEdits: 5, Consumers: 1, Callers: []int{3}},
			{Path: "c.ts", RecentEdits: 4},
			{Path: "d.ts", RecentEdits: 3, TestDistance: 4},
			{Path: "e.ts", Consumers: 1},
			{Path: "f.test.ts", Test: true},
		},
		TestPriorities: []int{0, 1, 2, 3},
		Patterns: &codemap.ChangePatterns{Compared: 6, Together: []codemap.EditedPair{
			{File: codemap.EditedPath{Path: "a.ts", Edits: 6}, Other: codemap.EditedPath{Path: "e.ts", Edits: 3}, Shared: 3},
			{File: codemap.EditedPath{Path: "a.ts", Edits: 6}, Other: codemap.EditedPath{Path: "f.test.ts", Test: true, Edits: 4}, Shared: 4},
		}},
	}
	for len(report.TestPriorities) <= rows {
		i := len(report.Files)
		report.Files = append(report.Files, codemap.ScanFile{Path: fmt.Sprintf("part%d.ts", i), Consumers: 3})
		report.TestPriorities = append(report.TestPriorities, i)
	}
	report.Map.Files = len(report.Files)
	text := renderText(report, allTests)
	for _, part := range []string{"Some files or links may be missing", "3 direct callers",
		"Often edited together  ·  f.test.ts  ·  4 of 6 edits", "Check behavior through  ·  d.ts", "Look for external tests",
		"Nearest test in 4 links", "1 more in the full HTML or JSON scan", "--coverage FILE"} {
		if !strings.Contains(text, part) {
			t.Errorf("expected %s in %s", part, text)
		}
	}
	if strings.Contains(text, "e.ts") || strings.Contains(text, "9. ") || strings.Contains(text, "Missed") {
		t.Fatal("incorrect priority, test or measurement", text)
	}
}

func TestScanSeparatesLostRouteAndExecution(t *testing.T) {
	report := localcheck.Report{
		Scope: localcheck.Scan, Head: strings.Repeat("c", 40), MergeBase: strings.Repeat("d", 40),
		Map: &localcheck.MapStats{Files: 1}, Files: []codemap.ScanFile{{Path: "a.ts"}},
		TestPriorities: []int{0},
		Comparison:     &localcheck.Comparison{Lost: []string{"a.ts"}, EarlierSteps: map[string]string{"a.ts": "old.test.ts"}},
		Coverage: &testcoverage.Report{Reports: 1, Formats: []string{"LCOV"}, Files: []testcoverage.File{
			{Path: "a.ts", State: "measured", Lines: testcoverage.Counts{Hit: 1}},
		}},
	}
	text := renderText(report, allTests)
	if !strings.Contains(text, "Lost test link  ·  No recorded misses") || !strings.Contains(text, "old.test.ts → a.ts") {
		t.Fatal(text)
	}
}
