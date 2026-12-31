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
	// Moves maps current paths to unique byte-identical former paths.
	Moves map[string]string
	// Keep the sorted resolver output in memory for selected local test
	// paths. Neither a full edge list nor the old revision is published.
	current []Link
}

// RouteKinds explains each step on a selected route in the current tree.
// Resolver output is sorted by source and then target. A missing step
// invalidates the explanation, including when only an older route exists.
func (r *Revisions) RouteKinds(paths []string) []string {
	if len(paths) < 2 {
		return nil
	}
	steps := make([]string, len(paths)-1)
	for i := range steps {
		want := Link{From: paths[i], To: paths[i+1]}
		j, ok := slices.BinarySearchFunc(r.current, want, func(a, b Link) int {
			return cmp.Or(strings.Compare(a.From, b.From), strings.Compare(a.To, b.To))
		})
		if !ok || !directLink(r.current[j]) {
			return nil
		}
		steps[i] = r.current[j].Kind
	}
	return steps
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
		return Revisions{Before: first, After: first, current: old.resolved.links}, nil
	}
	now, second, err := g.localScan(ctx, head, old)
	if err != nil {
		return Revisions{}, err
	}
	out := Revisions{Before: first, After: second, current: now.resolved.links}
	out.After.ReviewLinks = reviewLinks(head, now.resolved, now.Files, nil)
	out.Moves = exactMoves(old, now, first.Files, second.Files)
	out.lostImports(ctx, old, now)
	return out, ctx.Err()
}

// Pair only unambiguous additions and removals among visible files with
// the same parser and role. Never expose blob IDs, or guess when several
// identical copies move at once. Bindings are resolved before matching.
func exactMoves(old, now *snapshot, before, after []ScanFile) map[string]string {
	type identity struct {
		oid, parser string
		test        bool
	}
	unpaired := func(from, to *snapshot, files []ScanFile) map[identity]string {
		paths := make(map[identity]string)
		for _, f := range files {
			if to.Files[f.Path] != nil {
				continue
			}
			id := identity{from.Files[f.Path].OID, parserKind(f.Path), f.Test}
			if _, found := paths[id]; found {
				paths[id] = ""
			} else {
				paths[id] = f.Path
			}
		}
		return paths
	}
	removed := unpaired(old, now, before)
	if len(removed) == 0 {
		return nil
	}
	moves := make(map[string]string)
	for id, path := range unpaired(now, old, after) {
		if previous := removed[id]; previous != "" && path != "" {
			moves[path] = previous
		}
	}
	return moves
}

func (g git) revisionSnapshot(ctx context.Context, rev string, old *snapshot) (*snapshot, error) {
	tree, err := g.tree(ctx, rev, "")
	if err != nil {
		return nil, err
	}
	index, err := g.index(ctx, tree, old, nil)
	if err != nil {
		return nil, err
	}
	if index.unavailable {
		return nil, errObject
	}
	graph, err := resolve(ctx, index.files)
	if err != nil {
		return nil, err
	}
	return &snapshot{Base: rev, Files: index.files, Skipped: index.skipped, resolved: graph}, nil
}

func (g git) localScan(ctx context.Context, rev string, old *snapshot) (*snapshot, ScanReport, error) {
	snap, err := g.revisionSnapshot(ctx, rev, old)
	if err != nil {
		return nil, ScanReport{}, err
	}
	report, err := scanSnapshot(ctx, snap, nil)
	r := resolver{files: snap.Files}
	for i := range report.Files {
		f := &report.Files[i]
		f.SourceLines = snap.Files[f.Path].lines
		if path.Ext(f.Path) != ".go" {
			continue
		}
		mod := r.ancestor(f.Path, "go.mod")
		if mod != "" && snap.Files[mod].Name != "" {
			// Go profiles use the import path relative to the nearest module.
			dir, _ := path.Split(mod)
			f.GoFile = path.Join(snap.Files[mod].Name, strings.TrimPrefix(f.Path, dir))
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
