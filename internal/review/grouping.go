package review

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// A piece already passed the content checks. Only the order and grouping
// can change here. Keep its patch, anchors and evidence restrictions intact.
type reviewPiece struct {
	diff      changes.Diff
	index     int
	bytes     int // includes the newline between pieces
	pathCost  int
	priority  int
	group     *reviewGroup
	neighbors []*reviewPiece
}

type reviewGroup struct {
	items           []*reviewPiece
	bytes, pathCost int
	trimmed         bool
}

func (g *reviewGroup) add(item *reviewPiece) {
	g.items = append(g.items, item)
	g.bytes += item.bytes
	g.pathCost += item.pathCost
	g.trimmed = g.trimmed || item.diff.OmitExcerpts
}

func (g *reviewGroup) fits(item, replace *reviewPiece, pathBudget int) bool {
	size, cost := g.bytes+item.bytes, g.pathCost+item.pathCost
	if replace != nil {
		size -= replace.bytes
		cost -= replace.pathCost
	}
	// There is no separator before the first piece.
	return size <= maxEvidenceDiff+1 && cost <= pathBudget
}

type packing int

const (
	inOrder packing = iota
	byAccess
	byContext
)

// Keep the original source, test and documentation order. Pieces of one
// file arrive consecutively and must never share an assignment. Separate
// screened pieces so one file cannot disable context on unrelated edits.
func packPieces(items []reviewPiece, pathBudget int, mode packing) []*reviewGroup {
	var groups []*reviewGroup
	var pending [3]*reviewGroup
	for i := range items {
		item := &items[i]
		lane := 0
		if mode != inOrder && item.diff.OmitExcerpts {
			lane = 1
			if mode == byAccess && !otherFilesOnly(item.diff) {
				lane = 2
			}
		}
		g := pending[lane]
		if g == nil || !g.fits(item, nil, pathBudget) ||
			g.items[len(g.items)-1].diff.Files[0].Path == item.diff.Files[0].Path {
			g = &reviewGroup{}
			groups = append(groups, g)
			pending[lane] = g
		}
		g.add(item)
	}
	return groups
}

func groupPasses(parts [3][]changes.Diff, pathBudget, passLimit int, links []codemap.Link) []changes.Diff {
	var items []reviewPiece
	trimmed := false
	for priority, files := range parts {
		for _, d := range files {
			item := reviewPiece{diff: d, index: len(items), priority: priority, bytes: len(d.Context) + 1}
			if pathBudget > 0 {
				name, _ := json.Marshal(d.Files[0].Path)
				item.pathCost = len(name) + 1
			}
			items = append(items, item)
			trimmed = trimmed || d.OmitExcerpts
		}
	}
	groups := packPieces(items, pathBudget, inOrder)
	// A manual pass ceiling is a hard limit. Never displace work that
	// would have fit in the approved prefix. For a full review, allow at
	// most one extra pass to protect context, regardless of file count.
	unlimited := passLimit <= 0
	if unlimited || len(groups) <= passLimit {
		if trimmed {
			// Keep unknown tails separate from isolated rows whenever
			// this fits the same cap. Callers remain useful for the latter.
			fits := func(p []*reviewGroup) bool { return len(p) <= len(groups)+1 && (unlimited || len(p) <= passLimit) }
			isolated := packPieces(items, pathBudget, byAccess)
			if !fits(isolated) {
				isolated = packPieces(items, pathBudget, byContext)
			}
			if fits(isolated) {
				groups = isolated
			} else if unlimited || len(groups) < passLimit {
				groups = splitMixedGroup(groups)
			}
		}
		if len(groups) > 1 && len(links) > 0 {
			keepLinkedEditsTogether(items, groups, pathBudget, links)
		}
	}
	var passes []changes.Diff
	for _, group := range groups {
		slices.SortFunc(group.items, func(a, b *reviewPiece) int { return cmp.Compare(a.index, b.index) })
		pieces := make([]changes.Diff, len(group.items))
		for i, item := range group.items {
			pieces[i] = item.diff
		}
		d := changes.JoinPieces(pieces)
		if pathBudget > 0 && len(pieces) > 1 {
			// Only parallel assignments can be split for a targeted retry.
			d.Pieces = pieces
		}
		passes = append(passes, d)
	}
	return passes
}

