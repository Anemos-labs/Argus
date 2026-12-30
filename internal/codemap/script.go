package codemap

import (
	"encoding/json"
	"slices"
	"strings"
)

// scriptToken distinguishes quoted specifiers from keywords. The small lexer
// handles static references only. It never executes project code, resolves remote
// packages or assumes a dynamic expression produces a particular file.
type scriptToken struct {
	word         string
	offset       int32 // byte position of a name or punctuation token
	literal      bool
	openTemplate bool // a backtick inside a substitution may start another string
}

func ident(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
		c >= '0' && c <= '9' || c == '_' || c == '$' || c >= 128
}

// A slash following a value, member, call or postfix operator is division.
// Only consume a pattern where a new expression can start. In particular,
// leave the slash in a JSX closing tag alone.
func jsRegexpStart(t []scriptToken) bool {
	n := len(t)
	if n == 0 {
		return true
	}
	last := t[n-1]
	if last.literal {
		return false
	}
	switch last.word {
	case "(", "[", "{", ",", ";", ":", "?", "=", "!", "~", "&", "|", "^", "*", "%", "/", ">":
		return true
	case "+", "-":
		return n < 2 || t[n-2].word != last.word
	case "return", "throw", "case", "yield", "await", "void", "typeof", "delete", "in", "instanceof", "default", "else", "do":
		return n < 2 || t[n-2].word != "."
	}
	return false
}

// Scan only to the closing delimiter. Quotes and comment markers inside a
// pattern have no meaning to the import lexer. Never retain the pattern.
func jsRegexpEnd(s string, start int) int {
	escaped, class := false, false
	for offset, c := range s[start+1:] {
		switch {
		case c == '\n' || c == '\r' || c == '\u2028' || c == '\u2029':
			return -1
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			end := start + offset + 2
			for end < len(s) && ident(s[end]) {
				end++
			}
			return end
		}
	}
	return -1
}

func (f *file) tokens(src []byte, python bool) []scriptToken {
	s := string(src)
	var tokens []scriptToken
	regexpEnd := -1
	for i := 0; i < len(s); {
		if len(tokens) >= 64<<10 {
			f.Partial = true
			break
		}
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || !python && c == '\n':
			i++
			continue
		case python && c == '\\' && strings.HasPrefix(s[i:], "\\\n"):
			i += 2
			continue
		case python && c == '#' || !python && strings.HasPrefix(s[i:], "//"):
			if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
				i += n
			} else {
				i = len(s)
			}
			continue
		case !python && strings.HasPrefix(s[i:], "/*"):
			n := strings.Index(s[i+2:], "*/")
			if n < 0 {
				f.Partial = true
				return tokens
			}
			i += n + 4
			continue
		case !python && c == '/' && len(tokens) != regexpEnd && jsRegexpStart(tokens):
			i = jsRegexpEnd(s, i)
			if i < 0 {
				f.Partial = true
				return tokens
			}
			// Keep the slash marker so the stricter nested-call grammar
			// still rejects regular expressions. The next slash is division.
			tokens = append(tokens, scriptToken{word: "/"})
			regexpEnd = len(tokens)
		case c == '\'' || c == '"' || !python && c == 96:
			quotes := 1
			if python && i+2 < len(s) && s[i+1] == c && s[i+2] == c {
				quotes = 3
			}
			i += quotes
			start := i
			plain := !python && c != 96
			for i < len(s) {
				if s[i] == '\\' {
					plain = false
					i += 2
					continue
				}
				if s[i] == c && (quotes == 1 || i+2 < len(s) && s[i+1] == c && s[i+2] == c) {
					break
				}
				i++
			}
			if i >= len(s) {
				f.Partial = true
				return tokens
			}
			lit := ""
			if plain {
				lit = s[start:i]
			}
			text := s[start:i]
			tokens = append(tokens, scriptToken{word: lit, literal: true,
				openTemplate: c == 96 && strings.LastIndex(text, "${") > strings.LastIndexByte(text, '}')})
			i += quotes
		default:
			start := i
			i++
			if ident(c) {
				for i < len(s) && ident(s[i]) {
					i++
				}
			}
			tokens = append(tokens, scriptToken{word: s[start:i], offset: int32(start)})
		}
	}
	return tokens
}

