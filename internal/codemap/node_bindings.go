package codemap

import (
	"path"
	"strings"
)

// Recognize only simple, module-level Node imports. Use the same lexer as
// normal imports, but never interpret the text of a string as punctuation.
type jsExpr []scriptToken

func (t jsExpr) starts(words ...string) bool {
	if len(words) > len(t) {
		return false
	}
	for i, w := range words {
		if t[i].literal || t[i].word != w {
			return false
		}
	}
	return true
}

func (t jsExpr) is(words ...string) bool {
	return len(t) == len(words) && t.starts(words...)
}

func (t jsExpr) name() bool {
	return len(t) > 0 && !t[0].literal && ident(t[0].word[0])
}

// group returns the comma-separated children and length of one balanced
// (...), [...] or {...}. Bound the lookahead and allocation per candidate,
// including on incomplete files. A trailing comma is fine, a hole is not.
func (t jsExpr) group(open string) ([]jsExpr, int) {
	if !t.starts(open) {
		return nil, 0
	}
	var close [32]byte
	var fields []jsExpr
	depth, start := 0, 1
	for i, tok := range t[:min(len(t), 512)] {
		if tok.literal {
			continue
		}
		switch tok.word {
		case "(", "{", "[":
			if depth == len(close) {
				return nil, 0
			}
			switch tok.word {
			case "(":
				close[depth] = ')'
			case "[":
				close[depth] = ']'
			case "{":
				close[depth] = '}'
			}
			depth++
		case ")", "}", "]":
			if depth == 0 || tok.word[0] != close[depth-1] {
				return nil, 0
			}
			depth--
			if depth == 0 {
				if i > start {
					fields = append(fields, t[start:i])
				}
				return fields, i + 1
			}
		case ",":
			if depth == 1 {
				if start == i {
					return nil, 0
				}
				fields = append(fields, t[start:i])
				start = i + 1
			}
		}
	}
	return nil, 0
}

type nodeBindings map[string]string // local name -> built-in module or module.member

// Consume a complete declaration, never a property or function obtained by
// chaining a different expression onto require().
func (b nodeBindings) declare(t jsExpr) int {
	common := t.starts("const")
	if !common && !t.starts("import") {
		return 0
	}
	names := t[1:]
	members, n := names.group("{")
	if n == 0 {
		if !common && names.starts("*", "as") {
			names = names[2:]
		}
		if !names.name() {
			return 0
		}
		n = 1
	}
	rest := names[n:]
	sep := "as"
	var specifier string
	if common {
		if len(rest) < 5 || !rest.starts("=", "require", "(") || !rest[3].literal || !rest[4:].starts(")") {
			return 0
		}
		if len(rest) > 5 && !rest[5:].starts(";") && !rest[5:].name() {
			return 0
		}
		sep, specifier, rest = ":", rest[3].word, rest[5:]
	} else {
		if len(rest) < 2 || !rest.starts("from") || !rest[1].literal {
			return 0
		}
		specifier, rest = rest[1].word, rest[2:]
	}
	module := strings.TrimPrefix(specifier, "node:")
	switch module {
	case "child_process", "worker_threads", "path", "url", "process":
	default:
		return 0
	}
	if n == 1 {
		b[names[0].word] = module
	}
	for _, m := range members {
		if m.name() && (len(m) == 1 || len(m) == 3 && m[1:].starts(sep) && m[2:].name()) {
			b[m[len(m)-1].word] = module + "." + m[0].word
		}
	}
	return len(t) - len(rest)
}

func (b nodeBindings) callee(t jsExpr) (string, int) {
	if !t.name() {
		return "", 0
	}
	target := b[t[0].word]
	if target == "" {
		return "", 0
	}
	if t[1:].starts("(") {
		return target, 1
	}
	if len(t) >= 4 && t[1:].starts(".") && t[2:].name() && t[3:].starts("(") {
		return target + "." + t[2].word, 3
	}
	return "", 0
}

// Recognize __dirname as a value in cwd or as the first argument to a call.
// The same syntax inside a parameter list or destructuring can bind a new
// local directory. In that case skip directory-based suggestions.
func (t jsExpr) dirValue(i int) bool {
	if i < 2 || !(t[i-2].word == "cwd" && t[i-1:].starts(":") || t[i-2:].name() && t[i-1:].starts("(")) {
		return false
	}
	depth := 0
	for j := i + 1; j < min(len(t), i+512); j++ {
		if t[j].literal {
			continue
		}
		switch t[j].word {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
				continue
			}
			rest := t[j+1:]
			if rest.starts("=") || rest.starts("{") || rest.starts(":") {
				return false
			}
			if t[j].word == ")" {
				return true
			}
		case ";":
			if depth == 0 {
				return false
			}
		case "=":
			if j == i+1 {
				return false
			}
		}
	}
	return false
}

// Discard a binding on a possible shadow, assignment or indirect use.
// This deliberately ignores some real calls instead of inferring scopes.
func nodeImports(name string, t jsExpr) nodeBindings {
	b := nodeBindings{"process": "process", "URL": "url.URL", "require": "require", "__dirname": "__dirname"}
	seen := make([]bool, len(t))
	ext := path.Ext(name)
	esm := ext == ".mjs" || ext == ".mts"
	common := ext == ".cjs" || ext == ".cts"
	depth := 0
	for i := 0; i < len(t); i++ {
		if t[i].literal {
			continue
		}
		switch t[i].word {
		case "(", "{", "[":
			depth++
		case ")", "}", "]":
			depth--
		case "import", "const":
			if depth != 0 || common && t[i].word == "import" {
				continue
			}
			if esm && t[i].word == "const" {
				continue
			}
			n := b.declare(t[i:])
			for j := range n {
				seen[i+j] = true
			}
			if n > 0 {
				i += n - 1
			}
		}
	}
	if depth != 0 {
		return nil
	}
	for i, token := range t {
		if token.openTemplate || common && t[i:].starts("import", ".", "meta") {
			return nil
		}
		if seen[i] || token.literal || i > 0 && t[i-1:].starts(".") {
			continue
		}
		local := token.word
		target := b[local]
		if target == "" {
			continue
		}
		next := t[i+1:]
		valid := false
		switch target {
		case "process":
			valid = next.starts(".") && !next.starts(".", "execPath", "=")
		case "__dirname":
			valid = t.dirValue(i)
		default:
			_, n := b.callee(t[i:])
			valid = n > 0 && (i == 0 || !t[i-1:].starts("function"))
		}
		if !valid {
			delete(b, local)
		}
	}
	if b["require"] != "require" {
		return nil
	}
	if esm {
		delete(b, "__dirname")
	}
	return b
}
