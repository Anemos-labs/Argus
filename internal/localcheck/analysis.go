package localcheck

import (
	"cmp"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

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
	after := maps.After
	r.Map = &MapStats{Files: len(after.Files), Tests: after.Tests, Links: after.Links, Skipped: after.Skipped,
		Excluded: after.Excluded, Unresolved: after.Unresolved, Partial: after.Partial, ImportLimit: maps.ImportLimit}
	before := maps.Before
	old, now := index(before), index(after)
	deleted := make(map[string]bool)
	if r.Scope == Scan {
		r.Files = after.Files
		before = codemap.ScanReport{}
		old = nil
	} else {
		r.Map.PreviousPartial = before.Partial
		r.Depth = 3
		steps := map[string]int{}
		for _, f := range diff.Files {
			file, ok := now[f.Path]
			var route []string
			if f.Deleted {
				file, ok = old[f.Path]
				deleted[f.Path] = true
			} else if ok && targets[f.Path] {
				route = nearestTest(after.Files, file, r.Depth, steps)
			}
			r.Changes = append(r.Changes, Change{
				Path: f.Path, Deleted: f.Deleted, Test: file.Test, Mapped: ok,
				TestDistance: file.TestDistance, Consumers: file.Consumers, TestRoute: route,
			})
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
				r.Checks = append(r.Checks, Check{"lost_import", lost.Caller, []string{lost.Target}, message})
			}
		}
		r.impact(before, after, now, targets)
	}
	r.groups(before, after)
	for _, f := range after.Files {
		if f.Test {
			continue
		}
		prior := old[f.Path]
		switch {
		case r.Scope == Scan:
			if f.Consumers >= 3 && (f.TestDistance == 0 || f.TestDistance > 3) {
				r.Checks = append(r.Checks, Check{"shared_path", f.Path, nil, "Three or more direct callers. No test was found within three links."})
			}
		case prior.TestDistance > 0 && f.TestDistance == 0:
			r.Checks = append(r.Checks, Check{"test_link_lost", f.Path, nil, "A test used to reach this file. Check whether another test still exercises it."})
		case changeset[f.Path] && f.TestDistance == 0:
			r.Checks = append(r.Checks, Check{"check_tests", f.Path, nil, "No static path from a test. Check behavior in a targeted test."})
		}
	}
	for _, f := range r.Changes {
		if f.Deleted && f.Test {
			r.Checks = append(r.Checks, Check{"removed_test", f.Path, nil, "Check that the scenarios in this test still run after the change."})
		}
	}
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
			next = -1
			for _, i := range f.Callers {
				caller := files[i]
				if caller.Test == (f.TestDistance == 1) && caller.TestDistance == f.TestDistance-1 {
					next = i
					break
				}
			}
			steps[f.Path] = next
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

// A surviving subset of an old component is still an existing group.
// Compare membership by path because indices change as files move.
func existingGroup(files []codemap.ScanFile, group []int, prior map[string]int) bool {
	id := 0
	for _, i := range group {
		previous := prior[files[i].Path]
		if previous == 0 || id != 0 && id != previous {
			return false
		}
		id = previous
	}
	return id != 0
}

func (r *Report) groups(before, after codemap.ScanReport) {
	cycles, copies := map[string]int{}, map[string]int{}
	for i, group := range before.Cycles {
		for _, id := range group.Members {
			cycles[before.Files[id].Path] = i + 1
		}
	}
	for i, group := range before.Copies {
		for _, id := range group {
			copies[before.Files[id].Path] = i + 1
		}
	}
	for _, c := range after.Cycles {
		if len(c.Route) < 2 || existingGroup(after.Files, c.Members, cycles) {
			continue
		}
		var route []string
		for _, i := range c.Route[1:] {
			route = append(route, after.Files[i].Path)
		}
		r.Checks = append(r.Checks, Check{"import_cycle", after.Files[c.Route[0]].Path, route,
			"This group contains an import loop. Follow the route and check initialization order."})
	}
	for _, group := range after.Copies {
		if len(group) < 2 || existingGroup(after.Files, group, copies) {
			continue
		}
		var paths []string
		for _, i := range group[1:] {
			paths = append(paths, after.Files[i].Path)
		}
		r.Checks = append(r.Checks, Check{"identical_files", after.Files[group[0]].Path, paths,
			"These files are identical. Check whether they should stay in sync."})
	}
}
