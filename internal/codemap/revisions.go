package codemap

import (
	"cmp"
	"context"
	"errors"
	"path"
	"slices"
	"strings"
)

// Revisions contains two independent, in-memory scans. Neither revision may
// inherit a path through an overlay or replace the service's trusted map.
type Revisions struct {
	Before, After ScanReport
	LostImports   []LostImport
	ImportLimit   bool
}

// LostImport identifies a local script import still present in the same
// caller that previously resolved to Target and has no current static match.
type LostImport struct {
	Caller string `json:"caller"`
	Target string `json:"target"`
}

// ScanRevisions shares parsed facts only for identical objects and parser
// kinds. Rebind all links, including unchanged importers, against each tree.
func ScanRevisions(ctx context.Context, dir, base, head string) (Revisions, error) {
	if err := ctx.Err(); err != nil {
		return Revisions{}, err
	}
	if !isOID(base) || !isOID(head) || len(head) != len(base) {
		return Revisions{}, errors.New("codemap: expected full commit IDs")
	}
	g, err := openGit(dir)
	if err != nil {
		return Revisions{}, err
	}
	if err := g.commits(ctx, []string{base, head}); err != nil {
		return Revisions{}, err
	}
	old, first, err := g.localScan(ctx, base, nil)
	if err != nil {
		return Revisions{}, err
	}
	if base == head {
		return Revisions{Before: first, After: first}, nil
	}
	now, second, err := g.localScan(ctx, head, old)
	if err != nil {
		return Revisions{}, err
	}
	out := Revisions{Before: first, After: second}
	out.lostImports(ctx, old, now)
	return out, ctx.Err()
}

func (g git) localScan(ctx context.Context, rev string, old *snapshot) (*snapshot, ScanReport, error) {
	tree, err := g.tree(ctx, rev, "")
	if err != nil {
		return nil, ScanReport{}, err
	}
	index, err := g.index(ctx, tree, old, nil)
	if err != nil {
		return nil, ScanReport{}, err
	}
	graph, err := resolve(ctx, index.files)
	if err != nil {
		return nil, ScanReport{}, err
	}
	snap := &snapshot{Base: rev, Files: index.files, Skipped: index.skipped, resolved: graph}
	report, err := scanSnapshot(ctx, snap, nil)
	return snap, report, err
}

func (r *Revisions) lostImports(ctx context.Context, base, head *snapshot) {
	before := resolver{files: base.Files}
	after := resolver{files: head.Files}
	visible := make(map[string]bool, len(r.Before.Files))
	for _, src := range r.Before.Files {
		visible[src.Path] = true
	}
	for _, src := range r.After.Files {
		if ctx.Err() != nil {
			return
		}
		name := src.Path
		a, b := base.Files[name], head.Files[name]
		if !visible[name] || a == nil || b == nil || a.Partial || b.Partial || len(a.Imports) == 0 ||
			(parserKind(name) != "JavaScript" && parserKind(name) != "TypeScript") {
			continue
		}
		previous := make(map[string]bool, len(a.Imports))
		for _, imp := range a.Imports {
			previous[imp.Path] = true
		}
		seen := map[string]bool{}
		for _, imp := range b.Imports {
			spec := imp.Path
			if !previous[spec] || !(strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")) {
				continue
			}
			candidate := path.Join(path.Dir(name), spec)
			old := before.scriptTarget(candidate)
			next := after.scriptTarget(candidate)
			if before.partial || after.partial {
				r.ImportLimit = true
				return
			}
			if old == "" || next != "" || !visible[old] || seen[old] {
				continue
			}
			seen[old] = true
			r.LostImports = append(r.LostImports, LostImport{Caller: name, Target: old})
		}
	}
	slices.SortFunc(r.LostImports, func(a, b LostImport) int {
		return cmp.Or(strings.Compare(a.Caller, b.Caller), strings.Compare(a.Target, b.Target))
	})
}
