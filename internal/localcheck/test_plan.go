package localcheck

import (
	"container/heap"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/codemap"
)

// TestPlan orders a first round of tests without changing the complete
// candidate list. Each target has one explanation or appears in Unlinked.
// Only current edges qualify, even if a test survives from an older map.
type TestPlan struct {
	First    []TestPick          `json:"first"`
	Steps    map[string][]string `json:"steps,omitempty"` // link kinds for each selected target path
	Unlinked []TestGap           `json:"unlinked"`
	Limited  bool                `json:"limited,omitempty"`
	ViaEmbed []string            `json:"viaEmbed,omitempty"` // route targets reached only via Go embedding
}

// A missing route cannot establish whether the code is tested.
type TestGap struct {
	Path     string `json:"path"`
	Reason   string `json:"reason"`
	Distance int    `json:"distance,omitempty"`
}

type TestPick struct {
	Path string `json:"path"`
	// One shortest route to each assigned target, starting at Path.
	// A one-element route means the test itself was a target.
	Routes [][]string `json:"routes"`
}

func (p *TestPlan) byTarget() map[string][]string {
	if p == nil {
		return nil
	}
	routes := make(map[string][]string)
	for _, test := range p.First {
		for _, route := range test.Routes {
			if len(route) > 1 {
				routes[route[len(route)-1]] = route
			}
		}
	}
	return routes
}

// Bound the search for alternatives independently of the graph size.
// When the budget runs out we still retain a nearest test for each target.
const maxTestChoices = 100_000

func planTests(files []codemap.ScanFile, targets, deleted map[string]bool, depth, budget int) *TestPlan {
	if len(targets) == 0 {
		return nil
	}
	plan := &TestPlan{First: []TestPick{}, Unlinked: []TestGap{}}
	// The target can be absent from Files after removal or filtering.
	remaining := make(map[string]TestGap, len(targets))
	for path := range targets {
		reason := "outside_map"
		if deleted[path] {
			reason = "removed"
		}
		remaining[path] = TestGap{Path: path, Reason: reason}
	}
	candidates := make(map[string]*testCandidate)
	choices := make(map[string][]*testCandidate)
	add := func(route []string) {
		name, target := route[0], route[len(route)-1]
		c := candidates[name]
		if c == nil {
			c = &testCandidate{path: name, selected: targets[name]}
			candidates[name] = c
		}
		c.routes = append(c.routes, route)
		choices[target] = append(choices[target], c)
		c.score++
	}
	steps := make(map[string]int)
	walk := routeSearch{files: files, seen: make([]int, len(files)), next: make([]int, len(files)), budget: budget}
	for i, file := range files {
		if !targets[file.Path] {
			continue
		}
		switch {
		case file.Test:
			add([]string{file.Path})
		case file.TestDistance == 0:
			remaining[file.Path] = TestGap{Path: file.Path, Reason: "no_link"}
		case file.TestDistance > depth:
			remaining[file.Path] = TestGap{Path: file.Path, Reason: "too_far", Distance: file.TestDistance}
		default:
			if file.TestViaEmbed {
				plan.ViaEmbed = append(plan.ViaEmbed, file.Path)
			}
			if walk.alternatives(i, add) {
				continue
			}
			plan.Limited = true
			if len(choices[file.Path]) == 0 {
				if route := nearestTest(files, file, depth, steps); route != nil {
					add(route)
				}
			}
		}
	}

	// Keep selected tests first. Then take the test that adds the most
	// unassigned targets, updating only the alternatives for those files.
	q := make(testQueue, 0, len(candidates))
	for _, c := range candidates {
		c.index = len(q)
		q = append(q, c)
	}
	heap.Init(&q)
	for q.Len() > 0 {
		c := heap.Pop(&q).(*testCandidate)
		if c.score == 0 {
			break
		}
		pick := TestPick{Path: c.path}
		for _, route := range c.routes {
			target := route[len(route)-1]
			if _, ok := remaining[target]; !ok {
				continue
			}
			pick.Routes = append(pick.Routes, route)
			delete(remaining, target)
			for _, other := range choices[target] {
				if other.index >= 0 {
					other.score--
					heap.Fix(&q, other.index)
				}
			}
		}
		plan.First = append(plan.First, pick)
	}
	for _, gap := range remaining {
		if gap.Reason == "outside_map" && codemap.FilteredSource(gap.Path) {
			gap.Reason = "path_filter"
		}
		plan.Unlinked = append(plan.Unlinked, gap)
	}
	slices.SortFunc(plan.Unlinked, func(a, b TestGap) int { return strings.Compare(a.Path, b.Path) })
	return plan
}

// Scan distances form a downhill graph. A test reached by several paths
// still counts once per target. Reuse arrays between walks, including on
// large edits with many targets but no common callers.
type routeSearch struct {
	files             []codemap.ScanFile
	seen, next, queue []int
	budget            int
}

func (s *routeSearch) alternatives(target int, add func([]string)) bool {
	stamp := target + 1
	s.queue = append(s.queue[:0], target)
	for i := 0; i < len(s.queue); i++ {
		from := s.queue[i]
		f := s.files[from]
		for _, id := range f.Callers {
			if s.budget == 0 {
				return false
			}
			s.budget--
			caller := s.files[id]
			if s.seen[id] == stamp || caller.Test != (f.TestDistance == 1) || caller.TestDistance != f.TestDistance-1 {
				continue
			}
			s.next[id], s.seen[id] = from, stamp
			if !caller.Test {
				s.queue = append(s.queue, id)
				continue
			}
			route := make([]string, 0, s.files[target].TestDistance+1)
			for j := id; j != target; j = s.next[j] {
				route = append(route, s.files[j].Path)
			}
			add(append(route, s.files[target].Path))
		}
	}
	return true
}

type testCandidate struct {
	path         string
	selected     bool
	routes       [][]string
	score, index int
}

type testQueue []*testCandidate

func (q testQueue) Len() int { return len(q) }
func (q testQueue) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.selected != b.selected {
		return a.selected
	}
	if a.score != b.score {
		return a.score > b.score
	}
	return a.path < b.path
}
func (q testQueue) Swap(i, j int) {
	q[i], q[j] = q[j], q[i]
	q[i].index, q[j].index = i, j
}
func (q *testQueue) Push(v any) {
	c := v.(*testCandidate)
	c.index = len(*q)
	*q = append(*q, c)
}
func (q *testQueue) Pop() any {
	i := len(*q) - 1
	c := (*q)[i]
	c.index = -1
	*q = (*q)[:i]
	return c
}
