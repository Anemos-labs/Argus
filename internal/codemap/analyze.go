// Package codemap supplies incremental, source-only navigation hints for PR
// reviewers. The only persisted revision is the trusted base commit.
package codemap

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

const (
	maxFiles         = 12_000
	maxSourceBytes   = 64 << 20
	maxMetadataBytes = 20 << 20
	maxFacts         = 500_000
)

// Request identifies an installation-scoped Git clone and its trusted baseline.
// Base and Head must be full commit IDs. Omit Head for a baseline-only scan.
// CacheDir is service-owned storage separate from all clones and agent mounts.
type Request struct {
	Dir, CacheDir    string
	Installation     int64
	RepositoryID     int64 // optional stable GitHub repository ID
	Repo             string
	Base, Head       string
	MergeBase        string // optional PR fork point, distinct from the trusted tip
	Rebuild          bool
	SupportingInputs bool              `json:"-"` // opt-in, in-memory offline replay hints
	RecentChanges    bool              `json:"-"` // count file changes using the verified PR base
	ExcludePattern   func(string) bool `json:"-"`
	SavedScan        *ScanFilter       `json:"-"` // service default branch only
	// Live review only. The callback receives an ephemeral index of the
	// requested head. Never use the PR overlay when the target has advanced.
	CaptureReviewLinks func(ReviewLinks) `json:"-"`
	// Progress is called synchronously during Analyze. Return promptly and
	// avoid re-entering cache operations from the callback.
	Progress func(Activity) `json:"-"`
}

// Report gives totals for the baseline and bounded samples for the UI and
// review. Edges point from source to dependency. In a PR, links include both
// pre-change and post-change relationships, including deleted and new paths.
type Report struct {
	Base          string          `json:"base"`
	Head          string          `json:"head,omitempty"`
	Files         int             `json:"files"`
	Edges         int             `json:"edges"`
	Parsed        int             `json:"parsed"`
	Reused        int             `json:"reused"`
	Skipped       int             `json:"skipped"`
	Languages     map[string]int  `json:"languages"`
	HeadParsed    int             `json:"head_parsed"`
	PRIndex       *IndexTotals    `json:"pr_index,omitempty"`
	Changed       int             `json:"changed"`
	Impacted      int             `json:"impacted"`
	Paths         []string        `json:"paths"`
	Links         []Link          `json:"links"`
	ChangedPaths  []string        `json:"changed_paths,omitempty"`
	TestPaths     []string        `json:"test_paths,omitempty"`
	Patterns      *ChangePatterns `json:"patterns,omitempty"`
	ImpactedPaths []string        `json:"impacted_paths,omitempty"`
	// CandidateLinks and UnresolvedImports describe the current graph.
	// Gaps count lost coverage anywhere in the base or PR inputs.
	CandidateLinks    int  `json:"candidate_links,omitempty"`
	UnresolvedImports int  `json:"unresolved_imports,omitempty"`
	ParseGaps         int  `json:"parse_gaps,omitempty"`
	ResolutionGap     bool `json:"resolution_gap,omitempty"`
	Partial           bool `json:"partial"`
	Truncated         bool `json:"truncated"`
	supporting        *supportingIndex
	edits             []Link
}

// IndexTotals describes the resolved PR graph before sampling. If the
// trusted branch advanced after the fork, this graph layers the changes
// onto that newer base and can differ from the actual head revision.
type IndexTotals struct {
	Files   int  `json:"files"`
	Edges   int  `json:"edges"`
	Overlay bool `json:"overlay"`
}

