package main

import (
	"fmt"
	"strings"

	"github.com/anemos-labs/argus/internal/testcoverage"
)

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
