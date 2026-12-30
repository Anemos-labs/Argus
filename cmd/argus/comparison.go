package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/localcheck"
)

// Show the branch differences first and count unchanged groups once.
// Keep the original check order intact for the full HTML and JSON reports.
func branchChecks(b *strings.Builder, r localcheck.Report) []localcheck.Check {
	c := r.Comparison
	var fresh, changed []localcheck.Check
	for _, check := range r.Checks {
		switch check.Status {
		case "new":
			fresh = append(fresh, check)
		case "changed":
			changed = append(changed, check)
		}
	}
	var earlier []localcheck.EarlierGroup
	for _, g := range c.Earlier {
		if len(g.Current) == 0 {
			earlier = append(earlier, g)
		}
	}
	fmt.Fprintf(b, "\nMaintenance checks  ·  %d newly seen  ·  %d changed  ·  %d same  ·  %d earlier only\n",
		len(fresh), len(changed), len(r.Checks)-len(fresh)-len(changed), len(earlier))
	if c.Before.Partial || r.Map.Partial {
		b.WriteString("One or both maps are incomplete. Missing files or links can explain a difference.\n")
	}
	if len(c.Moves) > 0 {
		fmt.Fprintf(b, "  Matched %s by content.\n", count(len(c.Moves), "exact move"))
	}
	if len(earlier) > 0 {
		names := map[string]string{"shared_path": "Shared file", "identical_files": "Identical files", "import_cycle": "Import loop"}
		for _, g := range earlier[:min(rows, len(earlier))] {
			fmt.Fprintf(b, "  Earlier only  ·  %s  ·  %s", names[g.Kind], strings.Join(g.Paths[:min(4, len(g.Paths))], ", "))
			if len(g.Paths) > 4 {
				fmt.Fprintf(b, " … +%d", len(g.Paths)-4)
			}
			b.WriteByte('\n')
		}
		more(b, len(earlier))
		b.WriteString("  Check for files that moved or left the map before assuming a fix.\n")
	}
	fmt.Fprintf(b, "\nStatic test links  ·  %s lost a route  ·  %d gained one\n", count(len(c.Lost), "file"), len(c.Gained))
	for _, p := range c.Lost[:min(rows, len(c.Lost))] {
		fmt.Fprintf(b, "  Lost  ·  %s  ·  Earlier route  ·  %s\n", p, earlierRoute(c, p))
	}
	more(b, len(c.Lost))
	for _, p := range c.Gained[:min(rows, len(c.Gained))] {
		fmt.Fprintf(b, "  Gained  ·  %s  ·  Current route  ·  %s\n", p, compactRoute(r.ScanTestRoute(p)))
	}
	more(b, len(c.Gained))
	if len(c.Lost)+len(c.Gained) > 0 {
		b.WriteString("  Run the relevant tests to verify coverage.\n")
	}
	if r.Coverage != nil && r.Workspace != nil {
		b.WriteString("  Imported measurements apply only to the selected local files.\n")
	} else if r.Coverage != nil {
		b.WriteString("  Imported measurements apply only to the selected commit.\n")
	}
	return append(fresh, changed...)
}

func earlierRoute(c *localcheck.Comparison, path string) string {
	var names []string
	p := cmp.Or(c.Moves[path], path)
	for p != "" && len(names) <= len(c.EarlierSteps) {
		names = append(names, p)
		p = c.EarlierSteps[p]
	}
	slices.Reverse(names)
	return compactRoute(names)
}

func compactRoute(names []string) string {
	if len(names) > 6 {
		names = []string{names[0], names[1], "…", names[len(names)-2], names[len(names)-1]}
	}
	return strings.Join(names, " → ")
}
