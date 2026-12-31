package localcheck

import (
	"cmp"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

const impactDepth = 3

func index(scan codemap.ScanReport) map[string]codemap.ScanFile {
	m := make(map[string]codemap.ScanFile, len(scan.Files))
	for _, f := range scan.Files {
		m[f.Path] = f
	}
	return m
}

func (r *Report) targetPaths(diff changes.Diff) (edited, targets map[string]bool) {
	edited = make(map[string]bool, len(diff.Files))
	for _, f := range diff.Files {
		edited[f.Path] = true
	}
	if r.FollowUp == nil {
		return edited, edited
	}
	targets = map[string]bool{}
	for _, item := range r.FollowUp.Findings {
		if item.Status != "unknown" {
			targets[item.Path] = true
		}
	}
	return edited, targets
}

func (r *Report) populate(maps codemap.Revisions, diff changes.Diff, changeset, targets map[string]bool) {
	before, after := maps.Before, maps.After
	stats := mapStats(after)
	r.Map = &stats
	if r.Scope == Scan {
		r.Files = after.Files
		if r.MergeBase != "" {
			r.Map.PreviousPartial = before.Partial
			r.Comparison = compareTests(maps)
		}
		r.TestPriorities = codemap.TestPriorities(r.Files, r.testEvidence())
		r.groups(maps)
		return
	}
	old, now := index(before), index(after)
	deleted := make(map[string]bool)
	r.Map.ImportLimit = maps.ImportLimit
	r.Map.PreviousPartial = before.Partial
	r.Depth = impactDepth
	for _, f := range diff.Files {
		file, ok := now[f.Path]
		if f.Deleted {
			file, ok = old[f.Path]
			deleted[f.Path] = true
		}
		var lines []int
		if !f.Deleted && !f.Gitlink && f.Omission == "" {
			for _, span := range f.Lines[:min(4, len(f.Lines))] {
				lines = append(lines, span[0])
			}
		}
		r.Changes = append(r.Changes, Change{
			Path: f.Path, Deleted: f.Deleted, Test: file.Test, Mapped: ok, AfterLines: lines,
			TestDistance: file.TestDistance, TestViaEmbed: file.TestViaEmbed, Consumers: file.Consumers,
		})
	}
	r.TestPlan = planTests(after.Files, targets, deleted, r.Depth, maxTestChoices)
	routes := r.TestPlan.byTarget()
	for target, route := range routes {
		if steps := maps.RouteKinds(route); len(steps) != 0 {
			if r.TestPlan.Steps == nil {
				r.TestPlan.Steps = make(map[string][]string, len(routes))
			}
			r.TestPlan.Steps[target] = steps
		}
	}
	for i, f := range r.Changes {
		r.Changes[i].TestRoute = routes[f.Path]
	}
	for _, lost := range maps.LostImports {
		// A missing map entry alone is insufficient to infer removal.
		if deleted[lost.Target] {
			message := "A relative import still names a removed module. Check its new path or replacement."
			if strings.HasSuffix(lost.Caller, ".go") {
				message = "A //go:embed directive still names the removed file. Check the pattern before building."
			} else if lost.Asset {
				message = "A local reference still points to a removed asset. Update the path or restore the file."
			}
			r.Checks = append(r.Checks, Check{Kind: "lost_import", Path: lost.Caller, Related: []string{lost.Target}, Message: message})
		}
	}
	r.impact(before, after, now, targets)
	r.groups(maps)
	hits := map[string]bool{}
	if r.Coverage != nil {
		for _, source := range r.Coverage.Files {
			if source.Lines.Hit+source.Blocks.Hit > 0 {
				hits[source.Path] = true
			}
		}
	}
	for _, f := range after.Files {
		if f.Test {
			continue
		}
		prior := old[cmp.Or(maps.Moves[f.Path], f.Path)]
		switch {
		case prior.TestDistance > 0 && !prior.TestViaEmbed && f.TestDistance == 0 && !before.Partial && !after.Partial:
			message := "A static test link disappeared. Check whether a test still exercises this file."
			if hits[f.Path] {
				message = "A static test link disappeared. The suite still reached edits here. Verify that the earlier scenarios still run."
			}
			r.Checks = append(r.Checks, Check{Kind: "test_link_lost", Path: f.Path, Message: message})
		case changeset[f.Path] && f.TestDistance == 0:
			message := "No static path from a test. Check behavior in a targeted test."
			if hits[f.Path] {
				message = "The suite reached edits here without a static test path. Check the assertions for this behavior."
			}
			r.Checks = append(r.Checks, Check{Kind: "check_tests", Path: f.Path, Message: message})
		}
	}
	for _, f := range r.Changes {
		if f.Deleted && f.Test {
			r.Checks = append(r.Checks, Check{Kind: "removed_test", Path: f.Path, Message: "Check that the scenarios in this test still run after the change."})
		}
	}
}

// ScanTestRoute expands a single route on demand so a large repository
// with long chains needs no repeated paths in the JSON report.
func (r *Report) ScanTestRoute(path string) []string {
	i, ok := slices.BinarySearchFunc(r.Files, path, func(f codemap.ScanFile, path string) int {
		return strings.Compare(f.Path, path)
	})
	if !ok {
		return nil
	}
	return nearestTest(r.Files, r.Files[i], len(r.Files), nil)
}

// NearbyTests finds one test per file within the same distance used by
// change checks. A scan can contain long chains, so avoid expanding every
// complete route or rescanning the same callers for shared dependencies.
func (r *Report) NearbyTests() map[string]string {
	names := make(map[string]string)
	steps := make(map[string]int)
	for _, f := range r.Files {
		if f.TestViaEmbed {
			continue
		}
		if route := nearestTest(r.Files, f, impactDepth, steps); route != nil {
			names[f.Path] = route[0]
		}
	}
	return names
}

// Follow the scan's shortest distances uphill to one current test. Require
// a descending distance at every edge, including through import cycles.
// Cache the first step for shared dependencies to avoid rescanning hubs.
func nearestTest(files []codemap.ScanFile, f codemap.ScanFile, depth int, steps map[string]int) []string {
	if f.Test || f.TestDistance < 1 || f.TestDistance > depth {
		return nil
	}
	route := make([]string, f.TestDistance+1)
	for !f.Test {
		route[f.TestDistance] = f.Path
		next, ok := steps[f.Path]
		if !ok {
			next = f.TestCaller(files)
			if steps != nil {
				steps[f.Path] = next
			}
		}
		if next < 0 {
			return nil
		}
		f = files[next]
	}
	route[0] = f.Path
	return route
}

// Build a shortest route for each reachable consumer in each revision.
// Never join a current edge to a historical edge. A surviving current
// route takes priority even when a previous route was shorter.
func (r *Report) impact(before, after codemap.ScanReport, now map[string]codemap.ScanFile, changed map[string]bool) {
	seen := make(map[string]bool)
	for pass, scan := range []codemap.ScanReport{after, before} {
		parent := make([]int, len(scan.Files))
		var queue []int
		for i, f := range scan.Files {
			parent[i] = -1
			if changed[f.Path] {
				parent[i] = i
				queue = append(queue, i)
			}
		}
		for distance := 0; distance <= r.Depth && len(queue) > 0; distance++ {
			var next []int
			for _, i := range queue {
				f := scan.Files[i]
				if distance < r.Depth {
					for _, caller := range f.Callers {
						if parent[caller] != -1 {
							continue
						}
						parent[caller] = i
						next = append(next, caller)
					}
				}
				current, exists := now[f.Path]
				if !exists || seen[f.Path] || distance == 0 && !current.Test {
					continue
				}
				seen[f.Path] = true
				item := Impact{Path: f.Path, Previous: pass == 1}
				for k := i; ; k = parent[k] {
					item.Route = append(item.Route, scan.Files[k].Path)
					if parent[k] == k {
						break
					}
				}
				if current.Test {
					r.Tests = append(r.Tests, item)
				} else {
					r.Callers = append(r.Callers, item)
				}
			}
			queue = next
		}
	}
	less := func(a, b Impact) int {
		return cmp.Or(cmp.Compare(len(a.Route), len(b.Route)), strings.Compare(a.Path, b.Path))
	}
	slices.SortFunc(r.Tests, less)
	slices.SortFunc(r.Callers, less)
}
