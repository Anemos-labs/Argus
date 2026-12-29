package codemap

import (
	"encoding/json"
	"maps"
	"path"
	"slices"
	"strings"
)

// parsePackage retains a nested package's local entry points only. Never run
// scripts, load lockfiles, fetch registries or assume external package sources.
func (f *file) parsePackage(src []byte) {
	var pkg struct {
		Name, Module, Main string
		Exports            any
	}
	if json.Unmarshal(src, &pkg) != nil {
		f.Partial = true
		return
	}
	if !safePath(pkg.Name) || strings.ContainsAny(pkg.Name, ":? ") {
		return
	}
	f.Name = pkg.Name
	entry := func(key string, value any) {
		if conditions, ok := value.(map[string]any); ok {
			for _, c := range []string{"import", "default", "require"} {
				if target, ok := conditions[c].(string); ok {
					value = target
					break
				}
			}
		}
		target, ok := value.(string)
		target = strings.TrimPrefix(target, "./")
		if !ok || !safePath(target) || strings.ContainsAny(target, "*:?") ||
			strings.ContainsAny(key, "*:?") || len(f.Imports) >= maxAliases {
			f.Partial = true
			return
		}
		f.addImport(target, key)
	}
	if pkg.Exports != nil {
		if entries, ok := pkg.Exports.(map[string]any); ok {
			for _, key := range slices.Sorted(maps.Keys(entries)) {
				if key == "." || strings.HasPrefix(key, "./") {
					entry(key, entries[key])
				}
			}
			if len(f.Imports) > 0 {
				return
			}
		}
		entry(".", pkg.Exports)
		return
	}
	for _, target := range []string{pkg.Module, pkg.Main} {
		if target != "" {
			entry(".", target)
		}
	}
}

func (r *resolver) workspace(spec string, add func(string, string)) {
	if len(r.workspaces) == 0 || !safePath(spec) {
		return
	}
	name, sub, _ := strings.Cut(spec, "/")
	if strings.HasPrefix(name, "@") {
		var pkg string
		pkg, sub, _ = strings.Cut(sub, "/")
		name += "/" + pkg
	}
	manifest, exists := r.workspaces[name]
	if manifest == "" {
		r.partial = r.partial || exists
		return
	}
	add(manifest, "config")
	key := "."
	if sub != "" {
		key = "./" + sub
	}
	f := r.files[manifest]
	for _, ref := range f.Imports {
		if ref.Name == key {
			if to := r.scriptTarget(path.Join(path.Dir(manifest), ref.Path)); to != "" {
				add(to, "imports")
				return
			}
		}
	}
	if len(f.Imports) == 0 && !f.Partial {
		add(r.scriptTarget(path.Join(path.Dir(manifest), sub)), "imports")
	}
}
