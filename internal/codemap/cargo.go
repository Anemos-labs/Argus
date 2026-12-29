package codemap

import (
	"path"
	"strings"
)

// Keep only Cargo names and explicit, repository-local dependency paths.
// Workspace membership alone is insufficient evidence of a dependency.
func cargoName(s string) string {
	s = strings.Trim(s, "\"'")
	if len(s) == 0 || len(s) > 100 {
		return ""
	}
	for i := range len(s) {
		c := s[i]
		if !ident(c) && c != '-' || c >= 128 || c == '$' {
			return ""
		}
	}
	return strings.ReplaceAll(s, "-", "_")
}

func cargoString(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '"' && s[0] != '\'' {
		return ""
	}
	end := strings.IndexByte(s[1:], s[0])
	if end < 0 || end > maxPathBytes {
		return ""
	}
	value := s[1 : 1+end]
	if strings.ContainsAny(value, "?:\\\r\n") || strings.HasPrefix(value, "/") {
		return ""
	}
	return value
}

func (f *file) parseCargo(src []byte) {
	section := ""
	for line := range strings.SplitSeq(string(src), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			section = ""
			if before, _, ok := strings.Cut(line[1:], "]"); ok {
				section = strings.TrimSpace(before)
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value := strings.TrimSpace(k), strings.TrimSpace(v)
		if section == "package" || section == "lib" {
			if key == "name" && (section == "lib" || f.Name == "") {
				f.Name = strings.Clone(cargoName(cargoString(value)))
			}
			if section == "lib" && key == "path" && cargoString(value) != "src/lib.rs" {
				f.Partial = true // custom crate roots need full Cargo resolution
			}
			continue
		}
		kind, dep := "", ""
		for _, prefix := range []string{"dependencies", "dev-dependencies", "workspace.dependencies"} {
			if section == prefix || strings.HasPrefix(section, prefix+".") {
				kind = prefix
				dep = strings.TrimPrefix(section[len(prefix):], ".")
				break
			}
		}
		if kind == "" {
			continue
		}
		if dep == "" {
			dep, key, _ = strings.Cut(key, ".")
		}
		name := cargoName(dep)
		if name == "" {
			continue
		}
		add := func(field, val string) {
			switch field {
			case "path":
				if rel := cargoString(val); rel != "" {
					f.addImport(rel, kind+"/"+name)
				}
			case "workspace":
				v, _, _ := strings.Cut(val, "#")
				if strings.TrimSpace(v) == "true" {
					f.addImport("@workspace", kind+"/"+name)
				}
			}
		}
		if key != "" {
			add(key, value)
		} else if strings.HasPrefix(value, "{") {
			// Only inspect top-level entries of a literal inline table.
			for _, part := range cargoFields(value[1:]) {
				k, v, ok := strings.Cut(part, "=")
				if ok {
					add(strings.TrimSpace(k), strings.TrimSpace(v))
				}
			}
		}
	}
}

func cargoFields(s string) []string {
	var fields []string
	start, depth := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else if quote == '"' && c == '\\' {
				i++
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '[', '{':
			depth++
		case ']', '}', ',':
			if depth == 0 {
				fields = append(fields, s[start:i])
				if c == '}' || len(fields) >= maxAliases {
					return fields
				}
				start = i + 1
			} else if c != ',' {
				depth--
			}
		case '#':
			return fields
		}
	}
	return fields
}

type cargoPackage struct {
	name string
	deps map[string]string
}

func (r *resolver) cargoFile(p string, f *file) {
	if r.cargo == nil {
		r.cargo = map[string]cargoPackage{}
	}
	pkg := cargoPackage{name: f.Name, deps: make(map[string]string)}
	for _, imp := range f.Imports {
		dest := imp.Path
		if dest != "@workspace" {
			dest = path.Join(path.Dir(p), dest, "Cargo.toml")
			if !safePath(dest) || r.files[dest] == nil {
				continue
			}
		}
		if old, exists := pkg.deps[imp.Name]; exists && old != dest {
			r.partial = true
			dest = ""
		}
		pkg.deps[imp.Name] = dest
	}
	r.cargo[p] = pkg
}

func (r *resolver) rustDependency(manifest, name string, test bool) (target, workspace string) {
	pkg := r.cargo[manifest]
	if name == pkg.name {
		return manifest, ""
	}
	target = pkg.deps["dependencies/"+name]
	if test && target == "" {
		target = pkg.deps["dev-dependencies/"+name]
	}
	if target != "@workspace" {
		return target, ""
	}
	for dir := path.Dir(manifest); ; dir = path.Dir(dir) {
		root := path.Join(dir, "Cargo.toml")
		if inherited := r.cargo[root].deps["workspace.dependencies/"+name]; inherited != "" && inherited != "@workspace" {
			return inherited, root
		}
		if dir == "." {
			break
		}
	}
	return "", ""
}
