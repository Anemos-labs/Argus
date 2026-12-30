package codemap

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
)

// ChangePatterns is a small, deterministic set of navigation suggestions.
// Never mix these with static links, test distance, review coverage or gates.
type ChangePatterns struct {
	Compared int          `json:"compared"`
	Broad    int          `json:"broad"`
	Often    []EditedPath `json:"often,omitempty"`
	Together []EditedPair `json:"together,omitempty"`
	Limited  bool         `json:"limited,omitempty"`
}

type EditedPath struct {
	Path  string `json:"path"`
	Edits int    `json:"edits"`
	Test  bool   `json:"test,omitempty"`
}

type EditedPair struct {
	File   EditedPath `json:"file"`
	Other  EditedPath `json:"other"`
	Shared int        `json:"shared"`
}

// Consider a neighbor only when it changed in at least half the file's
// edits. Discount ubiquitous files by requiring the reverse relation to
// hold at least one time in four, even for the smaller file.
func (p EditedPair) relevant() bool {
	return p.Shared >= minShared && p.Shared*2 >= p.File.Edits && p.Shared*4 >= p.Other.Edits
}

func rankPairs(a, b EditedPair) int {
	// Stronger support first, then the fraction of edits in common.
	return cmp.Or(cmp.Compare(b.Shared, a.Shared),
		cmp.Compare(a.File.Edits+a.Other.Edits, b.File.Edits+b.Other.Edits),
		cmp.Compare(a.File.Edits, b.File.Edits),
		strings.Compare(a.File.Path, b.File.Path),
		strings.Compare(a.Other.Path, b.Other.Path))
}

// With a focus, only suggest unchanged neighbors for those paths. For a
// whole scan show each pair once, preferring the source-to-test direction.
func (w *changeWindow) selectPatterns(paths []string, eligible func(string) (test, ok bool), focus, edited map[string]bool) *ChangePatterns {
	if !w.valid(len(paths)) {
		return nil
	}
	out := &ChangePatterns{Compared: w.Compared, Broad: w.Broad}
	visible := make(map[int]EditedPath)
	for i, n := range w.Edits {
		if n < minShared {
			continue
		}
		p := paths[i]
		test, ok := eligible(p)
		if !ok {
			continue
		}
		row := EditedPath{Path: p, Edits: n, Test: test}
		visible[i] = row
		if focus == nil || focus[p] {
			out.Often = append(out.Often, row)
		}
	}
	slices.SortFunc(out.Often, func(a, b EditedPath) int {
		return cmp.Or(cmp.Compare(b.Edits, a.Edits), strings.Compare(a.Path, b.Path))
	})
	var candidates []EditedPair
	for _, pair := range w.Pairs {
		a, b := visible[pair[0]], visible[pair[1]]
		if a.Path == "" || b.Path == "" {
			continue
		}
		if focus != nil {
			if !focus[a.Path] {
				a, b = b, a
			}
			if !focus[a.Path] || edited[b.Path] || focus[b.Path] {
				continue
			}
		} else if a.Test && !b.Test || a.Test == b.Test && a.Edits > b.Edits {
			a, b = b, a
		}
		p := EditedPair{File: a, Other: b, Shared: pair[2]}
		if !p.relevant() {
			continue
		}
		candidates = append(candidates, p)
	}
	slices.SortFunc(candidates, rankPairs)
	limit := 24
	if focus != nil {
		limit = 8
	}
	if len(out.Often) > limit {
		out.Often = out.Often[:limit]
		out.Limited = true
	}
	byFile := map[string]int{}
	seen := map[string]bool{}
	for _, p := range candidates {
		if len(out.Together) == limit || focus != nil && (byFile[p.File.Path] >= 3 || seen[p.Other.Path]) {
			out.Limited = true
			continue
		}
		byFile[p.File.Path]++
		seen[p.Other.Path] = true
		out.Together = append(out.Together, p)
	}
	return out
}

// Keep edit counts on every eligible scan row, including paths beyond the
// navigation sample. Only the scan gets this metadata. The review context
// retains its smaller, independently selected set of suggestions.
func (w *changeWindow) scanPatterns(paths []string, index map[string]int, files []ScanFile) *ChangePatterns {
	p := w.selectPatterns(paths, func(path string) (bool, bool) {
		i, ok := index[path]
		return ok && files[i].Test, ok
	}, nil, nil)
	// selectPatterns first validates the entire window and its dimensions.
	if p != nil {
		for i, n := range w.Edits {
			if j, ok := index[paths[i]]; ok && n >= minShared {
				files[j].RecentEdits = n
			}
		}
	}
	return p
}

// LocalPatterns works in the CLI's private Git directory. Restrict names
// to visible sources in both scans so a new file cannot inherit the history
// of a removed namesake. Use a real commit, never an index snapshot. For
// whole scans (nil focus) populate RecentEdits on the current scan rows.
func LocalPatterns(ctx context.Context, dir, base string, list []byte, revisions Revisions, focus, edited map[string]bool) *ChangePatterns {
	if base == "" || ctx.Err() != nil {
		return nil
	}
	g, err := openGit(dir)
	if err != nil {
		return nil
	}
	current := make(map[string]int, len(revisions.After.Files))
	for i, f := range revisions.After.Files {
		current[f.Path] = i
	}
	var paths []string
	for _, f := range revisions.Before.Files {
		if _, ok := current[f.Path]; ok {
			paths = append(paths, f.Path)
		}
	}
	w := g.recentCommits(ctx, base, list, paths)
	if focus == nil {
		return w.scanPatterns(paths, current, revisions.After.Files)
	}
	return w.selectPatterns(paths, func(p string) (bool, bool) {
		i, ok := current[p]
		return ok && revisions.After.Files[i].Test, ok
	}, focus, edited)
}

// The cache always belongs to the trusted baseline. PR edits cannot
// introduce history or change its rankings. Filter fixture paths at use
// time, before ranking, even when a saved policy changed since indexing.
func (s *snapshot) patterns(focus, edited map[string]bool, exclude func(string) bool) *ChangePatterns {
	return s.Recent.selectPatterns(s.resolved.paths, func(p string) (bool, bool) {
		f := s.Files[p]
		if f == nil || language(p) == "" || parserKind(p) != language(p) || !briefing.SourceCandidate(p) || exclude != nil && exclude(p) {
			return false, false
		}
		return candidateTest(p, f), true
	}, focus, edited)
}
