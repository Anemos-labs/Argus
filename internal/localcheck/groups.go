package localcheck

import (
	"cmp"

	"github.com/anemos-labs/argus/internal/codemap"
)

type maintenanceGroup struct {
	kind    string
	members []int
	route   []int
}

func maintenance(scan codemap.ScanReport, shared bool) []maintenanceGroup {
	var all []maintenanceGroup
	for _, loop := range scan.Cycles {
		if len(loop.Route) >= 2 {
			all = append(all, maintenanceGroup{"import_cycle", loop.Members, loop.Route})
		}
	}
	for _, copies := range scan.Copies {
		if len(copies) >= 2 {
			all = append(all, maintenanceGroup{"identical_files", copies, copies})
		}
	}
	if shared {
		for i, f := range scan.Files {
			if !f.Test && f.Consumers >= 3 && (f.TestDistance == 0 || f.TestDistance > 3) {
				path := []int{i}
				all = append(all, maintenanceGroup{"shared_path", path, path})
			}
		}
	}
	return all
}

func paths(files []codemap.ScanFile, ids []int) []string {
	var names []string
	for _, i := range ids {
		names = append(names, files[i].Path)
	}
	return names
}

func (group maintenanceGroup) check(files []codemap.ScanFile, scan bool) Check {
	c := Check{Kind: group.kind, Path: files[group.route[0]].Path, Related: paths(files, group.route[1:])}
	switch group.kind {
	case "import_cycle":
		c.Message = "This group contains an import loop. Follow the route and check initialization order."
		if scan {
			c.Members = group.members
		}
	case "identical_files":
		c.Message = "These files are identical. Check whether they should stay in sync."
	case "shared_path":
		c.Message = "Three or more direct callers. No test was found within three links."
	}
	return c
}

type member struct{ kind, path string }

// Members of each kind partition their paths. Match whole components by
// path, independent of scan indices, ordering or the example loop chosen.
func (r *Report) groups(maps codemap.Revisions) {
	scan := r.Scope == Scan
	var prior []maintenanceGroup
	if !scan || r.Comparison != nil {
		prior = maintenance(maps.Before, scan)
	}
	lookup := make(map[member]int)
	overlap := make([][]int, len(prior))
	for i, group := range prior {
		for _, id := range group.members {
			lookup[member{group.kind, maps.Before.Files[id].Path}] = i
		}
	}

	for _, group := range maintenance(maps.After, scan) {
		// Track whether all members belonged to one earlier group.
		last, subset := -1, true
		for _, id := range group.members {
			path := maps.After.Files[id].Path
			if r.Comparison != nil {
				path = cmp.Or(r.Comparison.Moves[path], path)
			}
			i, ok := lookup[member{group.kind, path}]
			if !ok {
				subset = false
				continue
			}
			if last >= 0 && i != last {
				subset = false
			}
			last = i
			if r.Comparison != nil {
				hits := overlap[i]
				if len(hits) == 0 || hits[len(hits)-1] != len(r.Checks) {
					overlap[i] = append(hits, len(r.Checks))
				}
			}
		}
		// Change checks deliberately omit surviving subsets of old groups.
		if !scan && subset {
			continue
		}
		c := group.check(maps.After.Files, scan)
		if r.Comparison != nil {
			switch {
			case last < 0:
				c.Status = "new"
			case subset && len(group.members) == len(prior[last].members):
				c.Status = "same"
			default:
				c.Status = "changed"
			}
		}
		r.Checks = append(r.Checks, c)
	}
	if r.Comparison == nil {
		return
	}
	for i, group := range prior {
		current := overlap[i]
		if len(current) == 1 && r.Checks[current[0]].Status == "same" {
			continue
		}
		r.Comparison.Earlier = append(r.Comparison.Earlier, EarlierGroup{
			Kind: group.kind, Paths: paths(maps.Before.Files, group.members), Current: current,
		})
	}
}
