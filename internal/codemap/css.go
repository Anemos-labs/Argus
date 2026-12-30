package codemap

import "strings"

func cssSpace(s string) string {
	for {
		s = strings.TrimLeft(s, markupSpace)
		if !strings.HasPrefix(s, "/*") {
			return s
		}
		_, s, _ = strings.Cut(s[2:], "*/")
	}
}

// Consume a prelude statement. A block starts the stylesheet's body, where
// @import is invalid. A quoted semicolon or a data URL is not a boundary.
func cssStatement(s string) (rule, rest string) {
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			n := strings.Index(s[i+2:], "*/")
			if n < 0 {
				return "", ""
			}
			i += n + 3
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth < 0 {
				return "", ""
			}
		case c == '{' && depth == 0:
			return "", ""
		case c == ';' && depth == 0:
			return s[:i], s[i+1:]
		}
	}
	if depth != 0 || quote != 0 {
		return "", ""
	}
	return s, ""
}

func cssImport(s string) string {
	s = cssSpace(s)
	url := len(s) >= 4 && strings.EqualFold(s[:4], "url(")
	if url {
		s = cssSpace(s[4:])
	}
	if s == "" {
		return ""
	}
	if s[0] == '"' || s[0] == '\'' {
		value, tail, ok := strings.Cut(s[1:], s[:1])
		if ok && (!url || strings.HasPrefix(cssSpace(tail), ")")) {
			return value
		}
	} else if url {
		value, _, ok := strings.Cut(s, ")")
		value = strings.TrimSpace(value)
		if ok && !strings.ContainsAny(value, markupSpace+"('\"") {
			return value
		}
	}
	return ""
}

func (f *file) parseCSS(s string) {
	s = strings.TrimPrefix(s, "\ufeff")
	for {
		s = cssSpace(s)
		if !strings.HasPrefix(s, "@") {
			return
		}
		rule, rest := cssStatement(s)
		name, tail := rule, ""
		if i := strings.IndexAny(rule, markupSpace+"/'\""); i >= 0 {
			name, tail = rule[:i], rule[i:]
		}
		switch strings.ToLower(name) {
		case "@import":
			f.asset(cssImport(tail), "style")
		case "@charset", "@layer":
		default:
			return
		}
		s = rest
	}
}
