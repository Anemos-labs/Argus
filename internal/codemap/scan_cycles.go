package codemap

import (
	"cmp"
	"context"
	"slices"
)

// Tarjan's algorithm partitions the import graph in one pass. Traversal
// depth is bounded by maxFiles. Enumerating every simple cycle in a group
// could take exponential time, so show a single verifiable route per group.
func scanCycles(ctx context.Context, links [][]int) []ScanCycle {
	var stack []int
	next := 0
	nodes := make([]struct {
		order, low int
		active     bool
	}, len(links))
	result := []ScanCycle{}
	member := make([]bool, len(links))
	parent := make([]int, len(links))
	var visit func(int)
	visit = func(i int) {
		next++
		node := &nodes[i]
		node.order, node.low, node.active = next, next, true
		stack = append(stack, i)
		for _, j := range links[i] {
			if ctx.Err() != nil {
				return
			}
			other := &nodes[j]
			if other.order == 0 {
				visit(j)
				node.low = min(node.low, other.low)
			} else if other.active {
				node.low = min(node.low, other.order)
			}
		}
		if node.low != node.order || ctx.Err() != nil {
			return
		}
		start := len(stack)
		for {
			start--
			j := stack[start]
			nodes[j].active = false
			if j == i {
				break
			}
		}
		if len(stack)-start > 1 {
			group := slices.Clone(stack[start:])
			slices.Sort(group)
			route := importRoute(links, group, member, parent)
			result = append(result, ScanCycle{Members: group, Route: route})
		}
		stack = stack[:start]
	}
	for i := range links {
		if ctx.Err() != nil {
			return nil
		}
		if nodes[i].order == 0 {
			visit(i)
		}
	}
	slices.SortFunc(result, func(a, b ScanCycle) int {
		return cmp.Or(cmp.Compare(len(b.Members), len(a.Members)), cmp.Compare(a.Members[0], b.Members[0]))
	})
	return result
}

// The groups are disjoint. Reuse scratch space, touching only this group's
// members and their outgoing edges, even with thousands of small cycles.
func importRoute(links [][]int, group []int, member []bool, parent []int) []int {
	for _, i := range group {
		member[i], parent[i] = true, -1
	}
	defer func() {
		for _, i := range group {
			member[i] = false
		}
	}()
	start := group[0]
	queue := []int{start}
	for i := 0; i < len(queue); i++ {
		from := queue[i]
		for _, to := range links[from] {
			if !member[to] {
				continue
			}
			if to == start {
				route := []int{start}
				for j := from; j != -1; j = parent[j] {
					route = append(route, j)
				}
				slices.Reverse(route)
				return route
			}
			if parent[to] == -1 {
				parent[to] = from
				queue = append(queue, to)
			}
		}
	}
	return nil
}
