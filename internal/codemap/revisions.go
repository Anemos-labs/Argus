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

// LostImport identifies a local import or resource still present in the same
// caller that previously resolved to Target and has no current static match.
type LostImport struct {
	Caller string `json:"caller"`
	Target string `json:"target"`
	Asset  bool   `json:"asset,omitempty"`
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
	r := resolver{files: index.files}
	for i := range report.Files {
		f := &report.Files[i]
		f.SourceLines = index.files[f.Path].lines
		if path.Ext(f.Path) != ".go" {
			continue
		}
		mod := r.ancestor(f.Path, "go.mod")
		if mod != "" && index.files[mod].Name != "" {
			// Go profiles use the import path relative to the nearest module.
			dir, _ := path.Split(mod)
			f.GoFile = path.Join(index.files[mod].Name, strings.TrimPrefix(f.Path, dir))
		}
	}
	return snap, report, err
}

func localReferences(name string, f *file) []reference {
	switch parserKind(name) {
	case "Go":
		// Only a literal file has a single unambiguous target. A wildcard
		// or directory may still match files outside the source map.
		var paths []reference
		for _, spec := range f.Embeds {
			if !strings.ContainsAny(spec, "*?[") {
				paths = append(paths, reference{"./" + strings.TrimPrefix(spec, "all:"), exactAsset})
			}
		}
		return paths
	case "JavaScript", "TypeScript", "Vue", "Svelte", "CSS", "HTML":
		return f.Imports
	}
	return nil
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
		if !visible[name] || a == nil || b == nil || a.Partial || b.Partial {
			continue
		}
		oldRefs := localReferences(name, a)
		if len(oldRefs) == 0 {
			continue
		}
		previous := make(map[reference]bool, len(oldRefs))
		for _, imp := range oldRefs {
			previous[imp] = true
		}
		seen := map[string]bool{}
		for _, imp := range localReferences(name, b) {
			if !previous[imp] || !relativeImport(imp.Path) {
				continue
			}
			old := before.relativeTarget(name, imp)
			next := after.relativeTarget(name, imp)
			if before.partial || after.partial {
				r.ImportLimit = true
				return
			}
			if old == "" || next != "" || !visible[old] || seen[old] {
				continue
			}
			if parserKind(name) == "Go" {
				i, _ := slices.BinarySearch(head.resolved.paths, old+"/")
				if i < len(head.resolved.paths) && strings.HasPrefix(head.resolved.paths[i], old+"/") ||
					before.ancestor(old, "go.mod") != before.ancestor(name, "go.mod") {
					continue
				}
			}
			seen[old] = true
			r.LostImports = append(r.LostImports, LostImport{Caller: name, Target: old, Asset: imp.Name == exactAsset || webFile(old)})
		}
	}
	slices.SortFunc(r.LostImports, func(a, b LostImport) int {
		return cmp.Or(strings.Compare(a.Caller, b.Caller), strings.Compare(a.Target, b.Target))
	})
}
