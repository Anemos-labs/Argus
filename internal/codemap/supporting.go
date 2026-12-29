package codemap

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Keep only bounded names and caller blob identities, never source, the
// snapshot, or the PR graph. This optional index is absent from the cache.
type supportingIndex struct {
	base, head string
	direct     []string
	callers    map[string]supportingPair
}

type supportingPair struct {
	target, helper string
	oid            string
	size           int
}

// SupportingPaths provides offline replay candidates only when Analyze was
// explicitly asked for SupportingInputs. ("", nil) returns sorted unchanged
// source dependencies of changed files. Otherwise, pass one unchanged caller
// and its complete, already filtered, byte-exact contents for at most one
// helper that syntactically supplies an argument. This performs no I/O.
func (r Report) SupportingPaths(caller string, src []byte) []string {
	s := r.supporting
	if s == nil || r.Partial || r.Truncated || r.Skipped != 0 || s.base != r.Base || s.head != r.Head {
		return nil
	}
	if caller == "" && src == nil {
		return slices.Clone(s.direct)
	}
	if len(src) == 0 || len(src) > maxNestedBytes || !safePath(caller) {
		return nil
	}
	pair, ok := s.callers[caller]
	if !ok || pair.size != len(src) || !matchesCallerBlob(pair.oid, src) ||
		!nestedCallerInput(src, caller, pair.target, pair.helper) {
		return nil
	}
	return []string{pair.helper}
}

// Use Git's own object format to reject stale, edited or clipped excerpts.
func matchesCallerBlob(oid string, src []byte) bool {
	var h hash.Hash
	switch len(oid) {
	case 2 * sha1.Size:
		h = sha1.New() // Git SHA-1 object identity
	case 2 * sha256.Size:
		h = sha256.New()
	default:
		return false
	}
	if _, err := h.Write([]byte("blob " + strconv.Itoa(len(src)) + "\x00")); err != nil {
		return false
	}
	_, err := h.Write(src)
	return err == nil && hex.EncodeToString(h.Sum(nil)) == oid
}

func supportingSource(p string, f *file) bool {
	if f == nil || f.Partial || !safePath(p) || excluded(p) || strings.Contains(p, ":") {
		return false
	}
	switch parserKind(p) {
	case "Python", "JavaScript", "TypeScript", "Go", "Java", "C#", "Rust":
		return true
	}
	return false
}

// The map resolver chooses a first matching module. For a nested argument
// require the exact import and reject competing matches in either revision.
func uniqueSupportingImport(caller, source string, base, next map[string]*file) bool {
	ext := path.Ext(source)
	var spec string
	for _, ref := range base[caller].Imports {
		if nestedModule(ref.Path, caller, source, ext) {
			if spec != "" {
				return false
			}
			spec = ref.Path
		}
	}
	if spec == "" {
		return false
	}
	other := func(p string) bool {
		return p != source && (base[p] != nil || next[p] != nil)
	}
	stem := strings.TrimSuffix(source, ext)
	if ext == ".py" {
		roots := []string{stem}
		if !strings.HasPrefix(spec, ".") {
			roots = append(roots, "src/"+stem)
			if i := strings.LastIndex(caller, "/src/"); i >= 0 {
				roots = append(roots, caller[:i+5]+stem)
			}
		}
		for _, prefix := range roots {
			for _, suffix := range []string{".py", ".pyi", "/__init__.py", "/__init__.pyi"} {
				if other(prefix + suffix) {
					return false
				}
			}
		}
	} else if !strings.HasSuffix(spec, ext) {
		for _, suffix := range scriptSuffixes {
			if other(stem+suffix) || other(stem+"/index"+suffix) {
				return false
			}
		}
	}
	return true
}

// The public report merges old and new links, and can omit sibling imports.
// Collect only relationships present on both sides of the PR. An absent
// overlay means Analyze proved the bindings identical.
func (r Report) indexSupporting(base *snapshot, next map[string]*file, after graph) *supportingIndex {
	if r.Changed == 0 || r.Changed != len(r.ChangedPaths) || r.Changed > maxPaths ||
		r.Impacted != len(r.ImpactedPaths) || r.Impacted > maxPaths {
		return nil
	}
	changed := make(map[string]bool, r.Changed)
	for _, p := range r.ChangedPaths {
		// Presence marks a changed path. Only a true value can be a target.
		changed[p] = supportingSource(p, base.Files[p]) && supportingSource(p, next[p])
	}
	collect := func(g graph) (map[Link]bool, map[string]supportingPair) {
		direct := make(map[Link]bool)
		callers := make(map[string]supportingPair)
		for _, p := range r.ImpactedPaths {
			f := base.Files[p]
			if _, edited := changed[p]; !edited && supportingSource(p, f) &&
				f.Size > 0 && f.Size <= maxNestedBytes && len(f.Imports) == 2 {
				callers[p] = supportingPair{oid: f.OID, size: f.Size}
			}
		}
		for _, l := range g.links {
			if l.Kind != "imports" && l.Kind != "uses" {
				continue
			}
			target, edited := changed[l.To]
			if changed[l.From] && !edited && supportingSource(l.To, base.Files[l.To]) {
				direct[l] = true
				if len(direct) > maxLinks {
					return nil, nil
				}
			}
			pair, ok := callers[l.From]
			if !ok {
				continue
			}
			switch {
			case l.Kind != "imports":
				delete(callers, l.From)
				continue
			case target && pair.target == "":
				pair.target = l.To
			case !edited && pair.helper == "" && supportingSource(l.To, base.Files[l.To]):
				pair.helper = l.To
			default:
				// Multiple changed targets, helpers or extra resolutions.
				delete(callers, l.From)
				continue
			}
			callers[l.From] = pair
		}
		return direct, callers
	}

	direct, callers := collect(base.resolved)
	if len(after.paths) != 0 {
		current, pairs := collect(after)
		for l := range direct {
			if !current[l] {
				delete(direct, l)
			}
		}
		for caller, pair := range callers {
			if pair != pairs[caller] {
				delete(callers, caller)
			}
		}
	}
	for caller, pair := range callers {
		if !nestedPaths(caller, pair.target, pair.helper) ||
			!uniqueSupportingImport(caller, pair.target, base.Files, next) ||
			!uniqueSupportingImport(caller, pair.helper, base.Files, next) {
			delete(callers, caller)
		}
	}
	if len(direct)+len(callers) == 0 {
		return nil
	}
	paths := make(map[string]bool)
	for l := range direct {
		paths[l.To] = true
	}
	return &supportingIndex{
		base: r.Base, head: r.Head, direct: slices.Sorted(maps.Keys(paths)), callers: callers,
	}
}
