package codemap

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxSourceTokens = 64 << 10

// sourceTokens recognizes identifiers and punctuation needed for Java, C#
// and Rust references. Strings, text blocks, character literals, comments
// and Rust lifetimes cannot introduce declarations or references.
func (f *file) sourceTokens(src []byte, language string) []string {
	rust, cs := language == "Rust", language == "C#"
	s := string(src)
	var out []string
	for i := 0; i < len(s); {
		if len(out) >= maxSourceTokens {
			f.Partial = true
			break
		}
		c := s[i]
		switch {
		case c <= ' ':
			i++
		case strings.HasPrefix(s[i:], "//"):
			n := strings.IndexByte(s[i:], '\n')
			if n < 0 {
				return out
			}
			i += n + 1
		case strings.HasPrefix(s[i:], "/*"):
			i += 2
			depth := 1
			for i < len(s) && depth > 0 {
				switch {
				case rust && strings.HasPrefix(s[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(s[i:], "*/"):
					depth--
					i += 2
				default:
					i++
				}
			}
			if depth != 0 {
				f.Partial = true
			}
		case cs && c == '#':
			line, _, _ := strings.Cut(s[i:], "\n")
			fields := strings.Fields(line[1:])
			if len(fields) > 0 {
				switch fields[0] {
				case "region", "endregion", "nullable", "pragma", "line":
				default:
					// Never combine mutually exclusive compilation branches.
					f.Partial = true
					return out
				}
			}
			i += len(line)
		case cs && (c == '$' || strings.HasPrefix(s[i:], "@$")):
			// Omit expression holes without treating their text as source.
			f.Partial = true
			n := csInterpolatedString(s[i:])
			if n == 0 {
				return out
			}
			out = append(out, "")
			i += n
		case cs && (strings.HasPrefix(s[i:], "@\"") || strings.HasPrefix(s[i:], "\"\"\"")):
			n := csString(s[i:])
			if n == 0 {
				f.Partial = true
				return out
			}
			out = append(out, "")
			i += n
		case rust && (c == 'r' || c == 'b') && rustRawPrefix(s[i:]) > 0:
			n := rustRawPrefix(s[i:])
			quote := i + n - 1
			closing := "\"" + strings.TrimPrefix(strings.TrimPrefix(s[i:quote], "b"), "r")
			match := strings.Index(s[quote+1:], closing)
			if match < 0 {
				f.Partial = true
				return out
			}
			out = append(out, "")
			i = quote + 1 + match + len(closing)
		case rust && c == '\'' && rustLifetime(s[i+1:]):
			// A lifetime such as 'a or 'static has no closing quote.
			i++
			for i < len(s) && ident(s[i]) {
				i++
			}
		case c == '"' || c == '\'':
			end := s[i : i+1]
			if !rust && strings.HasPrefix(s[i:], "\"\"\"") {
				end = "\"\"\""
			}
			i += len(end)
			for i < len(s) && !strings.HasPrefix(s[i:], end) {
				if s[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(s) {
				f.Partial = true
				return out
			}
			i += len(end)
			out = append(out, "")
		case rust && strings.HasPrefix(s[i:], "::"):
			out = append(out, "::")
			i += 2
		default:
			if rust && strings.HasPrefix(s[i:], "r#") && i+2 < len(s) && ident(s[i+2]) {
				i += 2 // raw identifier
			}
			start := i
			i++
			if ident(s[start]) {
				for i < len(s) && ident(s[i]) {
					i++
				}
			}
			out = append(out, s[start:i])
		}
	}
	return out
}

// Both Java and C# use dotted names for imports and qualified references.
func dottedName(t []string, i int) (name string, next int) {
	if i >= len(t) || !symbol(t[i]) {
		return "", i
	}
	j := i + 1
	for j+1 < len(t) && t[j] == "." && (symbol(t[j+1]) || t[j+1] == "*") {
		j += 2
	}
	return strings.Join(t[i:j], ""), j
}

func qualifiedType(pkg, name string) string {
	if pkg == "" {
		return name
	}
	return pkg + "." + name
}

func rustLifetime(s string) bool {
	if s == "" || !ident(s[0]) {
		return false
	}
	_, width := utf8.DecodeRuneInString(s)
	return len(s) == width || s[width] != '\''
}

func rustRawPrefix(s string) int {
	i := 0
	if s[0] == 'b' {
		i++
	}
	if i >= len(s) || s[i] != 'r' {
		return 0
	}
	i++
	for i < len(s) && s[i] == '#' {
		i++
	}
	if i < len(s) && s[i] == '"' {
		return i + 1
	}
	return 0
}

func symbol(s string) bool {
	if s == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(s)
	return first == '_' || first == '$' || unicode.IsLetter(first)
}

func capitalized(s string) bool {
	c, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(c)
}

func (f *file) recordName(names *[]string, seen map[string]bool, s string) {
	if !seen[s] && f.keep(s) {
		s = strings.Clone(s)
		seen[s] = true
		*names = append(*names, s)
	}
}
