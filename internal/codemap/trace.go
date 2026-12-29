package codemap

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
)

// ErrPathNotMapped means the exact starting path or target is absent from
// this baseline. Lookup can discover candidates for a new request.
var ErrPathNotMapped = errors.New("codemap: path is not in this baseline")

const maxTraceDepth = 6

// TraceQuery follows either callers (default) or dependencies for one to
// six hops. Zero depth selects three. Paths are exact and case-sensitive.
type TraceQuery struct {
	From      string `json:"from"`
	Target    string `json:"target"`
	Direction string `json:"direction"`
	Depth     int    `json:"depth"`
}

// TraceNode gives the shortest distance from From and the node's full
// baseline degrees, including links outside this neighborhood.
type TraceNode struct {
	Path     string `json:"path"`
	Depth    int    `json:"depth"`
	Incoming int    `json:"incoming"`
	Outgoing int    `json:"outgoing"`
}

// TraceResult totals count all nodes reached within Depth (including From)
// and every directed link between them, before display sampling. Route is
// ordered from From to Target. Every Link retains its source-to-dependency
// orientation, so a caller walk follows each link from To back to From.
type TraceResult struct {
	Base         string      `json:"base"`
	From         string      `json:"from"`
	Target       string      `json:"target"`
	Direction    string      `json:"direction"`
	Depth        int         `json:"depth"`
	Nodes        []TraceNode `json:"nodes"`
	Links        []Link      `json:"links"`
	Route        []Link      `json:"route"`
	Reached      bool        `json:"reached"`
	TotalNodes   int         `json:"totalNodes"`
	TotalLinks   int         `json:"totalLinks"`
	Partial      bool        `json:"partial"`
	Truncated    bool        `json:"truncated"`
	DepthLimited bool        `json:"depthLimited"`
}

// Trace consults the same authorized installation, repository and exact
// baseline as Lookup. It never opens a checkout, reads source or applies a
// PR overlay. A missing route says only that the requested search did not
// reach the target within the recorded edges and selected depth.
func Trace(ctx context.Context, req Request, q TraceQuery) (TraceResult, error) {
	if err := ctx.Err(); err != nil {
		return TraceResult{}, err
	}
	if q.Depth == 0 {
		q.Depth = 3
	}
	if q.Direction == "" {
		q.Direction = "callers"
	}
	if q.Depth < 1 || q.Depth > maxTraceDepth || q.Direction != "callers" && q.Direction != "dependencies" ||
		!safePath(q.From) || strings.TrimSpace(q.From) == "" ||
		q.Target != "" && (!safePath(q.Target) || strings.TrimSpace(q.Target) == "") {
		return TraceResult{}, ErrInvalidQuery
	}
	if !isOID(req.Base) {
		return TraceResult{}, ErrNoMap
	}
	store, err := openCache(req, "")
	if errors.Is(err, os.ErrNotExist) {
		return TraceResult{}, ErrNoMap
	}
	if err != nil {
		return TraceResult{}, err
	}
	defer store.Close()
	base, err := store.load(true)
	if err != nil {
		return TraceResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return TraceResult{}, err
	}
	if base == nil || !strings.EqualFold(base.Base, req.Base) {
		return TraceResult{}, ErrNoMap
	}
	return traceGraph(ctx, base.Base, base.resolved, q)
}

type traceVertex struct {
	TraceNode
	first, parent, via int
	shown              bool
}

// Each stored edge appears in one adjacency list. Keep its original link
// index so the reverse walk never changes the direction or the link kind.
type traceArc struct{ dest, next int }

