package codemap

import (
	"path"
	"slices"
	"strings"
)

type rustScope struct {
	manifest   string
	base, root string // crate root directory and source file
	dir        string // submodule directory for the current source
	test       bool
}

func (r *resolver) rustScope(p string, f *file) rustScope {
	s := rustScope{manifest: r.ancestor(p, "Cargo.toml"), test: candidateTest(p, f)}
	if s.manifest != "" {
		s.base = path.Join(path.Dir(s.manifest), "src")
		s.root = path.Join(s.base, "lib.rs")
		main := path.Join(s.base, "main.rs")
		if p == main || r.files[s.root] == nil {
			s.root = main
		}
		if r.files[s.root] == nil {
			s.root = ""
		}
		// Every top-level integration test and bin target is a distinct
		// crate. Its package's library remains reachable by library name.
		rel := p
		if root := path.Dir(s.manifest); root != "." {
			rel = strings.TrimPrefix(p, root+"/")
		}
		if strings.HasPrefix(rel, "tests/") || strings.HasPrefix(rel, "src/bin/") ||
			strings.HasPrefix(rel, "examples/") || strings.HasPrefix(rel, "benches/") {
			s.base, s.root = path.Dir(p), p
		}
	} else {
		s.root = r.ancestor(p, "lib.rs", "main.rs")
		if s.root != "" {
			s.base = path.Dir(s.root)
		} else {
			s.base = path.Dir(p)
		}
	}
	s.dir = path.Dir(p)
	if s.root != p && path.Base(p) != "mod.rs" {
		s.dir = strings.TrimSuffix(p, ".rs")
	}
	return s
}

func (r *resolver) rustModule(dir string) string {
	a, b := dir+".rs", path.Join(dir, "mod.rs")
	if r.files[a] != nil && r.files[b] != nil {
		r.partial = true
		return ""
	}
	if r.files[a] != nil {
		return a
	}
	if r.files[b] != nil {
		return b
	}
	return ""
}

func (r *resolver) rustEdges(p string, f *file, add func(string, string)) {
	s := r.rustScope(p, f)
	add(s.manifest, "module")
	aliases := map[string]string{}
	for _, ref := range f.Imports {
		if ref.Name == "mod" {
			// An explicit module declaration is also evidence, even when
			// the module has no referenced exported symbol yet.
			add(r.rustModule(path.Join(s.dir, strings.TrimPrefix(ref.Path, "self/"))), "imports")
			continue
		}
		alias := strings.TrimPrefix(ref.Name, "use/")
		if alias != "" && alias != "_" {
			if old, exists := aliases[alias]; exists && old != ref.Path {
				aliases[alias] = ""
			} else {
				aliases[alias] = ref.Path
			}
		}
		to, workspace := r.rustTarget(p, s, ref.Path)
		add(to, "imports")
		add(workspace, "module")
	}
	for _, spec := range f.Uses {
		name, tail, _ := strings.Cut(spec, "/")
		if original, ok := aliases[name]; ok {
			if original == "" {
				continue
			}
			spec = original + "/" + tail
		}
		to, workspace := r.rustTarget(p, s, spec)
		add(to, "uses")
		add(workspace, "module")
	}
}

func rustDefines(f *file, name string) bool {
	if f == nil {
		return false
	}
	_, ok := slices.BinarySearch(f.Defs, name)
	return ok
}

// Resolve the longest declared module prefix, stopping at the file owning a
// function or type. Unqualified external names never search sibling projects.
// Cross-crate references require a declared local Cargo path or the package's
// own library name.
func (r *resolver) rustTarget(p string, s rustScope, spec string) (string, string) {
	if len(spec) > maxPathBytes || strings.Count(spec, "/") >= maxRustDepth {
		r.partial = true
		return "", ""
	}
	dir, current := s.base, s.root
	workspace := ""
	first, tail, _ := strings.Cut(spec, "/")
	switch first {
	case "crate":
		spec = tail
	case "self":
		dir, current, spec = s.dir, p, tail
	case "super":
		dir = s.dir
		for first == "super" {
			if dir == s.base || dir == "." {
				return "", ""
			}
			dir = path.Dir(dir)
			spec = tail
			first, tail, _ = strings.Cut(spec, "/")
		}
		if dir != s.base {
			current = r.rustModule(dir)
		}
	default:
		if rustDefines(r.files[p], "mod/"+first) {
			dir, current = s.dir, p
		} else if manifest, root := r.rustDependency(s.manifest, first, s.test); manifest != "" {
			dir = path.Join(path.Dir(manifest), "src")
			current = path.Join(dir, "lib.rs")
			if r.files[current] == nil {
				return "", ""
			}
			workspace, spec = root, tail
		}
	}
	entered := false
	for segment := range strings.SplitSeq(spec, "/") {
		if segment == "" || segment == "*" {
			break
		}
		if r.rustLookups >= 1_000_000 {
			r.partial = true
			return "", ""
		}
		r.rustLookups++
		if owner := r.files[current]; owner != nil && !rustDefines(owner, "mod/"+segment) {
			if entered || rustDefines(owner, segment) {
				return current, workspace
			}
			return "", ""
		}
		dir = path.Join(dir, segment)
		current = r.rustModule(dir)
		if current == "" {
			return "", ""
		}
		entered = true
	}
	return current, workspace
}
