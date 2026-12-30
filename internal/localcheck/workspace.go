package localcheck

import (
	"cmp"
	"context"
	"slices"

	"github.com/anemos-labs/argus/internal/changes"
)

// LocalTarget selects the last tree in a branch comparison or full scan.
// A zero value keeps those operations pinned to an existing commit.
type LocalTarget string

const (
	Index    LocalTarget = "staged"
	Worktree LocalTarget = "worktree"
)

// Workspace compares consecutive Git trees. Counts overlap when the same
// path changed in more than one step. Only the net diff goes to the review.
type Workspace struct {
	Target      LocalTarget     `json:"target"`
	Unavailable bool            `json:"unavailable,omitempty"`
	Committed   int             `json:"committed"`
	Staged      int             `json:"staged"`
	Unstaged    int             `json:"unstaged"`
	Split       int             `json:"split"`
	Restored    int             `json:"restored"`
	Omitted     int             `json:"omitted,omitempty"`
	Files       []WorkspaceFile `json:"files,omitempty"`
}

type WorkspaceFile struct {
	Path      string `json:"path"`
	Committed bool   `json:"committed,omitempty"`
	Staged    bool   `json:"staged,omitempty"`
	Unstaged  bool   `json:"unstaged,omitempty"`
	Restored  bool   `json:"restored,omitempty"`
}

func (f WorkspaceFile) priority() int {
	switch {
	case f.Staged && f.Unstaged:
		return 0
	case f.Restored:
		return 1
	case f.Unstaged:
		return 2
	case f.Staged:
		return 3
	default:
		return 4
	}
}

// Only compare the objects already captured for this selection. Re-reading
// status from the checkout could describe a different index or worktree.
func (s snapshot) workspace(ctx context.Context, req Request) *Workspace {
	target := req.Local
	if req.Scope == Tracked {
		target = Worktree
	}
	if target == "" {
		return nil
	}
	start := s.initial
	if req.Ref != "" {
		start = s.base
	}
	type pair struct{ from, to string }
	cache := make(map[pair][]string)
	unavailable := false
	paths := func(from, to string) []string {
		if unavailable || from == to {
			return nil
		}
		key := pair{from, to}
		if found, ok := cache[key]; ok {
			return found
		}
		found, err := changes.LocalPaths(ctx, s.private.dir, from, to)
		if err != nil {
			unavailable = true
			return nil
		}
		cache[key] = found
		return found
	}
	committed := paths(start, s.initial)
	staged := paths(s.initial, s.index)
	unstaged := paths(s.index, s.target)
	net := paths(start, s.target)
	if unavailable {
		return &Workspace{Target: target, Unavailable: true}
	}
	w := &Workspace{Target: target, Committed: len(committed), Staged: len(staged), Unstaged: len(unstaged)}
	files := make(map[string]*WorkspaceFile)
	file := func(name string) *WorkspaceFile {
		if files[name] == nil {
			files[name] = &WorkspaceFile{Path: name, Restored: true}
		}
		return files[name]
	}
	for _, name := range committed {
		file(name).Committed = true
	}
	for _, name := range staged {
		file(name).Staged = true
	}
	for _, name := range unstaged {
		file(name).Unstaged = true
	}
	for _, name := range net {
		file(name).Restored = false
	}
	for _, f := range files {
		if f.Staged && f.Unstaged {
			w.Split++
		}
		if f.Restored {
			w.Restored++
		}
		w.Files = append(w.Files, *f)
	}
	slices.SortFunc(w.Files, func(a, b WorkspaceFile) int {
		return cmp.Or(cmp.Compare(a.priority(), b.priority()), cmp.Compare(a.Path, b.Path))
	})
	const limit = 1000
	if len(w.Files) > limit {
		w.Omitted = len(w.Files) - limit
		w.Files = slices.Clone(w.Files[:limit])
	}
	return w
}
