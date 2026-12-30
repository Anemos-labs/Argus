package codemap

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"
)

const (
	maxEdges     = 100_000
	maxFileEdges = 192
	maxAliases   = 64
	// Each attempted script target may probe several extension variants.
	// Bound repeated unresolved alias fallbacks across the entire graph.
	maxScriptTargets = 750_000
)

type graph struct {
	paths         []string
	links         []Link
	partial       bool
	resolutionGap bool
	unresolved    int
}

type resolver struct {
	embedVisits    int
	cs             *csIndex
	rustLookups    int
	cargo          map[string]cargoPackage
	java           map[javaSymbol]string
	javaLookups    int
	workspaces     map[string]string
	files          map[string]*file
	packages       map[string]*goPackage // directory and package name
	modules        map[goImport][]*goPackage
	goAlternatives int
	unresolved     int
	partial        bool
	scriptTargets  int
}

// A module path can be shared by independent copies of a project. The
// empty manifest is the fallback for a consumer outside the owning module.
type goImport struct {
	manifest, path string
}

type goPackage struct {
	module       string
	name, first  string
	defs         map[string][]string
	types        map[string]goResult
	initializers []string
}

func resolve(ctx context.Context, files map[string]*file) (graph, error) {
	return resolveProgress(ctx, files, nil)
}

func resolveProgress(ctx context.Context, files map[string]*file, progress *activityTracker) (graph, error) {
	g := graph{paths: slices.Sorted(maps.Keys(files))}
	r := resolver{files: files, workspaces: map[string]string{}, packages: map[string]*goPackage{}, modules: map[goImport][]*goPackage{}}
	for _, p := range g.paths {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		if name := files[p].Name; path.Base(p) == "package.json" && name != "" {
			if _, exists := r.workspaces[name]; exists {
				r.workspaces[name] = "" // Report ambiguity only for an actual consumer.
			} else {
				r.workspaces[name] = p
			}
		}
		if path.Base(p) == "Cargo.toml" {
			r.cargoFile(p, files[p])
		}
		switch kind := parserKind(p); kind {
		case "Go":
			r.packageFile(p, files[p])
		case "Java":
			r.javaFile(p, files[p])
		case "C#", "csproj":
			r.csFile(p, kind == "csproj")
		}
	}
	// Every package must be present before binding a field or result to an
	// imported type. Bind it in the file that declared it, once per graph.
	for _, p := range g.paths {
		if f := files[p]; len(f.GoTypes) != 0 {
			if err := ctx.Err(); err != nil {
				return graph{}, err
			}
			r.goTypes(p, f)
		}
	}
	if r.cs != nil {
		if err := r.prepareCS(ctx); err != nil {
			return graph{}, err
		}
	}
	for i, p := range g.paths {
		if err := ctx.Err(); err != nil {
			return graph{}, err
		}
		deps := make(map[string]string)
		add := func(target, kind string) {
			if target == "" || target == p || files[target] == nil {
				return
			}
			if prior, ok := deps[target]; ok {
				// An independent, unambiguous reference is stronger than a
				// previously encountered build or import alternative.
				if prior == "candidate" && kind != "candidate" || prior == "uses" && kind == "imports" {
					deps[target] = kind
				}
				return
			}
			if len(deps) >= maxFileEdges {
				r.partial = true
				return
			}
			deps[target] = kind
		}
		f := files[p]
		switch parserKind(p) {
		case "Go":
			r.goEdges(p, f, add)
			if len(f.Embeds) != 0 {
				r.embedEdges(p, f, g.paths, add)
			}
		case "Java":
			r.javaEdges(p, f, add)
		case "C#", "csproj":
			r.csEdges(p, f, add)
		case "Rust":
			r.rustEdges(p, f, add)
		case "TypeScript", "JavaScript", "Vue", "Svelte", "HTML", "CSS":
			r.jsEdges(p, f, add)
		case "Python":
			r.pythonEdges(p, f, add)
		}
		for _, to := range slices.Sorted(maps.Keys(deps)) {
			if len(g.links) >= maxEdges {
				g.partial, g.resolutionGap, g.unresolved = true, true, r.unresolved
				return g, nil
			}
			g.links = append(g.links, Link{From: p, To: to, Kind: deps[to]})
		}
		if progress != nil {
			progress.linked(g.paths[:i+1], g.links, len(g.paths))
		}
	}
	g.partial, g.resolutionGap, g.unresolved = r.partial, r.partial, r.unresolved
	return g, nil
}

// All resolver paths are virtual, repository-relative names. Lookups are in
// the immutable snapshot only. Filesystem state cannot affect resolution.
func (r *resolver) ancestor(p string, names ...string) string {
	for d := path.Dir(p); ; d = path.Dir(d) {
		for _, name := range names {
			if cfg := path.Join(d, name); r.files[cfg] != nil {
				return cfg
			}
		}
		if d == "." {
			return ""
		}
	}
}

