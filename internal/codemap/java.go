package codemap

import (
	"path"
	"slices"
	"strings"
)

// Dotted names cover ordinary imports and qualified references. Member
// suffixes are resolved against the longest known top-level type.
func javaName(t []string, i int) (name string, next int) {
	if i >= len(t) || !symbol(t[i]) {
		return "", i
	}
	j := i + 1
	for j+1 < len(t) && t[j] == "." && (symbol(t[j+1]) || t[j+1] == "*") {
		j += 2
	}
	return strings.Join(t[i:j], ""), j
}

func (f *file) parseJava(src []byte) {
	t := f.sourceTokens(src, false)
	seen, declared := map[string]bool{}, map[string]bool{}
	depth := 0
	for i := 0; i < len(t); {
		w := t[i]
		switch w {
		case "{":
			depth++
		case "}":
			depth--
		case "package", "import":
			if depth != 0 {
				break
			}
			i++
			static := w == "import" && i < len(t) && t[i] == "static"
			if static {
				i++
			}
			name, end := javaName(t, i)
			if name == "" || end >= len(t) || t[end] != ";" {
				f.Partial = true
				continue
			}
			switch {
			case w == "package":
				if f.keep(name) {
					f.Name = strings.Clone(name)
				}
			case static:
				if dot := strings.LastIndexByte(name, '.'); dot > 0 {
					f.addImport(name[:dot], "static")
				}
			case strings.HasSuffix(name, ".*"):
				f.addImport(strings.TrimSuffix(name, ".*"), "wildcard")
			default:
				f.addImport(name, "")
			}
			i = end + 1
			continue
		case "class", "interface", "enum", "record":
			if depth == 0 && i+1 < len(t) && symbol(t[i+1]) && (i == 0 || t[i-1] != ".") {
				f.recordName(&f.Defs, declared, t[i+1])
				i += 2
				continue
			}
		default:
			if symbol(w) {
				name, end := javaName(t, i)
				if i > 0 && t[i-1] == "@" {
					switch t[end-1] {
					case "Test", "ParameterizedTest", "RepeatedTest", "TestFactory", "TestTemplate":
						f.Test = true
					}
				}
				// A simple name or static call uses the leading type. For a
				// qualified package reference, retain through the first type.
				for j := i; j < end; j += 2 {
					if capitalized(t[j]) {
						if j != end-1 {
							name = strings.Join(t[i:j+1], "")
						}
						f.recordName(&f.Uses, seen, name)
						break
					}
				}
				i = end
				continue
			}
		}
		i++
	}
	if depth != 0 {
		f.Partial = true
	}
	slices.Sort(f.Defs)
	slices.Sort(f.Uses)
}

type javaSymbol struct {
	project, name string
	test, global  bool
}

// Separate production and test source sets in each Maven or Gradle module.
// A conventional package suffix also gives standalone source roots a scope.
func javaProject(p, pkg string) string {
	full := "/" + p
	if i := strings.LastIndex(full, "/src/"); i >= 0 {
		return full[:i]
	}
	dir := path.Dir(full)
	if pkg != "" {
		dir = strings.TrimSuffix(dir, "/"+strings.ReplaceAll(pkg, ".", "/"))
	}
	return strings.TrimSuffix(dir, "/")
}

func javaTestSource(p string, f *file) bool {
	full := "/" + p
	return f.Test || strings.Contains(full, "/src/test/") || strings.Contains(full, "/src/integrationTest/") ||
		strings.Contains(full, "/src/testFixtures/") || strings.Contains(full, "/tests/")
}

func qualifyJava(pkg, name string) string {
	if pkg == "" {
		return name
	}
	return pkg + "." + name
}

func (r *resolver) javaFile(p string, f *file) {
	if r.java == nil {
		r.java = map[javaSymbol]string{}
	}
	register := func(key javaSymbol) {
		if _, exists := r.java[key]; exists {
			r.java[key] = ""
		} else {
			r.java[key] = p
		}
	}
	project, test := javaProject(p, f.Name), javaTestSource(p, f)
	for _, name := range f.Defs {
		q := qualifyJava(f.Name, name)
		register(javaSymbol{project: project, name: q, test: test})
		if !test && f.Name != "" {
			register(javaSymbol{name: q, global: true})
		}
	}
}

const maxJavaLookups = 2_000_000

func (r *resolver) javaEdges(p string, f *file, add func(string, string)) {
	project, test := javaProject(p, f.Name), javaTestSource(p, f)
	find := func(name string, global bool) (string, bool) {
		if r.javaLookups >= maxJavaLookups {
			r.partial = true
			return "", true
		}
		r.javaLookups++
		var to string
		var ok bool
		if test {
			to, ok = r.java[javaSymbol{project: project, name: name, test: true}]
		}
		if !ok {
			to, ok = r.java[javaSymbol{project: project, name: name}]
		}
		if !ok && global {
			to, ok = r.java[javaSymbol{name: name, global: true}]
		}
		if ok && to == "" {
			r.partial = true
		}
		return to, ok
	}
	explicit := make(map[string]bool)
	var wild []string
	for _, imp := range f.Imports {
		if r.javaLookups >= maxJavaLookups {
			r.partial = true
			return
		}
		if imp.Name == "wildcard" {
			if len(wild) < maxAliases {
				wild = append(wild, imp.Path)
			} else {
				r.partial = true
			}
			continue
		}
		if imp.Name == "" {
			explicit[imp.Path[strings.LastIndexByte(imp.Path, '.')+1:]] = true
		}
		// Nested type imports belong to the outer declaration's source.
		for q := imp.Path; q != ""; {
			if to, known := find(q, true); known {
				add(to, "imports")
				break
			}
			dot := strings.LastIndexByte(q, '.')
			if dot < 0 {
				break
			}
			q = q[:dot]
		}
	}
	for _, name := range f.Uses {
		if r.javaLookups >= maxJavaLookups {
			r.partial = true
			return
		}
		if explicit[name] {
			continue
		}
		if strings.Contains(name, ".") {
			to, _ := find(name, true)
			add(to, "uses")
			continue
		}
		if to, known := find(qualifyJava(f.Name, name), false); known {
			add(to, "uses")
			continue
		}
		var candidate string
		for _, pkg := range wild {
			to, known := find(qualifyJava(pkg, name), true)
			if !known {
				continue
			}
			if to == "" || candidate != "" && to != candidate {
				r.partial = true
				candidate = ""
				break
			}
			candidate = to
		}
		add(candidate, "imports")
	}
}
