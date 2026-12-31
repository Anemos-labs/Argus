package codemap

import (
	"cmp"
	"context"
	"slices"
	"time"
)

// TestCaller takes one step towards a nearest test, even through cycles.
// Callers and distances must belong to the same scan.
func (f ScanFile) TestCaller(files []ScanFile) int {
	if f.Test || f.TestDistance <= 0 {
		return -1
	}
	for _, i := range f.Callers {
		if i < 0 || i >= len(files) {
			continue
		}
		caller := files[i]
		if caller.Test == (f.TestDistance == 1) && caller.TestDistance == f.TestDistance-1 {
			return i
		}
	}
	return -1
}

// TestLinkChanges keeps one step per prior dependency. Even if removing
// one test affects thousands of files, the evidence stays linear.
type TestLinkChanges struct {
	Lost, Gained []string
	EarlierSteps map[string]string
	base         string
	partial      bool
	old          map[string]*ScanFile
	moves        map[string]string
}

// CompareTestLinks only compares files with the same role in both scans.
// Any surviving path at HEAD counts, even a longer or completely new one.
func (r *Revisions) CompareTestLinks() TestLinkChanges {
	c := TestLinkChanges{base: r.Before.Base, partial: r.Before.Partial || r.After.Partial,
		old: make(map[string]*ScanFile, len(r.Before.Files)), moves: r.Moves, EarlierSteps: map[string]string{}}
	for i := range r.Before.Files {
		f := &r.Before.Files[i]
		c.old[f.Path] = f
	}
	for _, f := range r.After.Files {
		old, ok := c.old[cmp.Or(r.Moves[f.Path], f.Path)]
		if !ok || old.Test || f.Test {
			continue
		}
		if old.TestDistance == 0 && f.TestDistance > 0 {
			c.Gained = append(c.Gained, f.Path)
		}
		if old.TestDistance == 0 || f.TestDistance > 0 {
			continue
		}
		c.Lost = append(c.Lost, f.Path)
		for !old.Test && c.EarlierSteps[old.Path] == "" {
			i := old.TestCaller(r.Before.Files)
			if i < 0 {
				break
			}
			next := &r.Before.Files[i]
			c.EarlierSteps[old.Path] = next.Path
			old = next
		}
	}
	return c
}

// LostTestLinks is an advisory for a PR or a local change. It never
// measures execution or alters the review's coverage and merge decision.
type LostTestLinks struct {
	Base     string            `json:"base,omitempty"`
	Files    int               `json:"files"`
	Outside  int               `json:"outside"`
	Examples []EarlierTestPath `json:"examples,omitempty"`
}

// Path is current. Every entry in Route belongs to Base, even after a move.
type EarlierTestPath struct {
	Path    string   `json:"path"`
	Route   []string `json:"route"`
	Outside bool     `json:"outside,omitempty"`
}

const (
	maxTestLinkExamples = 6
	maxEarlierTestSteps = 6
)

// Summary prefers short paths into unchanged files and shows different
// tests before repeating one. Keep old packaging-only links out of the
// advisory. The full local scan still includes those links for navigation.
func (c TestLinkChanges) Summary(edited map[string]bool) *LostTestLinks {
	if c.partial || len(c.Lost) == 0 {
		return nil
	}
	loss := &LostTestLinks{Base: c.base}
	var examples []EarlierTestPath
	for _, p := range c.Lost {
		old := c.old[cmp.Or(c.moves[p], p)]
		if old == nil || old.TestViaEmbed {
			continue
		}
		loss.Files++
		outside := !edited[p]
		if outside {
			loss.Outside++
		}
		if old.TestDistance > maxEarlierTestSteps {
			continue
		}
		route := make([]string, old.TestDistance+1)
		for i := len(route) - 1; i >= 0 && old != nil; i-- {
			route[i] = old.Path
			if i > 0 {
				old = c.old[c.EarlierSteps[old.Path]]
			}
		}
		if old != nil && old.Test {
			examples = append(examples, EarlierTestPath{Path: p, Route: route, Outside: outside})
		}
	}
	if loss.Files == 0 {
		return nil
	}
	slices.SortFunc(examples, func(a, b EarlierTestPath) int {
		if a.Outside != b.Outside {
			if a.Outside {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(len(a.Route), len(b.Route)), cmp.Compare(a.Path, b.Path))
	})
	seen := map[string]bool{}
	var repeat []EarlierTestPath
	for _, e := range examples {
		test := e.Route[0]
		if seen[test] {
			if len(repeat) < maxTestLinkExamples {
				repeat = append(repeat, e)
			}
			continue
		}
		seen[test] = true
		loss.Examples = append(loss.Examples, e)
		if len(loss.Examples) == maxTestLinkExamples {
			break
		}
	}
	room := maxTestLinkExamples - len(loss.Examples)
	loss.Examples = append(loss.Examples, repeat[:min(room, len(repeat))]...)
	return loss
}

// Reuse the mapped snapshots on a normal PR. A newer target branch may
// include unrelated tests. In that case resolve the actual fork in memory
// without replacing the project's saved graph or extending the deadline.
func (g git) lostTests(ctx context.Context, req Request, base, head *snapshot, delta tree) *LostTestLinks {
	if len(delta.files) == 0 || head.Skipped != 0 || head.resolved.partial {
		return nil
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 5*time.Second {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if req.MergeBase != "" && req.MergeBase != base.Base {
		fork, err := g.revisionSnapshot(ctx, req.MergeBase, base)
		if err != nil {
			return nil
		}
		base = fork
	}
	if base.Skipped != 0 || base.resolved.partial {
		return nil
	}
	selection := scanSelection{req.ExcludePattern, make(map[string]bool, len(base.Files))}
	before, err := scanGraph(ctx, base, selection, true)
	if err != nil || before.Partial || before.Tests == 0 {
		return nil
	}
	after, err := scanGraph(ctx, head, selection, true)
	if err != nil || after.Partial {
		return nil
	}
	maps := Revisions{Before: before, After: after, Moves: exactMoves(base, head, before.Files, after.Files)}
	edited := make(map[string]bool, len(delta.files))
	for _, e := range delta.files {
		edited[e.path] = true
	}
	loss := maps.CompareTestLinks().Summary(edited)
	if ctx.Err() != nil {
		return nil
	}
	return loss
}
