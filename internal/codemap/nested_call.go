package codemap

import (
	"bytes"
	"path"
	"strings"
	"unicode/utf8"
)

const maxNestedBytes = 4096

// nestedCallerInput recognizes a narrow syntax hint, never a runtime call
// graph. It receives a complete filtered file and has no filesystem access.
func nestedCallerInput(src []byte, caller, target, helper string) bool {
	if len(src) == 0 || len(src) > maxNestedBytes || !utf8.Valid(src) || !nestedPaths(caller, target, helper) {
		return false
	}
	for i, c := range src {
		if c < ' ' && c != '\n' && c != '\t' && !(c == '\r' && i+1 < len(src) && src[i+1] == '\n') {
			return false
		}
	}
	ext := path.Ext(caller)
	python := ext == ".py"
	// The script lexer deliberately omits template substitutions. Nested
	// templates and regular expressions are outside this hint's grammar.
	if !python && bytes.IndexByte(src, '`') >= 0 {
		return false
	}
	var f file
	tokens := f.tokens(src, python)
	if f.Partial {
		return false
	}
	var outer, inner string
	// Require two simple module-level imports before any executable code.
	for i := range 2 {
		for len(tokens) > 0 && !tokens[0].literal && tokens[0].word == "\n" {
			tokens = tokens[1:]
		}
		if i == 0 && python && len(tokens) > 1 && tokens[0].literal && tokens[1].word == "\n" {
			tokens = tokens[2:] // optional module docstring
			for len(tokens) > 0 && tokens[0].word == "\n" {
				tokens = tokens[1:]
			}
		}
		spec, name, n := nestedImport(tokens, python)
		if n == 0 {
			return false
		}
		switch {
		case nestedModule(spec, caller, target, ext):
			outer = name
		case nestedModule(spec, caller, helper, ext):
			inner = name
		default:
			return false
		}
		tokens = tokens[n:]
	}
	if outer == "" || inner == "" || outer == inner {
		return false
	}
	// A second use of either name could be a binding, a parameter or an
	// unrelated invocation. Avoid guessing about scopes and reassignment.
	call, uses := -1, 0
	var stack []string
	for i, tok := range tokens {
		if tok.literal {
			// Interpolated Python strings can hide expressions that rebind
			// an import. The script lexer treats the whole string as opaque.
			if python && i > 0 {
				switch strings.ToLower(tokens[i-1].word) {
				case "f", "fr", "rf", "t", "tr", "rt":
					return false
				}
			}
			continue
		}
		for j := range len(tok.word) {
			if tok.word[j] >= utf8.RuneSelf {
				return false // no normalized or escaped identifier guessing
			}
		}
		switch tok.word {
		case "import", "from", "as", "require", "eval", "exec", "__import__", "globals", "locals",
			"vars", "global", "nonlocal", "del", "with", "lambda", "case", "Function", "/", "\\":
			return false
		case outer:
			if call != -1 {
				return false
			}
			call = i
		case inner:
			uses++
		case "(", "[", "{":
			stack = append(stack, tok.word)
		case ")", "]", "}":
			if len(stack) == 0 || !strings.Contains("() [] {}", stack[len(stack)-1]+tok.word) {
				return false
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) != 0 || call < 0 || uses != 1 || call+1 >= len(tokens) || tokens[call+1].word != "(" {
		return false
	}
	if call > 0 {
		if tokens[call-1].literal {
			return false
		}
		switch tokens[call-1].word {
		case "return", "=", "(", "[", "{", ":", ",", ";":
		case "\n":
			i := call - 1
			for i > 0 && tokens[i].word == "\n" {
				i--
			}
			if tokens[i].word == "." {
				return false
			}
		case ">":
			if python || call < 2 || tokens[call-2].literal || tokens[call-2].word != "=" {
				return false
			}
		default:
			return false
		}
	}
	return nestedArgs(tokens[call+1:], inner, python) > 0
}

func nestedName(s string) bool {
	if len(s) == 0 || s[0] >= '0' && s[0] <= '9' {
		return false
	}
	for i := range len(s) {
		if s[i] >= 128 || s[i] == '$' || !ident(s[i]) {
			return false
		}
	}
	return true
}

// Reject keywords instead of mistaking control flow for a function call.
func nestedBinding(s string) bool {
	switch s {
	case "False", "None", "True", "and", "as", "assert", "async", "await", "break", "class",
		"continue", "def", "del", "elif", "else", "except", "finally", "for", "from", "global",
		"if", "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return",
		"try", "while", "with", "yield", "case", "catch", "const", "debugger", "default", "delete",
		"do", "enum", "export", "extends", "false", "function", "implements", "instanceof", "interface",
		"let", "new", "null", "package", "private", "protected", "public", "static", "super", "switch",
		"this", "throw", "true", "typeof", "var", "void":
		return false
	}
	return nestedName(s)
}

func nestedPaths(caller, target, helper string) bool {
	if !safePath(caller) || !safePath(target) || !safePath(helper) ||
		strings.EqualFold(caller, target) || strings.EqualFold(caller, helper) || strings.EqualFold(target, helper) {
		return false
	}
	ext, dir := path.Ext(caller), path.Dir(target)
	if ext != ".py" && ext != ".js" && ext != ".ts" ||
		path.Dir(helper) != dir || path.Dir(caller) != dir && path.Dir(caller) != "." {
		return false
	}
	for _, p := range []string{caller, target, helper} {
		if excluded(p) || strings.Contains(p, ":") || path.Ext(p) != ext ||
			!nestedName(strings.TrimSuffix(path.Base(p), ext)) {
			return false
		}
	}
	if dir != "." {
		for part := range strings.SplitSeq(dir, "/") {
			if !nestedName(part) {
				return false
			}
		}
	}
	return true
}

func nestedModule(spec, caller, source, ext string) bool {
	sameDir := path.Dir(caller) == path.Dir(source)
	stem := strings.TrimSuffix(path.Base(source), ext)
	if ext != ".py" {
		if sameDir {
			source = path.Base(source)
		}
		return spec == "./"+strings.TrimSuffix(source, ext) || spec == "./"+source
	}
	return stem != "__init__" && (sameDir && spec == "."+stem ||
		spec == strings.ReplaceAll(strings.TrimSuffix(source, ext), "/", "."))
}

// Return the exact module spelling, one imported binding and consumed tokens.
func nestedImport(t []scriptToken, python bool) (string, string, int) {
	if python {
		if len(t) < 5 || t[0].word != "from" {
			return "", "", 0
		}
		i := 1
		var spec strings.Builder
		if t[i].word == "." {
			spec.WriteByte('.')
			i++
		}
		for i < len(t) && nestedBinding(t[i].word) {
			spec.WriteString(t[i].word)
			i++
			if i >= len(t) || t[i].word != "." {
				break
			}
			spec.WriteByte('.')
			i++
		}
		if i+2 < len(t) && t[i].word == "import" && nestedBinding(t[i+1].word) && t[i+2].word == "\n" {
			return spec.String(), t[i+1].word, i + 3
		}
	} else if len(t) >= 6 && t[0].word == "import" && t[1].word == "{" && nestedBinding(t[2].word) &&
		t[3].word == "}" && t[4].word == "from" && t[5].literal {
		for _, tok := range t[:5] {
			if tok.literal {
				return "", "", 0
			}
		}
		n := 6
		if n < len(t) {
			if t[n].literal {
				return "", "", 0
			}
			if t[n].word == ";" {
				n++
			} else if !nestedName(t[n].word) {
				return "", "", 0 // no computed module specifiers
			}
		}
		return t[5].word, t[2].word, n
	}
	return "", "", 0
}

func nestedValue(tok scriptToken, python bool) bool {
	if tok.literal || nestedBinding(tok.word) || strings.Trim(tok.word, "0123456789") == "" {
		return true
	}
	if python {
		return tok.word == "True" || tok.word == "False" || tok.word == "None"
	}
	return tok.word == "true" || tok.word == "false" || tok.word == "null" || tok.word == "this"
}

// Accept a complete argument of the form helper(simple, ...). Only the
// outer list may contain that call, so wrappers, spreads and expressions
// involving its return value cannot look like a direct input.
func nestedArgs(t []scriptToken, helper string, python bool) int {
	if len(t) == 0 || t[0].word != "(" || t[0].literal {
		return 0
	}
	seen := helper == ""
	var keywords map[string]bool
	for i := 1; i < len(t); {
		if !t[i].literal && t[i].word == "\n" {
			i++
			continue
		}
		if t[i].word == ")" && !t[i].literal && seen {
			return i + 1
		}
		if python && i+2 < len(t) && nestedBinding(t[i].word) && t[i+1].word == "=" {
			if keywords == nil {
				keywords = make(map[string]bool)
			}
			if keywords[t[i].word] {
				return 0
			}
			keywords[t[i].word] = true
			i += 2
		} else if keywords != nil {
			return 0
		}
		if !seen && !t[i].literal && t[i].word == helper {
			n := nestedArgs(t[i+1:], "", python)
			if n == 0 {
				return 0
			}
			i += n + 1
			seen = true
		} else {
			if !nestedValue(t[i], python) {
				return 0
			}
			i++
			for i+1 < len(t) && t[i].word == "." && !t[i].literal && nestedName(t[i+1].word) && !t[i+1].literal {
				i += 2
			}
		}
		for i < len(t) && !t[i].literal && t[i].word == "\n" {
			i++
		}
		if i == len(t) || t[i].literal || t[i].word != "," && t[i].word != ")" {
			return 0
		}
		if t[i].word == "," {
			i++
		}
	}
	return 0
}
