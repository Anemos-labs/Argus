package codemap

import (
	"slices"
	"strings"
)

const (
	maxActivityPaths = 900
	maxActivityLinks = 2000
	maxActivityBytes = 512 << 10
)

type activityVertex struct {
	name                            string
	bytes                           int
	changed, selected               bool
	dependencies, callers, metadata []int
	next                            int
}

// Prefer source dependencies to callers, and both to common module files.
func (v *activityVertex) nextEdge() int {
	i := v.next
	v.next++
	if i < len(v.dependencies) {
		return v.dependencies[i]
	}
	i -= len(v.dependencies)
	if i < len(v.callers) {
		return v.callers[i]
	}
	i -= len(v.callers)
	if i < len(v.metadata) {
		return v.metadata[i]
	}
	return -1
}

// Size of one safe path in compact encoding/json, including the quotes and
// a comma. safePath excludes controls, backslashes and line separators.
func activityPathBytes(p string) int {
	n := len(p) + 3
	for i := range len(p) {
		switch p[i] {
		case '"':
			n++
		case '<', '>', '&':
			n += 5
		}
	}
	return n
}

// Select from the graph itself. A PR report also contains old links for
// deleted files, and its short prompt sample can omit entire components.
func completedActivity(r Report, g graph, changes []entry) Activity {
	out := Activity{Phase: "complete", Files: r.Files, Edges: r.Edges, Parsed: r.Parsed,
		Reused: r.Reused, HeadParsed: r.HeadParsed, NodesTotal: len(g.paths), LinksTotal: len(g.links),
		Paths: []string{}, Links: []Link{}, ChangedPaths: []string{}}
	vertices := make([]activityVertex, len(g.paths))
	byName := make(map[string]*activityVertex, len(g.paths))
	ranked := make([]*activityVertex, 0, len(g.paths))
	for i, p := range g.paths {
		if !safePath(p) || byName[p] != nil {
			continue
		}
		v := &vertices[i]
		v.name, v.bytes = p, activityPathBytes(p)
		byName[p] = v
		ranked = append(ranked, v)
	}
	for _, c := range changes {
		if v := byName[c.path]; v != nil {
			v.changed = true
		}
	}
	for i, l := range g.links {
		a, b := byName[l.From], byName[l.To]
		if a == nil || b == nil || a == b || !slices.Contains(linkKinds, l.Kind) {
			continue
		}
		if l.Kind == "module" || l.Kind == "config" {
			a.metadata = append(a.metadata, i)
			b.metadata = append(b.metadata, i)
		} else {
			a.dependencies = append(a.dependencies, i)
			b.callers = append(b.callers, i)
		}
	}

	// Reserve space for every field name and scalar. An edge is charged
	// for both encoded endpoints, the kind and its object punctuation.
	left := maxActivityBytes - 512
	used := make([]bool, len(g.links))
	keepLink := func(i, reserve int) bool {
		if used[i] || len(out.Links) >= maxActivityLinks {
			return false
		}
		l := g.links[i]
		n := byName[l.From].bytes + byName[l.To].bytes + len(l.Kind) + 24
		if n+reserve > left {
			return false
		}
		used[i] = true
		left -= n
		out.Links = append(out.Links, l)
		return true
	}
	var chosen, queue []*activityVertex
	pick := func(v *activityVertex, via int) bool {
		if v.selected || len(out.Paths) >= maxActivityPaths {
			return false
		}
		n := v.bytes
		if v.changed {
			n *= 2
		}
		if n > left || via >= 0 && !keepLink(via, n) {
			return false
		}
		left -= n
		v.selected = true
		chosen = append(chosen, v)
		queue = append(queue, v)
		out.Paths = append(out.Paths, v.name)
		if v.changed {
			out.ChangedPaths = append(out.ChangedPaths, v.name)
		}
		return true
	}
	// Select connected edits first. A large alphabetical block of isolated
	// fixtures or manifests should not crowd source relationships off screen.
	slices.SortFunc(ranked, func(a, b *activityVertex) int {
		if d := len(b.dependencies) + len(b.callers) - len(a.dependencies) - len(a.callers); d != 0 {
			return d
		}
		if d := len(b.metadata) - len(a.metadata); d != 0 {
			return d
		}
		return strings.Compare(a.name, b.name)
	})
	// Give each edited path a direct dependency before a high-fanout
	// neighbor can use the whole budget. Changes outside g include deletes.
	for _, v := range ranked {
		if !v.changed || !pick(v, -1) {
			continue
		}
		// An edited leaf can have only incoming edges. Include one caller
		// when there is no outgoing source dependency.
		for i := v.nextEdge(); i >= 0; i = v.nextEdge() {
			l := g.links[i]
			neighbor := byName[l.To]
			if neighbor == v {
				neighbor = byName[l.From]
			}
			if neighbor.selected || pick(neighbor, i) {
				break
			}
		}
	}
	// Expand one neighbor per turn. Each new vertex brings its connecting
	// edge, so the link budget can never strand an already selected branch.
	for len(out.Paths) < maxActivityPaths && (len(queue) > 0 || len(ranked) > 0) {
		if len(queue) == 0 {
			pick(ranked[0], -1)
			ranked = ranked[1:]
			continue
		}
		v := queue[0]
		queue = queue[1:]
		for i := v.nextEdge(); i >= 0; i = v.nextEdge() {
			l := g.links[i]
			neighbor := byName[l.To]
			if neighbor == v {
				neighbor = byName[l.From]
			}
			if pick(neighbor, i) {
				queue = append(queue, v)
				break
			}
		}
	}
	// Add cross-links after spanning the sample. Keep source relationships
	// ahead of configuration edges, even in a dense workspace.
	fill := func(ids []int) {
		for _, i := range ids {
			if len(out.Links) == maxActivityLinks {
				break
			}
			l := g.links[i]
			if byName[l.From].selected && byName[l.To].selected {
				keepLink(i, 0)
			}
		}
	}
	for _, v := range chosen {
		fill(v.dependencies)
		fill(v.callers)
	}
	for _, v := range chosen {
		fill(v.metadata)
	}
	return out
}
