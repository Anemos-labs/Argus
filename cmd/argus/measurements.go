package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/testcoverage"
)

// Keep observed execution separate from the map. A browser or a dynamically
// imported module can have measured hits with no static route at all.
func testExecutions(b *strings.Builder, c *testcoverage.Report, scan, full bool) {
	if c == nil || c.TestReports == 0 {
		return
	}
	if len(c.TestPaths) == 0 {
		b.WriteString("  No test files matched recorded hits in scope. Check test paths and report settings.\n")
		return
	}
	type source struct {
		path string
		hit  testcoverage.TestHit
	}
	byTest := make([][]source, len(c.TestPaths))
	for _, f := range c.Files {
		for _, hit := range f.Tests {
			byTest[hit.Test] = append(byTest[hit.Test], source{f.Path, hit})
		}
	}
	order := make([]int, len(byTest))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(len(byTest[b]), len(byTest[a])), cmp.Compare(a, b))
	})
	title := "Tests that reached edits"
	if scan {
		title = "Tests with recorded hits"
	}
	fmt.Fprintf(b, "\n%s (%d)\n", title, len(order))
	limit, examples := 3, 1
	if full {
		limit, examples = rows, rows
	}
	for _, id := range order[:min(len(order), limit)] {
		files := byTest[id]
		fmt.Fprintf(b, "  %s  ·  %s\n", c.TestPaths[id], count(len(files), "file"))
		for _, f := range files[:min(examples, len(files))] {
			fmt.Fprintf(b, "    %s:%d", f.path, f.hit.First)
			if f.hit.Lines > 0 {
				fmt.Fprintf(b, "  ·  %s", count(f.hit.Lines, "line"))
			}
			if f.hit.Blocks > 0 {
				fmt.Fprintf(b, "  ·  %s", count(f.hit.Blocks, "Go block"))
			}
			b.WriteByte('\n')
		}
		if full && len(files) > examples {
			fmt.Fprintf(b, "    + %d more files\n", len(files)-examples)
		}
	}
	if len(order) > limit {
		fmt.Fprintf(b, "  + %d more test files\n", len(order)-limit)
	}
	b.WriteString("  First recorded location per file. Test counts overlap. See HTML or JSON for all matches.\n")
}

func regionLabel(p testcoverage.Region) string {
	if p.StartColumn != 0 {
		return fmt.Sprintf("%d.%d–%d.%d", p.Start, p.StartColumn, p.End, p.EndColumn)
	}
	if p.Start == p.End {
		return fmt.Sprint(p.Start)
	}
	return fmt.Sprintf("%d–%d", p.Start, p.End)
}

func measurementTotals(b *strings.Builder, report *testcoverage.Report, scan bool) {
	if report == nil {
		return
	}
	fmt.Fprintf(b, "\nTest coverage  ·  %s  ·  %s\n", count(report.Reports, "report"), strings.Join(report.Formats, " + "))
	lines, blocks := "Recorded lines in edits", "Go blocks touching edits"
	if scan {
		lines, blocks = "Recorded lines", "Go blocks"
	}
	if len(report.Files) == 0 {
		b.WriteString("  No mapped source files in scope. Test files and deletion-only changes are excluded.\n")
	}
	totals := func(label string, c testcoverage.Counts) {
		if c.Hit+c.Missed > 0 {
			fmt.Fprintf(b, "  %s  ·  %d hit  ·  %d missed\n", label, c.Hit, c.Missed)
		}
	}
	totals(lines, report.Lines)
	totals(blocks, report.Blocks)
	if report.NoData > 0 {
		fmt.Fprintf(b, "  No matching measurements for %s. Missing data cannot show whether a test ran.\n", count(report.NoData, "file"))
	}
	if report.OutOfRange > 0 {
		fmt.Fprintf(b, "  Ignored measurements for %s with lines outside the file. Regenerate the reports.\n", count(report.OutOfRange, "file"))
	}
	if report.Ambiguous+report.Unmatched > 0 {
		fmt.Fprintf(b, "  Report paths  ·  %d unmatched  ·  %d ambiguous. Check repository paths and source roots.\n", report.Unmatched, report.Ambiguous)
	}
}

func measurements(b *strings.Builder, report *testcoverage.Report, scan bool) {
	if report == nil {
		return
	}
	measurementTotals(b, report, scan)
	// Explicit misses first. Do not bury them under a long list of files
	// absent from a partial test run.
	issues := 0
	for _, state := range []string{"measured", "out_of_range", "no_overlap", "missing"} {
		for _, file := range report.Files {
			if file.State != state || state == "measured" && file.Lines.Missed+file.Blocks.Missed == 0 {
				continue
			}
			issues++
			if issues > rows {
				continue
			}
			fmt.Fprintf(b, "  %s  ·  ", file.Path)
			switch state {
			case "out_of_range":
				b.WriteString("Reported line past the end of the file")
			case "missing":
				b.WriteString("File missing from reports")
			case "no_overlap":
				b.WriteString("No measurements in scope")
			default:
				missedLocations(b, file, 6)
			}
			b.WriteByte('\n')
		}
	}
	more(b, issues)
	b.WriteString("  Use reports from this snapshot. Argus cannot verify their revision or what the tests assert.\n")
}

func missedLocations(b *strings.Builder, file testcoverage.File, limit int) {
	var locs []string
	limited := file.Truncated
	for _, p := range file.Regions {
		if p.Hit {
			break
		}
		if len(locs) == limit {
			limited = true
			break
		}
		label := "line "
		if p.StartColumn != 0 {
			label = "block "
		} else if p.Start != p.End {
			label = "lines "
		}
		locs = append(locs, label+regionLabel(p))
	}
	if len(locs) == 0 {
		b.WriteString("Missed measurements. Location limit reached.")
	} else {
		b.WriteString("Missed " + strings.Join(locs, ", "))
	}
	if len(locs) > 0 && limited {
		b.WriteString(" …")
	}
}
