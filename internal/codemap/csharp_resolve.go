package codemap

import (
	"context"
	"path"
	"strings"
)

const maxCSLookups = 2_000_000

type csType struct {
	source string
	public bool
}

// Reuse the existing namespace strings. A file can declare many types
// under one long namespace, and the index should not copy it per type.
type csSymbol struct {
	project, namespace, name string
}

type csIndex struct {
	paths          []string
	projects, dirs map[string]string // folded key to exact path, empty if ambiguous
	owners         map[string]string
	refs           map[string][]string
	types          map[csSymbol]csType
	names          map[string]bool
	probes         int
}

func (r *resolver) csFile(p string, project bool) {
	if r.cs == nil {
		r.cs = &csIndex{
			projects: map[string]string{}, dirs: map[string]string{},
			owners: map[string]string{}, refs: map[string][]string{},
			types: map[csSymbol]csType{}, names: map[string]bool{},
		}
	}
	c := r.cs
	c.paths = append(c.paths, p)
	if !project {
		return
	}
	record := func(m map[string]string, key string) {
		key = strings.ToLower(key)
		if _, exists := m[key]; exists {
			m[key] = ""
			r.partial = true
		} else {
			m[key] = p
		}
	}
	record(c.projects, p)
	record(c.dirs, path.Dir(p))
}

// Stop at the closest project directory. A nested project with custom or
// ambiguous membership must never fall through to a parent assembly.
func (r *resolver) csOwner(p string) string {
	for dir := path.Dir(p); ; dir = path.Dir(dir) {
		project, found := r.cs.dirs[strings.ToLower(dir)]
		if found {
			if project == "" || path.Dir(project) != dir || r.files[project].CustomItems {
				return ""
			}
			return project
		}
		if dir == "." {
			return ""
		}
	}
}

// First establish each assembly and its direct references. Delayed binding
// lets an unchanged source pick up a renamed, removed or redirected project.
func (r *resolver) prepareCS(ctx context.Context) error {
	c := r.cs
	for _, p := range c.paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := r.files[p]
		if parserKind(p) == "csproj" {
			for _, ref := range f.Imports {
				to := path.Join(path.Dir(p), ref.Path)
				if !safePath(to) || to == p || c.projects[strings.ToLower(to)] != to {
					r.partial = true
					continue
				}
				c.refs[p] = append(c.refs[p], to)
			}
			continue
		}
		project := r.csOwner(p)
		if project == "" {
			r.partial = true
			continue
		}
		c.owners[p] = project
		register := func(names []string, public bool) {
			for _, name := range names {
				k := csSymbol{project, f.Name, name}
				c.names[name] = true
				if prior, exists := c.types[k]; exists {
					// Partial classes can span files. Do not pick one part.
					c.types[k] = csType{public: prior.public || public}
					r.partial = true
				} else {
					c.types[k] = csType{p, public}
				}
			}
		}
		register(f.Defs, true)
		register(f.Local, false)
	}
	return nil
}

// Look for a top-level type, dropping trailing member names. A known but
// ambiguous type returns ("", true), preventing an unrelated fallback.
func (r *resolver) csType(project, qualified string) (string, bool) {
	c := r.cs
	for {
		c.probes++
		if c.probes > maxCSLookups {
			r.partial = true
			return "", true
		}
		i := strings.LastIndexByte(qualified, '.')
		name, namespace := qualified[i+1:], ""
		if i >= 0 {
			namespace = qualified[:i]
		}
		if c.names[name] {
			local, found := c.types[csSymbol{project, namespace, name}]
			if found && local.source == "" {
				return "", true
			}
			candidate := local.source
			for _, other := range c.refs[project] {
				c.probes++
				if c.probes > maxCSLookups {
					r.partial = true
					return "", true
				}
				decl := c.types[csSymbol{other, namespace, name}]
				if !decl.public {
					continue
				}
				if decl.source == "" || candidate != "" && candidate != decl.source {
					r.partial = true
					return "", true
				}
				candidate = decl.source
			}
			if candidate != "" {
				return candidate, true
			}
		}
		if i < 0 {
			return "", false
		}
		qualified = qualified[:i]
	}
}

func (r *resolver) csEdges(p string, f *file, add func(string, string)) {
	c := r.cs
	if parserKind(p) == "csproj" {
		for _, ref := range c.refs[p] {
			add(ref, "module")
		}
		return
	}
	project := c.owners[p]
	if project == "" {
		return
	}
	add(project, "module")
	if len(f.Imports) > maxAliases || len(c.refs[project]) > maxAliases {
		r.partial = true
		return
	}
	aliases := make(map[string]string)
	var namespaces []string
	for _, using := range f.Imports {
		switch using.Name {
		case "static":
			to, _ := r.csType(project, using.Path)
			add(to, "imports")
		case "":
			namespaces = append(namespaces, using.Path)
		default:
			if _, duplicate := aliases[using.Name]; duplicate {
				r.partial = true
				aliases[using.Name] = ""
			} else {
				aliases[using.Name] = using.Path
			}
		}
	}
	for _, use := range f.Uses {
		if c.probes > maxCSLookups {
			return
		}
		if absolute, ok := strings.CutPrefix(use, "global::"); ok {
			to, _ := r.csType(project, absolute)
			add(to, "uses")
			continue
		}
		first, _, _ := strings.Cut(use, ".")
		if alias, ok := aliases[first]; ok {
			if alias != "" {
				to, _ := r.csType(project, alias+use[len(first):])
				add(to, "imports")
			}
			continue
		}
		if f.Name != "" {
			if to, found := r.csType(project, qualifiedType(f.Name, use)); found {
				add(to, "uses")
				continue
			}
		}
		if to, found := r.csType(project, use); found {
			add(to, "uses")
			continue
		}
		var candidate string
		for _, ns := range namespaces {
			to, found := r.csType(project, qualifiedType(ns, use))
			if !found {
				continue
			}
			if to == "" || candidate != "" && candidate != to {
				r.partial = true
				candidate = ""
				break
			}
			candidate = to
		}
		add(candidate, "imports")
	}
}