func traceGraph(ctx context.Context, base string, g graph, q TraceQuery) (TraceResult, error) {
	start, ok := slices.BinarySearch(g.paths, q.From)
	if !ok {
		return TraceResult{}, ErrPathNotMapped
	}
	target := -1
	if q.Target != "" {
		if target, ok = slices.BinarySearch(g.paths, q.Target); !ok {
			return TraceResult{}, ErrPathNotMapped
		}
	}
	index := make(map[string]int, len(g.paths))
	nodes := make([]traceVertex, len(g.paths))
	for i, path := range g.paths {
		index[path] = i
		nodes[i] = traceVertex{TraceNode: TraceNode{Path: path, Depth: -1}, first: -1, via: -1}
	}
	arcs := make([]traceArc, len(g.links))
	// The resolver emits unique (from, to) pairs in ascending order.
	// Prepending in reverse order preserves that tie-break in either walk.
	for i := len(g.links) - 1; i >= 0; i-- {
		if i%512 == 0 && ctx.Err() != nil {
			return TraceResult{}, ctx.Err()
		}
		l := g.links[i]
		if i > 0 {
			prev := g.links[i-1]
			if prev.From > l.From || prev.From == l.From && prev.To >= l.To {
				return TraceResult{}, ErrNoMap
			}
		}
		from, to := index[l.From], index[l.To]
		nodes[from].Outgoing++
		nodes[to].Incoming++
		if q.Direction == "callers" {
			from, to = to, from
		}
		arcs[i] = traceArc{dest: to, next: nodes[from].first}
		nodes[from].first = i
	}
	out := TraceResult{
		Base: base, From: q.From, Target: q.Target, Direction: q.Direction, Depth: q.Depth,
		Partial: g.partial, Route: []Link{}, Links: []Link{},
	}
	// Breadth first visits each vertex once. Finish the entire requested
	// radius even if the target or display limit is reached early.
	queue := make([]int, 1, len(nodes))
	queue[0], nodes[start].Depth = start, 0
	for i := 0; i < len(queue); i++ {
		if err := ctx.Err(); err != nil {
			return TraceResult{}, err
		}
		v := &nodes[queue[i]]
		for j := v.first; j >= 0; j = arcs[j].next {
			next := &nodes[arcs[j].dest]
			if next.Depth >= 0 {
				continue
			}
			if v.Depth == q.Depth {
				out.DepthLimited = true
				continue
			}
			next.Depth, next.parent, next.via = v.Depth+1, queue[i], j
			queue = append(queue, arcs[j].dest)
		}
	}
	out.TotalNodes = len(queue)
	// Reserve the shortest path before taking the nearest remaining files.
	// Both the route and the breadth-first prefix include all their parents.
	nodes[start].shown = true
	left := maxPaths - 1
	if target >= 0 && nodes[target].Depth >= 0 {
		out.Reached = true
		for v := target; v != start; v = nodes[v].parent {
			nodes[v].shown = true
			left--
			out.Route = append(out.Route, g.links[nodes[v].via])
		}
		slices.Reverse(out.Route)
	}
	out.Nodes = make([]TraceNode, 0, min(maxPaths, len(queue)))
	for _, id := range queue {
		v := &nodes[id]
		if !v.shown && left > 0 {
			v.shown = true
			left--
		}
		if v.shown {
			out.Nodes = append(out.Nodes, v.TraceNode)
			if id != start {
				out.Links = append(out.Links, g.links[v.via])
			}
		}
	}
	// The tree above guarantees a connected display. Include additional
	// links (cycles, cross-links) when room remains. Count even hidden edges.
	for _, id := range queue {
		if err := ctx.Err(); err != nil {
			return TraceResult{}, err
		}
		v := &nodes[id]
		for j := v.first; j >= 0; j = arcs[j].next {
			next := &nodes[arcs[j].dest]
			if next.Depth < 0 {
				continue
			}
			out.TotalLinks++
			if v.shown && next.shown && j != next.via && len(out.Links) < maxLinks {
				out.Links = append(out.Links, g.links[j])
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return TraceResult{}, err
	}
	out.Truncated = out.Partial || out.DepthLimited || len(out.Nodes) < out.TotalNodes || len(out.Links) < out.TotalLinks
	return out, nil
}
