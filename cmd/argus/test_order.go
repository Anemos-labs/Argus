package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/localcheck"
)

func testOrder(b *strings.Builder, r localcheck.Report, full bool) {
	plan := r.TestPlan
	if plan == nil {
		if r.FollowUp != nil {
			b.WriteString("\nNo verified finding locations to match to tests.\n")
		} else {
			b.WriteString("\nNo changes could be matched to tests.\n")
		}
		return
	}
	if !full && len(r.Tests) == 0 && !slices.ContainsFunc(plan.Unlinked, func(g localcheck.TestGap) bool { return g.Reason != "outside_map" }) {
		return
	}

	picked := make(map[string]bool, len(plan.First))
	if len(plan.First) > 0 {
		fmt.Fprintf(b, "\nTests to run first (%d of %d)\n", len(plan.First), len(r.Tests))
		for i, test := range plan.First {
			picked[test.Path] = true
			if !full && i >= rows {
				continue
			}
			fmt.Fprintf(b, "  %d. %s", i+1, test.Path)
			direct := slices.ContainsFunc(test.Routes, func(p []string) bool { return len(p) == 1 })
			n := len(test.Routes)
			if direct {
				n--
				if r.FollowUp != nil {
					b.WriteString("  ·  test in fix plan")
				} else {
					b.WriteString("  ·  changed test")
				}
			}
			if n > 0 {
				fmt.Fprintf(b, "  ·  %s", count(n, "linked file"))
			}
			b.WriteByte('\n')
			for _, route := range test.Routes {
				if len(route) < 2 {
					continue
				}
				fmt.Fprintf(b, "     %s\n", strings.Join(route, " → "))
				if !full {
					break
				}
			}
		}
		if plan.Limited {
			b.WriteString("  A search limit reduced the choice between equally near tests.\n")
		}
	}

	var other []localcheck.Impact
	for _, test := range r.Tests {
		if !picked[test.Path] {
			other = append(other, test)
		}
	}
	label := "Tests to consider"
	if len(plan.First) > 0 {
		label = "Other tests to consider"
	}
	impacts(b, label, other, full)
	if n := len(plan.Unlinked); n > 0 {
		fmt.Fprintf(b, "\nNo current test within %d links for %s. Check manually.\n", r.Depth, count(n, "path"))
		if full {
			for _, gap := range plan.Unlinked {
				reason := "No static test link"
				switch gap.Reason {
				case "too_far":
					reason = "Nearest test is " + count(gap.Distance, "link") + " away"
				case "outside_map":
					reason = "Outside the map"
				case "removed":
					reason = "Removed or renamed"
				}
				fmt.Fprintf(b, "  %s  ·  %s\n", gap.Path, reason)
			}
		}
	}
	if full {
		if m := r.Map; m != nil && (m.Partial || m.PreviousPartial || m.ImportLimit || m.Unresolved > 0) {
			b.WriteString("\nSome connections may be missing. Check unlisted dependencies manually.\n")
		}
		b.WriteString("\nStatic links suggest where to start. Run the full suite before merging. No tests ran.\n")
	} else if len(plan.Unlinked) > 0 || len(picked) > rows || slices.ContainsFunc(plan.First, func(p localcheck.TestPick) bool { return len(p.Routes) > 1 }) {
		b.WriteString("  Add --tests to see the full test plan.\n")
	}
}