// When full separation is too expensive, spend the one available pass
// on the group that recovers optional context for the most files.
func splitMixedGroup(groups []*reviewGroup) []*reviewGroup {
	index, best := -1, 0
	for i, g := range groups {
		if !g.trimmed {
			continue
		}
		ordinary := 0
		for _, p := range g.items {
			if !p.diff.OmitExcerpts {
				ordinary++
			}
		}
		if ordinary > best {
			index, best = i, ordinary
		}
	}
	if index == -1 {
		return groups
	}
	a, b := &reviewGroup{}, &reviewGroup{}
	items := groups[index].items
	for _, p := range items {
		if p.diff.OmitExcerpts == items[0].diff.OmitExcerpts {
			a.add(p)
		} else {
			b.add(p)
		}
	}
	return slices.Replace(groups, index, index+1, a, b)
}

// Only directly linked, singly assigned edits participate. Keep multiple
// sections of large files, missing files, submodules and trimmed groups
// exactly where screening and the byte budgets placed them.
func keepLinkedEditsTogether(items []reviewPiece, groups []*reviewGroup, pathBudget int, links []codemap.Link) {
	unique := make(map[string]*reviewPiece, len(items))
	for i := range items {
		item := &items[i]
		f := item.diff.Files[0]
		if _, exists := unique[f.Path]; exists || f.Deleted || f.Gitlink {
			unique[f.Path] = nil
		} else {
			unique[f.Path] = item
		}
	}
	for _, group := range groups {
		if group.trimmed {
			continue
		}
		for _, item := range group.items {
			if unique[item.diff.Files[0].Path] != nil {
				item.group = group
			}
		}
	}
	type link struct{ a, b *reviewPiece }
	seen := make(map[link]bool)
	for _, l := range links {
		a, b := unique[l.From], unique[l.To]
		if a == nil || b == nil || a == b || a.group == nil || b.group == nil || seen[link{a, b}] {
			continue
		}
		seen[link{a, b}] = true
		a.neighbors = append(a.neighbors, b)
		b.neighbors = append(b.neighbors, a)
		if len(seen) == codemap.MaxEditLinks {
			break
		}
	}

	for i := range items {
		item := &items[i]
		slices.SortFunc(item.neighbors, func(a, b *reviewPiece) int { return cmp.Compare(a.index, b.index) })
	}
	// A move can free space for an earlier pair. Reconsider them in
	// reverse order. Count both ends of each swap before accepting it.
	for round := 0; round < 3; round++ {
		changed := false
		for i := range items {
			if round%2 == 1 {
				i = len(items) - 1 - i
			}
			item := &items[i]
			for _, other := range item.neighbors {
				if item.index < other.index && item.group != other.group &&
					(other.join(item, pathBudget) || item.join(other, pathBudget)) {
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
}

// Count newly shared edges minus edges that would become cross-group.
// An edge between two swapped pieces stays cross-group.
func (p *reviewPiece) gain(target *reviewGroup, exchange *reviewPiece) int {
	change := 0
	for _, peer := range p.neighbors {
		if peer == exchange {
			continue
		}
		switch peer.group {
		case p.group:
			change--
		case target:
			change++
		}
	}
	return change
}

func (g *reviewGroup) remove(p *reviewPiece) {
	i := slices.Index(g.items, p)
	g.items = slices.Delete(g.items, i, i+1)
	g.bytes -= p.bytes
	g.pathCost -= p.pathCost
}

func (p *reviewPiece) join(anchor *reviewPiece, pathBudget int) bool {
	from, to := p.group, anchor.group
	best := 0
	var swap *reviewPiece
	// A test may move up beside the code it exercises. Don't demote
	// application logic into a later test or documentation pass.
	if len(from.items) > 1 && p.priority >= anchor.priority && to.fits(p, nil, pathBudget) {
		best = max(0, p.gain(to, nil))
	}
	for _, q := range to.items {
		if q.group == nil || q == anchor || q.priority != p.priority ||
			!to.fits(p, q, pathBudget) || !from.fits(q, p, pathBudget) {
			continue
		}
		if gain := p.gain(to, q) + q.gain(from, p); gain > best {
			best, swap = gain, q
		}
	}
	if best == 0 {
		return false
	}
	from.remove(p)
	if swap != nil {
		to.remove(swap)
		from.add(swap)
		swap.group = from
	}
	to.add(p)
	p.group = to
	return true
}
