package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/localcheck"
)

// A changed test gets first priority. Also look for an unchanged test
// that reaches the same edit, so the new expectation isn't the only one
// the developer checks. Use current routes, one per target, in distance
// order. A fix plan can include unchanged files, so leave it alone.
func unchangedTests(r localcheck.Report) []localcheck.Impact {
	if r.TestPlan == nil || r.FollowUp != nil || len(r.TestPlan.First) == 0 {
		return nil
	}
	skip := make(map[string]bool)
	changed := make(map[string]bool)
	for _, pick := range r.TestPlan.First {
		skip[pick.Path] = true
	}
	for _, edit := range r.Changes {
		changed[edit.Path] = true
	}
	targets := make(map[string]bool)
	for _, edit := range r.Changes {
		if edit.Mapped && !edit.Test && !edit.Deleted && !edit.TestViaEmbed && len(edit.TestRoute) > 1 && changed[edit.TestRoute[0]] {
			targets[edit.Path] = true
		}
	}
	var extra []localcheck.Impact
	for _, t := range r.Tests {
		if t.Previous || changed[t.Path] || skip[t.Path] || len(t.Route) < 2 {
			continue
		}
		target := t.Route[len(t.Route)-1]
		if targets[target] {
			extra = append(extra, t)
			delete(targets, target)
			if len(extra) == 2 {
				break
			}
		}
	}
	return extra
}

// Use the same ranking as the full report. One test may reach many
// edits. Show one example and a count, without repeating its path.
func testShortlist(b *strings.Builder, r localcheck.Report) {
	plan := r.TestPlan
	extra := unchangedTests(r)
	// Keep the primary order intact when it fits. For long plans reserve
	// one slot for a second perspective on an edited test.
	if len(plan.First) >= rows-1 && len(extra) > 1 {
		extra = extra[:1]
	}
	picks := plan.First[:min(rows-len(extra), len(plan.First))]
	shown := len(picks) + len(extra)
	if len(picks) > 0 {
		fmt.Fprintf(b, "\n%s  ·  %d of %s\n", testOrderTitle(r), shown, count(len(r.Tests), "candidate"))
		for i, pick := range picks {
			fmt.Fprintf(b, "  %d. %s", i+1, pick.Path)
			var example []string
			n := 0
			for _, route := range pick.Routes {
				if len(route) == 1 {
					if r.FollowUp != nil {
						b.WriteString("  ·  in fix plan")
					} else {
						b.WriteString("  ·  changed test")
					}
				} else if len(route) > 1 {
					n++
					if example == nil || len(route) < len(example) {
						example = route
					}
				}
			}
			if example != nil {
				target := example[len(example)-1]
				if slices.Contains(plan.ViaEmbed, target) {
					b.WriteString("  ·  via Go embed → ")
				} else if slices.Contains(plan.Steps[target], "launches") {
					b.WriteString("  ·  through a launch → ")
				} else {
					b.WriteString("  → ")
				}
				b.WriteString(target)
				if n > 1 {
					fmt.Fprintf(b, " + %d more", n-1)
				}
			}
			b.WriteByte('\n')
		}
		for i, t := range extra {
			fmt.Fprintf(b, "  %d. %s  ·  unchanged test → %s\n", len(picks)+i+1, t.Path, t.Route[len(t.Route)-1])
		}
		if n := len(plan.First) - len(picks); n > 0 {
			fmt.Fprintf(b, "  First round continues with %s.\n", count(n, "more test"))
		}
	} else {
		b.WriteString("\nNo current test path found. Check the changed behavior manually.\n")
	}
	if len(plan.ViaEmbed) > 0 {
		fmt.Fprintf(b, "  %s linked only through Go embedding. Check runtime behavior separately.\n", count(len(plan.ViaEmbed), "file"))
	}
	if plan.Limited {
		b.WriteString("  A search limit reduced the choice between equally near tests.\n")
	}
	if n := len(plan.Unlinked); n > 0 {
		fmt.Fprintf(b, "\nNo static test path within %d links for %s.\n", r.Depth, count(n, "path"))
		for _, gap := range plan.Unlinked[:min(n, 3)] {
			fmt.Fprintf(b, "  %s  ·  %s\n", gap.Path, testGapReason(gap))
		}
		if n > 3 {
			fmt.Fprintf(b, "  + %d more\n", n-3)
		}
	}
	if m := r.Map; m != nil && (m.Partial || m.PreviousPartial || m.ImportLimit || m.Unresolved > 0) {
		b.WriteString("  The code map may miss connections.\n")
	}
	b.WriteString("\nStatic links only. No tests ran.\n")
	if len(extra) > 0 || len(r.Tests) > shown || len(plan.Unlinked) > 3 || slices.ContainsFunc(picks, func(p localcheck.TestPick) bool {
		return len(p.Routes) > 1 || len(p.Routes) > 0 && len(p.Routes[0]) > 2
	}) {
		b.WriteString("Use --tests instead of --tests=first for the full plan.\n")
	}
}