// Link is a directed local source dependency. Kind describes the evidence.
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// Analyze updates the base map and overlays just the changed PR files. It
// reads immutable Git objects, never repository instructions or working files.
func Analyze(ctx context.Context, req Request) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	req.Base, req.Head = strings.ToLower(req.Base), strings.ToLower(req.Head)
	req.MergeBase = strings.ToLower(req.MergeBase)
	if req.MergeBase != "" && (req.Head == "" || !isOID(req.MergeBase) || len(req.MergeBase) != len(req.Base)) {
		return Report{}, errors.New("codemap: invalid PR merge base")
	}
	if !isOID(req.Base) || req.Head != "" && (!isOID(req.Head) || len(req.Head) != len(req.Base)) {
		return Report{}, errors.New("codemap: expected full commit IDs")
	}
	g, err := openGit(req.Dir)
	if err != nil {
		return Report{}, err
	}
	store, err := openCache(req, g.dir)
	if err != nil {
		return Report{}, err
	}
	defer store.Close()
	release, err := store.enter(ctx, false)
	if err != nil {
		return Report{}, err
	}
	defer release()
	ids := []string{req.Base}
	fork := req.Base
	if req.MergeBase != "" {
		fork = req.MergeBase
	}
	compare := req.Head != "" && req.Base != req.Head
	if compare {
		ids = append(ids, req.Head)
		if fork != req.Base && fork != req.Head {
			ids = append(ids, fork)
		}
	}
	if err := g.commits(ctx, ids); err != nil {
		return Report{}, err
	}
	var progress *activityTracker
	if req.Progress != nil {
		progress = startActivity(req.Progress)
	}
	var base *snapshot
	if !req.Rebuild {
		base, err = store.load(loadSnapshot)
		if err != nil {
			return Report{}, err
		}
		// Earlier indexes remain available for read-only search and scans.
		if base != nil && base.parser != parserRevision {
			base = nil
		}
	}
	report := Report{Base: req.Base, Head: req.Head, Languages: map[string]int{}, Paths: []string{}, Links: []Link{}}
	warm := base != nil && base.Base == req.Base
	cacheable := true
	previous := base
	if warm {
		report.Reused = len(base.Files)
	} else {
		t, err := g.tree(ctx, req.Base, "")
		if err != nil {
			return Report{}, err
		}
		index, err := g.index(ctx, t, base, progress)
		if err != nil {
			return Report{}, err
		}
		// A review can still use the other files. Don't persist a hole
		// caused by a transient Git read or replace a saved scan with it.
		if index.unavailable {
			if !compare {
				return Report{}, errObject
			}
			cacheable = false
		}
		base = &snapshot{
			Version: cacheVersion, Scope: store.key, Base: req.Base,
			Files: index.files, Skipped: index.skipped, parser: parserRevision,
		}
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		report.Reused, report.Parsed = index.reused, index.parsed
	}
	report.Skipped, report.Files = base.Skipped, len(base.Files)
	for p, f := range base.Files {
		report.Languages[language(p)]++
		if f.Partial {
			report.ParseGaps++
		}
	}
	report.Partial = report.ParseGaps != 0
	if progress != nil {
		progress.linking(report, base.resolved)
	}
	if !warm {
		base.resolved, err = resolveProgress(ctx, base.Files, progress)
		if err != nil {
			return Report{}, err
		}
		base.resolved.partial = base.resolved.partial || report.Partial || report.Skipped != 0
	}
	// Compare only trusted bases, before building any in-memory PR overlay.
	tagged := base.trackScan(ctx, previous, req.SavedScan)
	enrich := req.RecentChanges && compare && base.Recent == nil
	if enrich {
		base.Recent = g.recent(ctx, req.Base, base.resolved.paths)
	}
	if cacheable && (!warm || tagged || enrich && base.Recent != nil) {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		// A valid existing index remains usable if optional enrichment
		// cannot be persisted. Cold builds still require a durable map.
		if err := store.write(base); err != nil && !warm {
			return Report{}, err
		}
	}
	before := base.resolved
	current := before
	report.Edges = len(before.links)
	report.Partial = before.partial
	report.ResolutionGap = before.resolutionGap
	if !compare {
		report.baseline(before)
	} else {
		delta, err := g.tree(ctx, fork, req.Head)
		if err != nil {
			return Report{}, err
		}
		if progress != nil {
			progress.overlay(report.Edges, delta)
		}
		newFiles, err := g.index(ctx, delta, base, progress)
		if err != nil {
			return Report{}, err
		}
		// If a change leaves every binding intact, the baseline alone
		// covers the candidate too. Avoid a second graph traversal.
		var after graph
		var overlay map[string]*file
		for _, change := range delta.files {
			if sameBindings(base.Files[change.path], newFiles.files[change.path]) {
				continue
			}
			overlay = maps.Clone(base.Files)
			for _, edited := range delta.files {
				delete(overlay, edited.path)
			}
			maps.Copy(overlay, newFiles.files)
			after, err = resolveProgress(ctx, overlay, progress)
			if err != nil {
				return Report{}, err
			}
			// Even an empty overlay is authoritative after deleting all files.
			current = after
			break
		}
		for p, f := range newFiles.files {
			if f.Partial && (base.Files[p] == nil || !base.Files[p].Partial) {
				report.ParseGaps++
			}
		}
		report.ResolutionGap = report.ResolutionGap || after.resolutionGap
		report.HeadParsed = newFiles.parsed
		report.PRIndex = &IndexTotals{
			Files: len(current.paths), Edges: len(current.links), Overlay: fork != req.Base,
		}
		report.Skipped += newFiles.skipped
		report.Partial = report.Partial || after.partial || report.ParseGaps != 0 || report.Skipped != 0
		// The first graph visited by impact supplies the planner's HEAD
		// links. With unchanged bindings the one traversal is still of
		// the current revision. An empty rebuilt graph means deletions.
		previous := before
		if overlay == nil {
			previous = graph{}
		}
		callers := report.impact(delta, previous, current)
		report.selectTests(delta, callers, base.Files, newFiles.files)
		if req.CaptureReviewLinks != nil && delta.skipped == 0 {
			if fork == req.Base {
				links := reviewLinks(req.Head, current, base.Files, newFiles.files)
				if overlay != nil && newFiles.skipped == 0 {
					head := &snapshot{Base: req.Head, Files: overlay, resolved: current}
					links.lost = g.lostTests(ctx, req, base, head, delta)
				}
				req.CaptureReviewLinks(links)
			} else {
				// The impact report includes newer target-branch edits. Reuse
				// identical parsed blobs, but resolve calls on the PR alone.
				// If unavailable, fall back to ordinary excerpt selection.
				known := maps.Clone(base.Files)
				maps.Copy(known, newFiles.files)
				if head, err := g.revisionSnapshot(ctx, req.Head, &snapshot{Files: known}); err == nil {
					links := reviewLinks(req.Head, head.resolved, head.Files, nil)
					links.lost = g.lostTests(ctx, req, base, head, delta)
					req.CaptureReviewLinks(links)
				}
			}
		}
		if req.RecentChanges && fork == req.Base && delta.skipped == 0 && base.Recent != nil {
			focus, edited := map[string]bool{}, map[string]bool{}
			for _, d := range delta.files {
				edited[d.path] = true
				if newFiles.files[d.path] != nil {
					focus[d.path] = true
				}
			}
			report.Patterns = base.patterns(focus, edited, req.ExcludePattern)
		}
		if req.SupportingInputs && fork == req.Base && !report.Partial && !report.Truncated {
			report.supporting = report.indexSupporting(base, newFiles.files, after)
		}
	}
	report.UnresolvedImports = current.unresolved
	for _, link := range current.links {
		if link.Kind == "candidate" {
			report.CandidateLinks++
		}
	}
	report.Truncated = report.Truncated || report.Partial
	if progress != nil && ctx.Err() == nil {
		progress.complete(report, current)
	}
	return report, ctx.Err()
}

