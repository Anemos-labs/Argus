package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/localcheck"
	"github.com/anemos-labs/argus/internal/testcoverage"
)

func testPriorities(b *strings.Builder, r localcheck.Report, focus bool) {
	total := len(r.TestPriorities)
	if !focus && total == 0 {
		return
	}
	limit := 3
	if focus {
		limit = rows
		if r.Map.Partial || r.Map.PreviousPartial || r.Map.Unresolved > 0 {
			b.WriteString("Some files or links may be missing. Verify the test paths manually.\n")
		}
		if p := r.Patterns; p != nil {
			fmt.Fprintf(b, "Recent edits  ·  %s  ·  %d broad changes skipped\n", count(p.Compared, "commit comparison"), p.Broad)
		} else {
			b.WriteString("No edit history available for ranking.\n")
		}
		if r.Coverage != nil {
			b.WriteString("Use test results from the files you selected. Argus cannot verify the revision or assertions.\n")
		}
	}
	if total == 0 {
		b.WriteString("\nNo test priorities found. Check critical behavior and tests outside the map.\n")
	} else {
		fmt.Fprintf(b, "\nWhere to check tests first (%d)\n", total)
	}
	byPath := make(map[string]*testcoverage.File)
	if r.Coverage != nil {
		for i := range r.Coverage.Files {
			file := &r.Coverage.Files[i]
			byPath[file.Path] = file
		}
	}
	for rank, i := range r.TestPriorities[:min(total, limit)] {
		f := r.Files[i]
		measurement := byPath[f.Path]
		lost := r.Comparison != nil && slices.Contains(r.Comparison.Lost, f.Path)
		fmt.Fprintf(b, "  %d. %s  ·  ", rank+1, f.Path)
		measured := measurement != nil && measurement.State == "measured"
		switch {
		case measured && measurement.Lines.Missed+measurement.Blocks.Missed > 0:
			missedLocations(b, *measurement, 1)
		case lost:
			b.WriteString("Lost test link")
			if measured {
				b.WriteString("  ·  No recorded misses")
			}
		case f.TestDistance == 0:
			b.WriteString("No mapped test")
		case f.TestViaEmbed:
			b.WriteString("Only linked through Go embedding")
		default:
			fmt.Fprintf(b, "Nearest test in %d links", f.TestDistance)
		}
		if f.RecentEdits > 0 {
			fmt.Fprintf(b, "  ·  %s", count(f.RecentEdits, "recent edit"))
		}
		if f.Consumers > 0 {
			fmt.Fprintf(b, "  ·  %s", count(f.Consumers, "direct caller"))
		}
		if measurement != nil && !measured {
			b.WriteString("  ·  No matching measurement")
		}
		b.WriteByte('\n')
		if !focus {
			continue
		}
		testLead(b, r, f, lost)
	}
	if focus {
		if total > limit {
			fmt.Fprintf(b, "  + %d more in the full HTML or JSON scan.\n", total-limit)
		}
		b.WriteString("\nA missing test link cannot establish a gap in coverage. No tests or models ran.\n")
		if r.Coverage == nil {
			b.WriteString("Add --coverage FILE to prioritize measured misses from your test run.\n")
		}
	} else {
		b.WriteString("  Add --tests to see test paths and callers. Static links cannot measure coverage.\n")
	}
}

func testLead(b *strings.Builder, r localcheck.Report, f codemap.ScanFile, lost bool) {
	if lost {
		fmt.Fprintf(b, "     Earlier test path  ·  %s\n", earlierRoute(r.Comparison, f.Path))
		return
	}
	if route := r.ScanTestRoute(f.Path); len(route) > 0 {
		label := "Check assertions"
		if f.TestViaEmbed {
			label = "Check runtime behavior beyond Go embedding"
		}
		fmt.Fprintf(b, "     %s  ·  %s\n", label, compactRoute(route))
		return
	}
	if r.Patterns != nil {
		for _, pair := range r.Patterns.Together {
			if pair.File.Path == f.Path && pair.Other.Test {
				fmt.Fprintf(b, "     Often edited together  ·  %s  ·  %d of %d edits\n", pair.Other.Path, pair.Shared, pair.File.Edits)
				return
			}
		}
	}
	for _, i := range f.Callers {
		if !r.Files[i].Test {
			fmt.Fprintf(b, "     Check behavior through  ·  %s\n", r.Files[i].Path)
			return
		}
	}
	b.WriteString("     Look for external tests before adding a case.\n")
}
