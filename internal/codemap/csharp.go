package codemap

import (
	"bytes"
	"slices"
	"strings"
)

// A verbatim C# string doubles embedded quotes. A raw string closes with
// the same number of quotes that opened it. Neither interprets backslashes.
func csString(s string) int {
	if s[0] == '@' {
		for i := 2; i < len(s); i++ {
			if s[i] == '"' {
				if i+1 == len(s) || s[i+1] != '"' {
					return i + 1
				}
				i++
			}
		}
		return 0
	}
	n := 3
	for n < len(s) && s[n] == '"' {
		n++
	}
	if end := strings.Index(s[n:], s[:n]); end >= 0 {
		return 2*n + end
	}
	return 0
}

// Skip simple interpolation. Nested literals, comments and raw interpolated
// strings require a compiler-aware scanner. Stop instead of guessing their end.
func csInterpolatedString(s string) int {
	start, verbatim := 2, false
	switch {
	case strings.HasPrefix(s, "@$\""), strings.HasPrefix(s, "$@\""):
		start, verbatim = 3, true
	case !strings.HasPrefix(s, "$\"") || strings.HasPrefix(s, "$\"\"\""):
		return 0
	}
	depth := 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '{':
			if depth == 0 && i+1 < len(s) && s[i+1] == '{' {
				i++
			} else {
				depth++
			}
		case '}':
			if depth > 0 {
				depth--
			}
		case '/', '\'':
			if depth > 0 && (s[i] == '\'' || strings.HasPrefix(s[i:], "//") || strings.HasPrefix(s[i:], "/*")) {
				return 0
			}
		case '\\':
			if depth == 0 && !verbatim {
				i++
			}
		case '"':
			if depth > 0 {
				return 0
			}
			if verbatim && i+1 < len(s) && s[i+1] == '"' {
				i++
				continue
			}
			return i + 1
		}
	}
	return 0
}

func csName(tokens []string, i int) (string, int) {
	if i+2 < len(tokens) && tokens[i] == "global" && tokens[i+1] == ":" && tokens[i+2] == ":" {
		i += 3
	}
	return dottedName(tokens, i)
}

func (f *file) csUsing(t []string, i int) int {
	alias := ""
	if i < len(t) && t[i] == "static" {
		alias = "static"
		i++
	} else if i+1 < len(t) && symbol(t[i]) && t[i+1] == "=" {
		alias = t[i]
		i += 2
	}
	name, end := csName(t, i)
	if name == "" || end >= len(t) || t[end] != ";" || strings.HasSuffix(name, ".*") {
		// A top-level using statement or declaration is not an import.
		f.Partial = true
		return i
	}
	f.addImport(name, alias)
	return end + 1
}

func csTestAttribute(name string) bool {
	switch strings.TrimSuffix(name, "Attribute") {
	case "Fact", "Theory", "Test", "TestFixture", "TestCase", "TestCaseSource", "TestClass", "TestMethod", "DataTestMethod":
		return true
	}
	return false
}

func csPublic(t []string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch t[j] {
		case "public":
			return true
		case "partial", "abstract", "readonly", "static", "unsafe", "sealed", "ref":
		default:
			return false
		}
	}
	return false
}

// Avoid an edge just because a method, property or field happens to share
// a type's name. Recognize ordinary declaration positions, type arguments,
// casts and base lists in addition to qualified names.
func csTypeUse(t []string, i, end int) bool {
	if i > 0 && t[i-1] == "." {
		return false
	}
	if end > i+1 {
		return true
	}
	if !capitalized(t[i]) {
		return false
	}
	if i > 0 {
		switch t[i-1] {
		case "new", "as", "is", ":", "<", ",", "[":
			return true
		case "(":
			if end < len(t) && t[end] == ")" {
				return true
			}
		}
	}
	return end < len(t) && (symbol(t[end]) || t[end] == "<" || t[end] == "?" || t[end] == "[")
}

// Keep a single file-scoped or block namespace per source unit. Top-level
// types are project-local unless explicitly declared public.
func (f *file) parseCSharp(src []byte) {
	t := f.sourceTokens(bytes.TrimPrefix(src, []byte("\xef\xbb\xbf")), "C#")
	declared, used := map[string]bool{}, map[string]bool{}
	depth, scope := 0, 0
	for i := 0; i < len(t); {
		w := t[i]
		switch w {
		case "{":
			depth++
		case "}":
			depth--
			if depth < 0 || depth < scope && i+1 < len(t) {
				f.Partial = true
				return
			}
		case "namespace":
			name, end := csName(t, i+1)
			if depth != 0 || f.Name != "" || len(declared) != 0 || !f.keep(name) ||
				end >= len(t) || t[end] != "{" && t[end] != ";" {
				f.Partial = true
				return
			}
			f.Name = strings.Clone(name)
			if t[end] == "{" {
				depth, scope = 1, 1
			}
			i = end + 1
			continue
		case "using":
			if depth == scope {
				if i > 0 && t[i-1] == "global" {
					// Global imports also affect other files in this project.
					f.Partial = true
				}
				i = f.csUsing(t, i+1)
				continue
			}
		case "class", "struct", "record", "enum", "interface":
			if depth == scope {
				j := i + 1
				if w == "record" && j < len(t) && (t[j] == "struct" || t[j] == "class") {
					j++
				}
				if j < len(t) && symbol(t[j]) {
					dst := &f.Local
					if csPublic(t, i) {
						dst = &f.Defs
					}
					f.recordName(dst, declared, t[j])
					i = j + 1
					continue
				}
			}
		default:
			if symbol(w) {
				name, end := csName(t, i)
				if name == "" {
					f.Partial = true
					return
				}
				attr := i > 0 && t[i-1] == "["
				if attr && csTestAttribute(t[end-1]) {
					f.Test = true
				}
				if csTypeUse(t, i, end) {
					if w == "global" && i+2 < end && t[i+1] == ":" {
						name = "global::" + name
					}
					f.recordName(&f.Uses, used, name)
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
	slices.Sort(f.Local)
	slices.Sort(f.Uses)
}
