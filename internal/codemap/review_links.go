package codemap

import (
	"path"
	"slices"
)

// ReviewLinks indexes incoming code references for one exact revision.
// The PR impact map mixes old and new edges and can truncate before the
// first test. Neither is suitable for following a path across several files.
// Keep this separate index local to the host, outside persisted reports.
type ReviewLinks struct {
	head     string
	callers  map[string][]string
	tests    map[string]bool
	launches map[string][]nodeLaunch
	lost     *LostTestLinks
}

// IsTest identifies a test in the same HEAD graph used for Links.
func (r ReviewLinks) IsTest(head, name string) bool {
	return head != "" && r.head == head && r.tests[name]
}

// LostTests describes the change from the PR fork, never a newer target
// branch. Keep the comparison independent of the sampled impact graph.
func (r ReviewLinks) LostTests(base, head string) *LostTestLinks {
	if r.lost == nil || head == "" || r.head != head || base == "" || r.lost.Base != base {
		return nil
	}
	return r.lost
}

func reviewLinks(head string, g graph, base, updated map[string]*file) ReviewLinks {
	r := ReviewLinks{head: head, callers: make(map[string][]string), tests: make(map[string]bool)}
	for _, name := range g.paths {
		f := updated[name]
		if f == nil {
			f = base[name]
		}
		if candidateTest(name, f) {
			r.tests[name] = true
		}
		if f != nil && len(f.Launches) != 0 {
			if r.launches == nil {
				r.launches = make(map[string][]nodeLaunch)
			}
			r.launches[name] = f.Launches
		}
	}
	// The resolver emits links in stable source and target order.
	// Packaging a resource alone cannot show how a test uses its code.
	for _, link := range g.links {
		if directLink(link) && link.Kind != "embeds" {
			r.callers[link.To] = append(r.callers[link.To], link.From)
		}
	}
	return r
}

// LaunchOffset locates the first call that launches this exact file. Only
// reuse offsets on their own revision and on a resolved edge.
func (r ReviewLinks) LaunchOffset(head, from, to string) (int, bool) {
	sites := r.launches[from]
	if len(sites) != 0 && r.Links(head, from, to) {
		for _, site := range sites {
			if path.Join(path.Dir(from), site.Path) == to {
				return site.Offset, true
			}
		}
	}
	return 0, false
}

// Links reports a direct file-level reference, never proof that
// any particular symbol in that file is used.
func (r ReviewLinks) Links(head, from, to string) bool {
	if r.head == "" || head != r.head {
		return false
	}
	_, found := slices.BinarySearch(r.callers[to], from)
	return found
}

// Consumers returns the files that directly import, use or launch a file
// on this revision, even when they fall outside the impact map sample.
// Callers still have to screen both ends before supplying any excerpts.
func (r ReviewLinks) Consumers(head, name string) []string {
	if head == "" || head != r.head {
		return nil
	}
	return slices.Clone(r.callers[name])
}

// MaxTestRoutes bounds the sample of test paths returned by Routes.
const MaxTestRoutes = 48

// Routes returns short paths from a test to an assigned change. The caller
// supplies the screened revision's membership check. No hop may bypass it.
// Limit both the work per assignment and the share of a single busy file.
func (r ReviewLinks) Routes(head string, edits []string, eligible func(string) bool) [][]string {
	if r.head == "" || head != r.head || eligible == nil {
		return nil
	}
	const (
		perEdit   = 8
		maxVisits = 16_384
	)
	assigned := make(map[string]bool, len(edits))
	var roots []string
	for _, path := range edits {
		if !assigned[path] && !r.tests[path] && eligible(path) {
			roots = append(roots, path)
		}
		assigned[path] = true
	}
	// Give each edit a first match before any edit gets a second.
	// Reserve a share of the remaining walk for later roots, too.
	var rounds [perEdit][][]string
	remaining := maxVisits
	for j, edit := range roots {
		if len(rounds[0]) == MaxTestRoutes || remaining == 0 {
			break
		}
		visits := max(1, remaining/(len(roots)-j))
		found := 0
		type step struct {
			path     string
			distance int
		}
		next := map[string]string{edit: ""}
		queue := []step{{path: edit}}
		for i := 0; i < len(queue) && found < perEdit && visits > 0; i++ {
			from := queue[i]
			for _, caller := range r.callers[from.path] {
				if visits == 0 {
					break
				}
				visits--
				remaining--
				if _, seen := next[caller]; seen || !eligible(caller) {
					continue
				}
				next[caller] = from.path
				if !r.tests[caller] {
					if from.distance+1 < maxHops {
						queue = append(queue, step{path: caller, distance: from.distance + 1})
					}
					continue
				}
				if assigned[caller] {
					continue
				}
				route := make([]string, 0, from.distance+2)
				for p := caller; p != ""; p = next[p] {
					route = append(route, p)
				}
				rounds[found] = append(rounds[found], route)
				found++
				if found == perEdit {
					break
				}
			}
		}
	}
	var routes [][]string
	for _, row := range rounds {
		routes = append(routes, row[:min(len(row), MaxTestRoutes-len(routes))]...)
	}
	return routes
}
