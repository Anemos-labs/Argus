package codemap

import (
	"slices"
	"strings"
)

const maxRustDepth = 32

// Rust references are stored as identifiers separated by slashes. These are
// virtual module paths. They are never passed to the OS or to Cargo.
func (f *file) parseRust(src []byte) {
	t := f.sourceTokens(src, "Rust")
	defs, uses := map[string]bool{}, map[string]bool{}
	define := func(name string) { f.recordName(&f.Defs, defs, name) }
	depth := 0
	var inline []string
	var levels []int
	customPath := false
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case "{":
			depth++
		case "}":
			if len(levels) > 0 && levels[len(levels)-1] == depth {
				inline = inline[:len(inline)-1]
				levels = levels[:len(levels)-1]
			}
			depth--
		case "#":
			if i+2 >= len(t) || t[i+1] != "[" {
				continue
			}
			if t[i+2] == "path" {
				customPath = true
				f.Partial = true
			}
			j := i + 2
			for j+2 < len(t) && t[j+1] == "::" && symbol(t[j+2]) {
				j += 2
			}
			if t[j] == "test" {
				f.Test = true
			}
		case "mod":
			if i+2 >= len(t) || !symbol(t[i+1]) {
				f.Partial = true
				continue
			}
			name := t[i+1]
			if customPath {
				customPath = false
				continue
			}
			if t[i+2] == ";" {
				if depth == 0 {
					define("mod/" + name)
				}
				f.addImport(rustRelative("self/"+name, inline), "mod")
			} else if t[i+2] == "{" {
				if depth == 0 {
					define(name)
				}
				if len(inline) >= maxRustDepth {
					f.Partial = true
					continue
				}
				inline = append(inline, name)
				levels = append(levels, depth+1)
			}
		case "use":
			j := i + 1
			for j < len(t) && t[j] != ";" {
				j++
			}
			pub := i > 0 && t[i-1] == "pub"
			if j == len(t) || !rustUse(t[i+1:j], func(spec, alias string) {
				if pub && depth == 0 && alias != "" && alias != "_" {
					define(alias)
				}
				f.addImport(rustRelative(spec, inline), "use/"+alias)
			}) {
				f.Partial = true
			}
			i = j
		case "struct", "enum", "trait", "fn", "type", "const", "static", "union":
			if depth == 0 && i+1 < len(t) && symbol(t[i+1]) && t[i+1] != "fn" {
				define(t[i+1])
			}
		default:
			if !symbol(t[i]) || i+2 >= len(t) || t[i+1] != "::" || !symbol(t[i+2]) {
				continue
			}
			j := i + 2
			for j+2 < len(t) && t[j+1] == "::" && symbol(t[j+2]) {
				j += 2
			}
			spec := strings.Join(t[i:j+1], "")
			spec = strings.ReplaceAll(spec, "::", "/")
			if len(spec) <= maxPathBytes {
				f.recordName(&f.Uses, uses, rustRelative(spec, inline))
			} else {
				f.Partial = true
			}
			i = j
		}
	}
	if depth != 0 {
		f.Partial = true
	}
	slices.Sort(f.Defs)
	slices.Sort(f.Uses)
}

// Translate self and super in an inline module to the owning file's scope.
func rustRelative(spec string, inline []string) string {
	// Reject overlong inline prefixes before concatenating them repeatedly.
	length := len(spec)
	for _, part := range inline {
		length += len(part) + 1
		if length > maxPathBytes {
			return ""
		}
	}
	if len(inline) == 0 {
		return spec
	}
	head, tail, _ := strings.Cut(spec, "/")
	if head != "self" && head != "super" {
		return spec
	}
	if head == "super" {
		for len(inline) > 0 {
			inline = inline[:len(inline)-1]
			if !strings.HasPrefix(tail, "super/") {
				break
			}
			tail = strings.TrimPrefix(tail, "super/")
			if len(inline) == 0 {
				return "super/" + tail
			}
		}
	}
	result := "self"
	if len(inline) > 0 {
		result += "/" + strings.Join(inline, "/")
	}
	if tail != "" {
		result += "/" + tail
	}
	return result
}

// Flatten grouped imports with a bounded stack. Preserve aliases so a call
// through a renamed module can resolve more precisely than its import alone.
func rustUse(t []string, visit func(spec, alias string)) bool {
	var prefixes []string
	spec, alias := "", ""
	leaf := false
	finish := func() {
		if leaf {
			spec = strings.TrimSuffix(spec, "/self")
			if alias == "" && !strings.HasSuffix(spec, "*") {
				alias = spec[strings.LastIndexByte(spec, '/')+1:]
			}
			visit(spec, alias)
		}
		spec, alias, leaf = "", "", false
		if len(prefixes) > 0 {
			spec = prefixes[len(prefixes)-1]
		}
	}
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case "::":
		case "{":
			if len(prefixes) >= maxRustDepth {
				return false
			}
			prefixes = append(prefixes, spec)
			leaf = false
		case ",":
			finish()
		case "}":
			if len(prefixes) == 0 {
				return false
			}
			finish()
			prefixes = prefixes[:len(prefixes)-1]
			finish()
		case "as":
			if i+1 == len(t) || !symbol(t[i+1]) {
				return false
			}
			i++
			alias = t[i]
		default:
			if !symbol(t[i]) && t[i] != "*" {
				return false
			}
			if spec != "" {
				spec += "/"
			}
			spec += t[i]
			if len(spec) > maxPathBytes {
				return false
			}
			leaf = true
		}
	}
	finish()
	return len(prefixes) == 0
}