func (r *resolver) packageFile(p string, f *file) {
	if f.Name == "" {
		return
	}
	dir := path.Dir(p)
	key := dir + "\x00" + f.Name
	pkg := r.packages[key]
	if pkg == nil {
		pkg = &goPackage{name: f.Name, defs: map[string][]string{}}
		r.packages[key] = pkg
	}
	test := strings.HasSuffix(p, "_test.go")
	for _, name := range f.Defs {
		if name == "init" && !test {
			if len(pkg.initializers) < maxFileEdges {
				pkg.initializers = append(pkg.initializers, p)
			} else {
				r.partial = true
			}
		}
		if name == "init" {
			continue
		}
		// A package can have different declarations for different build
		// targets. Preserve the alternatives instead of picking the last
		// filename. Production declarations take priority over test files.
		paths := pkg.defs[name]
		if len(paths) == 0 || !test && strings.HasSuffix(paths[0], "_test.go") {
			pkg.defs[name] = []string{p}
		} else if test == strings.HasSuffix(paths[0], "_test.go") && paths[len(paths)-1] != p {
			pkg.defs[name] = append(paths, p)
		}
	}
	if test || pkg.first != "" {
		return
	}
	pkg.first = p
	mod := r.ancestor(p, "go.mod")
	if mod == "" || r.files[mod].Name == "" {
		return
	}
	subdir := strings.TrimPrefix(dir, path.Dir(mod)+"/")
	if dir == path.Dir(mod) {
		subdir = ""
	}
	pkg.module = r.files[mod].Name
	importPath := path.Join(pkg.module, subdir)
	for _, scope := range []string{mod, ""} {
		key := goImport{scope, importPath}
		r.modules[key] = append(r.modules[key], pkg)
	}
}

func (r *resolver) importedPackages(mod, spec string) []*goPackage {
	options := r.modules[goImport{mod, spec}]
	external := mod != "" && len(options) == 0
	if external {
		options = r.modules[goImport{"", spec}]
	}
	// Bound additional work even if links deduplicate. The file and graph
	// edge limits still apply separately to the emitted candidates.
	if len(options) > 1 {
		r.goAlternatives += len(options)
		if r.goAlternatives > maxEdges {
			r.partial = true
			return nil
		}
	}
	if external {
		name := r.files[mod].Name
		// A package missing from the caller's own module cannot be
		// supplied by a sibling copy. A distinct nested module can still
		// provide a package under the same prefix.
		if name != "" && (spec == name || strings.HasPrefix(spec, name+"/")) {
			for _, pkg := range options {
				if pkg.module == name {
					r.unresolved++
					return nil
				}
			}
			if len(options) == 0 {
				r.unresolved++
			}
		}
	}
	return options
}

func (r *resolver) goEdges(p string, f *file, add func(string, string)) {
	mod := r.ancestor(p, "go.mod")
	if mod != "" {
		add(mod, "module")
	}
	local := r.packages[path.Dir(p)+"\x00"+f.Name]
	emit := func(pkg *goPackage, targets []string, kind string) bool {
		if len(targets) == 1 && kind == "imports" && path.Dir(targets[0]) != path.Dir(pkg.first) {
			// A result can lead to a method in a third package. The caller
			// uses that method but need not import that package itself.
			kind = "uses"
		}
		if len(targets) > 1 {
			kind = "candidate"
			r.goAlternatives += len(targets)
			if r.goAlternatives > maxEdges {
				r.partial = true
				return true
			}
		}
		for _, to := range targets {
			add(to, kind)
		}
		return len(targets) > 0
	}
	qualified := make(map[string][]string)
	for _, use := range f.Uses {
		alias, symbol, ok := strings.Cut(use, ".")
		if ok {
			qualified[alias] = append(qualified[alias], symbol)
		} else if local != nil {
			emit(local, local.definition(use, local, strings.HasSuffix(p, "_test.go")), "uses")
		}
	}
	for _, ref := range f.Imports {
		packages := r.importedPackages(mod, ref.Path)
		kind := "imports"
		if len(packages) > 1 {
			// Include each possible target in impact traversal without
			// presenting any of them as a resolved import.
			kind = "candidate"
		}
		for _, pkg := range packages {
			alias := ref.Name
			if alias == "" {
				alias = pkg.name
			}
			found := false
			for _, init := range pkg.initializers {
				add(init, kind)
				found = true
			}
			symbols := qualified[alias]
			if alias == "." {
				symbols = f.Uses
			}
			for _, sym := range symbols {
				if emit(pkg, pkg.definition(sym, local, false), kind) {
					found = true
				}
			}
			if !found {
				add(pkg.first, kind)
			}
		}
	}
}

var scriptSuffixes = []string{".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs", ".d.ts"}

