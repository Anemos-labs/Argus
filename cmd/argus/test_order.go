package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/localcheck"
)

// Keep ordinary routes compact. Show the point where a test starts a
// separate Node process or worker, including launches by a helper.
func testRoute(route, steps []string) string {
	if !slices.Contains(steps, "launches") || len(steps)+1 != len(route) {
		return strings.Join(route, " → ")
	}
	var b strings.Builder
	b.WriteString(route[0])
	for i, kind := range steps {
		b.WriteString("  ")
		b.WriteString(kind)
		b.WriteString(" → ")
		b.WriteString(route[i+1])
	}
	return b.String()
}

type testDisplay int

const (
	summaryTests testDisplay = iota
	allTests
	firstTests
)

func testOrderTitle(r localcheck.Report) string {
	if r.Coverage != nil && r.Coverage.TestReports > 0 || len(r.TestPlan.ViaEmbed) > 0 {
		return "Static test suggestions"
	}
	return "Tests to run first"
}

func testOrder(b *strings.Builder, r localcheck.Report, view testDisplay) {
	if r.Review != nil && r.Review.TestIdea != nil {
		idea := r.Review.TestIdea
		fmt.Fprintf(b, "\nWhat to test  ·  %s:%d\n  %s\n  %s\n", idea.Path, idea.Line, idea.Change, idea.Try)
	}
	if r.Review != nil && r.Review.LostTests != nil {
		loss := r.Review.LostTests
		fmt.Fprintf(b, "\nLost test links  ·  %s", count(loss.Files, "file"))
		if loss.Outside > 0 {
			fmt.Fprintf(b, "  ·  %d outside the diff", loss.Outside)
		}
		b.WriteString("\n  The map no longer shows a test path. Actual coverage may be unchanged.\n")
		for _, e := range loss.Examples {
			fmt.Fprintf(b, "  Before  ·  %s", strings.Join(e.Route, " → "))
			if e.Path != e.Route[len(e.Route)-1] {
				fmt.Fprintf(b, "  ·  now %s", e.Path)
			}
			b.WriteByte('\n')
		}
		if len(loss.Examples) < loss.Files {
			fmt.Fprintf(b, "  Showing %d of %d paths. Use --html to see the affected files.\n", len(loss.Examples), loss.Files)
		}
	}
	plan := r.TestPlan
	if plan == nil {
		if r.FollowUp != nil {
			b.WriteString("\nNo verified finding locations to match to tests.\n")
		} else {
			b.WriteString("\nNo changes could be matched to tests.\n")
		}
		return
	}
	if view == firstTests {
		testShortlist(b, r)
		return
	}
	full := view == allTests
	if !full && len(r.Tests) == 0 && !slices.ContainsFunc(plan.Unlinked, func(g localcheck.TestGap) bool { return g.Reason != "outside_map" }) {
		return
	}

	picked := make(map[string]bool, len(plan.First))
	embedded := make(map[string]bool)
	for _, path := range plan.ViaEmbed {
		embedded[path] = true
	}
	if len(plan.First) > 0 {
		fmt.Fprintf(b, "\n%s (%d of %d)\n", testOrderTitle(r), len(plan.First), len(r.Tests))
		if len(embedded) > 0 {
			fmt.Fprintf(b, "  %s linked only through Go embedding. Check runtime behavior separately.\n", count(len(embedded), "file"))
		}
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
				suffix := ""
				if embedded[route[len(route)-1]] {
					suffix = "  ·  Go embed"
				}
				fmt.Fprintf(b, "     %s%s\n", testRoute(route, plan.Steps[route[len(route)-1]]), suffix)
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
		fmt.Fprintf(b, "\nNo static test path within %d links for %s.\n", r.Depth, count(n, "path"))
		if full {
			for _, gap := range plan.Unlinked {
				fmt.Fprintf(b, "  %s  ·  %s\n", gap.Path, testGapReason(gap))
			}
		}
	}
	if full {
		if m := r.Map; m != nil && (m.Partial || m.PreviousPartial || m.ImportLimit || m.Unresolved > 0) {
			b.WriteString("\nSome connections may be missing. A test outside the map can still reach these files.\n")
		}
		b.WriteString("\nStatic links suggest where to start. Run the full suite before merging. No tests ran.\n")
	} else if len(plan.Unlinked) > 0 || len(picked) > rows || slices.ContainsFunc(plan.First, func(p localcheck.TestPick) bool { return len(p.Routes) > 1 }) {
		b.WriteString("  Add --tests to see the full test plan.\n")
	}
}

func testGapReason(gap localcheck.TestGap) string {
	reason := "No static test link"
	switch gap.Reason {
	case "too_far":
		reason = "Nearest test is " + count(gap.Distance, "link") + " away"
	case "outside_map":
		reason = "Outside the map"
	case "path_filter":
		reason = "Skipped because of its file or folder name"
	case "removed":
		reason = "Removed or renamed"
	}
	return reason
}