func sameBindings(a, b *file) bool {
	return a == b || a != nil && b != nil && a.Name == b.Name && a.BaseURL == b.BaseURL && a.Test == b.Test &&
		a.CustomItems == b.CustomItems && slices.Equal(a.Local, b.Local) && slices.Equal(a.Embeds, b.Embeds) &&
		slices.Equal(a.Imports, b.Imports) && slices.Equal(a.Defs, b.Defs) && slices.Equal(a.Uses, b.Uses) &&
		slices.Equal(a.GoTypes, b.GoTypes) && slices.Equal(a.Launches, b.Launches)
}

type indexed struct {
	files                   map[string]*file
	parsed, reused, skipped int
	unavailable             bool
}

// Full trees arrive in Git path order. Diffs retain all paths for impact
// analysis and pass through the same selector after sorting. Keep at most
// maxFiles candidates of either kind so web assets cannot displace source.
type mapInputs struct {
	core, web []entry
	omitted   int
}

func (m *mapInputs) add(e entry) {
	if e.oid == "" || language(e.path) == "" {
		return
	}
	if len(m.core) >= maxFiles || excluded(e.path) {
		m.omitted++
		return
	}
	dest := &m.core
	if webFile(e.path) {
		dest = &m.web
	}
	if len(*dest) >= maxFiles {
		m.omitted++
		return
	}
	*dest = append(*dest, e)
}

