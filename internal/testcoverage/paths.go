package testcoverage

import (
	"path"
	"path/filepath"
	"strings"
)

// Normalize separators for reports produced on another OS. An absolute
// path is useful only when rooted in this checkout. Never strip arbitrary
// prefixes or search for a plausible match by trailing path components.
func (r *reader) relative(raw string) (name string, absolute bool) {
	if raw == "" || len(raw) > 4096 || strings.ContainsAny(raw, "\x00\n\r") {
		return "", false
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(raw, "//") || strings.Contains(raw, "://") {
		return "", false
	}
	absolute = path.IsAbs(raw) || len(raw) >= 3 && raw[1:3] == ":/"
	name = path.Clean(raw)
	if absolute {
		root := path.Clean(filepath.ToSlash(r.root))
		if name == root {
			return ".", true
		}
		var ok bool
		name, ok = strings.CutPrefix(name, strings.TrimSuffix(root, "/")+"/")
		if !ok {
			return "", true
		}
	}
	if name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, ":") {
		return "", absolute
	}
	return name, absolute
}

// An input may name a file relative to the repository or to a Cobertura
// source directory. Different valid matches must never donate hits to one
// another. Duplicate Go module paths are represented by a nil map value.
func (r *reader) match(raw string, roots []string, pkg string) *target {
	name, absolute := r.relative(raw)
	if name == "" || name == "." {
		r.out.Unmatched++
		return nil
	}
	var match *target
	ambiguous := false
	consider := func(t *target, exists bool) {
		if !exists {
			return
		}
		if t == nil || match != nil && match != t {
			ambiguous = true
			return
		}
		match = t
	}
	if !absolute && pkg != "" && strings.HasSuffix(name, ".go") && !strings.Contains(name, "/") {
		// Some converters emit a module-qualified package and a bare
		// filename even when several packages contain that filename.
		t, found := r.modules[pkg+"/"+name]
		consider(t, found)
	}
	if !ambiguous && match == nil {
		t, ok := r.files[name]
		consider(t, ok)
		if !absolute {
			t, ok = r.modules[name]
			consider(t, ok)
			for _, dir := range roots {
				if dir == "" || dir == "." {
					continue
				}
				t, ok = r.files[path.Join(dir, name)]
				consider(t, ok)
			}
			if roots != nil && len(roots) == 0 && !strings.Contains(name, "/") && r.basenames[name] > 1 {
				ambiguous = true
			}
		}
	}
	switch {
	case ambiguous:
		r.out.Ambiguous++
		return nil
	case match == nil:
		r.out.Unmatched++
	default:
		match.listed = true
	}
	return match
}