func (r *resolver) scriptTarget(p string) string {
	if r.scriptTargets >= maxScriptTargets {
		r.partial = true
		return ""
	}
	r.scriptTargets++
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") {
		return ""
	}
	if r.files[p] != nil && (webFile(p) || parserKind(p) == "TypeScript" || parserKind(p) == "JavaScript") {
		return p
	}
	base := p
	switch ext := path.Ext(p); ext {
	case ".js", ".jsx", ".mjs", ".cjs":
		// TypeScript sources can refer to their emitted JavaScript names.
		base = strings.TrimSuffix(p, ext)
	}
	for _, prefix := range []string{base, path.Join(p, "index")} {
		for _, suffix := range scriptSuffixes {
			if r.files[prefix+suffix] != nil {
				return prefix + suffix
			}
		}
	}
	return ""
}

func (r *resolver) relativeTarget(p string, ref reference) string {
	target := path.Join(path.Dir(p), ref.Path)
	if ref.Name == exactAsset {
		if r.files[target] != nil {
			return target
		}
		return ""
	}
	return r.scriptTarget(target)
}

func (r *resolver) jsEdges(p string, f *file, add func(string, string)) {
	var config string
	if kind := parserKind(p); kind != "HTML" && kind != "CSS" {
		config = r.ancestor(p, "tsconfig.json", "jsconfig.json")
	}
	if config != "" {
		add(config, "config")
	}
	for _, ref := range f.Imports {
		if r.scriptTargets >= maxScriptTargets {
			r.partial = true
			return
		}
		spec := ref.Path
		if relativeImport(spec) || spec == "." || spec == ".." {
			add(r.relativeTarget(p, ref), "imports")
			continue
		}
		if config == "" {
			r.workspace(spec, add)
			continue
		}
		cfg := r.files[config]
		root := path.Join(path.Dir(config), cfg.BaseURL)
		mappings := cfg.Imports
		if len(mappings) > maxAliases {
			r.partial = true
			mappings = mappings[:maxAliases]
		}
		var target string
		best := -1
		for _, pattern := range mappings {
			pre, post, star := strings.Cut(pattern.Name, "*")
			sub := ""
			if star {
				if !strings.HasPrefix(spec, pre) || !strings.HasSuffix(spec, post) || len(pre)+len(post) > len(spec) {
					continue
				}
				sub = spec[len(pre) : len(spec)-len(post)]
			} else if pattern.Name != spec {
				continue
			}
			if len(pre) <= best {
				continue
			}
			mapped := strings.Replace(pattern.Path, "*", sub, 1)
			if to := r.scriptTarget(path.Join(root, mapped)); to != "" {
				target, best = to, len(pre)
			}
		}
		if target == "" && cfg.BaseURL != "" {
			target = r.scriptTarget(path.Join(root, spec))
		}
		if target == "" {
			r.workspace(spec, add)
		} else {
			add(target, "imports")
		}
	}
	// Entry points are exact filenames. Never substitute a TypeScript
	// source, package alias, or directory index for a missing executable.
	for _, launch := range f.Launches {
		if r.scriptTargets >= maxScriptTargets {
			r.partial = true
			return
		}
		r.scriptTargets++
		target := path.Join(path.Dir(p), launch.Path)
		if safePath(target) && nodeFile(target) {
			add(target, "launches")
		}
	}
}

func (r *resolver) pythonTarget(name string) string {
	for _, suffix := range []string{".py", ".pyi", "/__init__.py", "/__init__.pyi"} {
		if r.files[name+suffix] != nil {
			return name + suffix
		}
	}
	if name == "." && r.files["__init__.py"] != nil {
		return "__init__.py"
	}
	return ""
}

func (r *resolver) pythonEdges(p string, f *file, add func(string, string)) {
	for _, ref := range f.Imports {
		base := strings.TrimLeft(ref.Path, ".")
		dots := len(ref.Path) - len(base)
		base = strings.ReplaceAll(base, ".", "/")
		roots := []string{".", "src"}
		if i := strings.LastIndex(p, "/src/"); i >= 0 {
			// A nested project in a Python monorepo may have its own src root.
			roots = []string{p[:i+4], ".", "src"}
		}
		if dots > 0 {
			dir := path.Dir(p)
			for i := 1; i < dots && dir != "."; i++ {
				dir = path.Dir(dir)
			}
			if dots > strings.Count(p, "/")+1 {
				continue
			}
			roots = []string{dir}
		}
		for _, root := range roots {
			full := path.Join(root, base)
			module := r.pythonTarget(full)
			add(module, "imports")
			member := ""
			if ref.Name != "" && ref.Name != "*" {
				member = r.pythonTarget(path.Join(full, ref.Name))
				add(member, "imports")
			}
			if module != "" || member != "" {
				break
			}
		}
	}
}