func (f *file) parseJS(src []byte) []scriptToken {
	t := f.tokens(src, false)
	runner, declaration := false, false
	add := func(module string, reexport bool) {
		if relativeImport(module) {
			module, _, _ = strings.Cut(module, "#")
		}
		// Recognize only known runner names before addImport drops URI
		// schemes (including node:test). No URI becomes a graph link.
		if !reexport {
			switch module {
			case "node:test", "@playwright/test", "playwright/test", "@jest/globals", "vitest", "bun:test":
				runner = true
			}
		}
		f.addImport(module, "")
	}
	for i, tok := range t {
		if tok.literal || i+1 >= len(t) || i > 0 && t[i-1].word == "." {
			continue
		}
		switch tok.word {
		case "require", "import", "export":
		case "test", "it", "describe", "suite":
			if !t[i+1].literal && t[i+1].word == "(" {
				declaration = true
			}
			continue
		default:
			continue
		}
		next := t[i+1]
		if tok.word == "import" && next.literal {
			if next.word != "" {
				add(next.word, false)
			}
			continue
		}
		if next.word == "(" && tok.word != "export" {
			if i+3 < len(t) && t[i+2].literal && t[i+2].word != "" && (t[i+3].word == ")" || t[i+3].word == ",") {
				add(t[i+2].word, false)
			}
			continue
		}
		if tok.word == "require" || next.word == "." {
			continue
		}
		// A bounded lookahead covers multiline import/export lists.
		for j := i + 1; j+1 < len(t) && j <= i+512; j++ {
			w := t[j].word
			if t[j].literal || w == ";" || w == "import" || w == "export" {
				break
			}
			if w == "from" && t[j+1].literal {
				if t[j+1].word != "" {
					add(t[j+1].word, tok.word == "export")
				}
				break
			}
		}
	}
	f.Test = runner && declaration
	return t
}

func (f *file) parsePython(src []byte) {
	t := f.tokens(src, true)
	start, depth := 0, 0
	for i, tok := range t {
		switch tok.word {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth = max(depth-1, 0)
		case ";", "\n", ":":
			if depth == 0 {
				f.pythonStatement(t[start:i])
				start = i + 1
			}
		}
	}
	f.pythonStatement(t[start:])
}

func (f *file) pythonStatement(stmt []scriptToken) {
	if len(stmt) < 2 || stmt[0].word != "from" && stmt[0].word != "import" {
		return
	}
	i := 1
	module := ""
	if stmt[0].word == "from" {
		var b strings.Builder
		for i < len(stmt) && stmt[i].word != "import" {
			b.WriteString(stmt[i].word)
			i++
		}
		if i == len(stmt) || b.Len() == 0 {
			return
		}
		module = b.String()
		i++
	}
	for i < len(stmt) {
		var b strings.Builder
		for i < len(stmt) && stmt[i].word != "," && stmt[i].word != "as" {
			switch stmt[i].word {
			case "(", ")", "\n":
			default:
				b.WriteString(stmt[i].word)
			}
			i++
		}
		if b.Len() > 0 {
			if module == "" {
				f.addImport(b.String(), "")
			} else {
				f.addImport(module, b.String())
			}
		}
		for i < len(stmt) && stmt[i].word != "," {
			i++
		}
		i++
	}
}

// parseConfig understands local baseUrl and paths aliases. Do not follow
// extends paths from a repository or retain fields unrelated to navigation.
func (f *file) parseConfig(src []byte) {
	var config struct {
		CompilerOptions struct {
			BaseURL string
			Paths   map[string][]string
		}
		Extends json.RawMessage
	}
	if json.Unmarshal(jsonc(src), &config) != nil {
		f.Partial = true
		return
	}
	f.Partial = len(config.Extends) > 0
	opt := config.CompilerOptions
	if opt.BaseURL != "" && f.keep(opt.BaseURL) && !strings.ContainsAny(opt.BaseURL, "?:") && !strings.HasPrefix(opt.BaseURL, "/") {
		f.BaseURL = opt.BaseURL
	}
	keys := make([]string, 0, len(opt.Paths))
	for k := range opt.Paths {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, pattern := range keys {
		for _, target := range opt.Paths[pattern] {
			f.addImport(target, pattern)
		}
	}
}

// tsconfig.json commonly contains comments and trailing commas. Strip only
// those outside strings, leaving syntax validation to encoding/json.
func jsonc(src []byte) []byte {
	s := string(src)
	out := make([]byte, 0, len(s))
	last := -1
	inString := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(s) {
				i++
				out = append(out, s[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch {
		case strings.HasPrefix(s[i:], "//"):
			offset := strings.IndexByte(s[i:], '\n')
			if offset < 0 {
				return out
			}
			i += offset - 1
			continue
		case strings.HasPrefix(s[i:], "/*"):
			offset := strings.Index(s[i+2:], "*/")
			if offset < 0 {
				return nil
			}
			i += offset + 3
			out = append(out, ' ')
			continue
		case c == '"':
			inString = true
		case c == ']' || c == '}':
			if last >= 0 && out[last] == ',' {
				out[last] = ' '
			}
		}
		if c != ' ' && c != '\r' && c != '\n' && c != '\t' {
			last = len(out)
		}
		out = append(out, c)
	}
	return out
}