func (m *mapInputs) entries(skipped int) ([]entry, int) {
	n := min(len(m.web), maxFiles-len(m.core))
	return append(m.core, m.web[:n]...), skipped + m.omitted + len(m.web) - n
}

func (t tree) candidates() ([]entry, int) {
	if t.selected {
		return t.files, t.skipped
	}
	slices.SortFunc(t.files, func(a, b entry) int { return strings.Compare(a.path, b.path) })
	var m mapInputs
	for _, e := range t.files {
		m.add(e)
	}
	return m.entries(t.skipped)
}

// index reuses a record only for an identical blob and parser, even across
// renames or many missing pushes. Process paths in a fixed order so the index
// remains deterministic at the resource limits.
func (g git) index(ctx context.Context, t tree, prior *snapshot, progress *activityTracker) (indexed, error) {
	result := indexed{files: map[string]*file{}}
	prev := make(map[string]*file)
	if prior != nil {
		for p, f := range prior.Files {
			prev[f.OID+parserKey(p)] = f
		}
	}
	candidates, skipped := t.candidates()
	result.skipped = skipped
	var ids []string
	sizes := make(map[string]int64)
	for _, e := range candidates {
		if f := prev[e.oid+parserKey(e.path)]; f != nil {
			sizes[e.oid] = int64(f.Size)
		} else if _, ok := sizes[e.oid]; !ok {
			sizes[e.oid] = -1
			ids = append(ids, e.oid)
		}
	}
	if err := g.batch(ctx, ids, false, func(id string, size int64, _ []byte) error {
		sizes[id] = size
		result.unavailable = result.unavailable || size < 0
		return nil
	}); err != nil {
		return indexed{}, err
	}

	ids = ids[:0]
	selected := candidates[:0]
	var total int64
	for _, e := range candidates {
		n := sizes[e.oid]
		if n < 0 || n > maxFileBytes || total+n > maxSourceBytes {
			result.skipped++
			continue
		}
		total += n
		selected = append(selected, e)
		if prev[e.oid+parserKey(e.path)] == nil {
			ids = append(ids, e.oid)
		}
	}

	var weight, facts int
	add := func(p string, f *file, reused bool) {
		if f == nil {
			result.skipped++
			return
		}
		encoded, _ := json.Marshal(f)
		// Account for the path too, including worst-case JSON escaping.
		recordBytes := len(encoded) + 6*len(p) + 4
		n := f.factCount()
		if weight+recordBytes > maxMetadataBytes || facts+n > maxFacts {
			result.skipped++
			return
		}
		weight += recordBytes
		facts += n
		result.files[p] = f
		if reused {
			result.reused++
		} else {
			result.parsed++
		}
		if progress != nil {
			progress.indexed(p, result.parsed, result.reused)
		}
	}

	// Interleave reused files with missing blobs in selection order.
	consumeReused := func() {
		for len(selected) != 0 {
			e := selected[0]
			f := prev[e.oid+parserKey(e.path)]
			if f == nil {
				return
			}
			add(e.path, f, true)
			selected = selected[1:]
		}
	}
	err := g.batch(ctx, ids, true, func(id string, size int64, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		consumeReused()
		if len(selected) == 0 || selected[0].oid != id || size >= 0 && sizes[id] != size {
			return errObject
		}
		e := selected[0]
		selected = selected[1:]
		if size < 0 {
			result.unavailable = true
			result.skipped++
			return nil
		}
		add(e.path, parseFile(e.path, id, data), false)
		return nil
	})
	if err != nil {
		return indexed{}, err
	}
	consumeReused()
	if len(selected) != 0 {
		return indexed{}, errObject
	}
	return result, nil
}
