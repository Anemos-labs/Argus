package briefing

import (
	"bytes"
	"regexp"
)

// Recognize additional method headers for search and ranking only.
// A match suggests where to read. It cannot establish a dependency,
// qualify a file for review or earn a vote. Work on one bounded line
// except when looking for the end of a JS/TS parameter list.
const methodName = `([a-zA-Z_$][a-zA-Z0-9_$]*)`
const typeArgs = `(?:<[^\n;{}()=]+>)?`

var (
	// Java, C# and C-family shapes. A type (or constructor modifier)
	// distinguishes a header from an ordinary call. C# also allows
	// a tuple return type. Keep receiver syntax out of the name.
	typedHeader = regexp.MustCompile(`^[ \t]*(?:@[\w.]+[ \t]+)*` +
		`(?:(?:public|private|protected|static|abstract|partial|sealed|async|override|virtual|extern|final|inline|constexpr|const|unsigned|signed|default|synchronized|native|strictfp|internal|new|unsafe|readonly|ref|long|short)[ \t]+)*` +
		`(?:<[^;(){}]+>[ \t]+)?([a-zA-Z_$][\w.$:]*(?:<[^;{}=]+>)?|\([\w. <>,?\[\]]+,[\w. <>,?\[\]]+\))` +
		`(?:[?*&]|\[[,]*\])*[ \t]+[*&]*(?:\w+::)*` + methodName + typeArgs + `[ \t]*\(`)
	jsField = regexp.MustCompile(`^[ \t]*(?:(?:public|private|protected|static|override|readonly|export|const|let|var)[ \t]+)*#?` +
		methodName + `[ \t]*(?::[^=;\n]+)?=[ \t]*`)
	jsArrow = regexp.MustCompile(`^(?:async[ \t]+)?(?:function\b|(?:` + typeArgs +
		`[ \t]*\([^)\x00]*\)(?:[ \t]*:[^=;\n]+)?|[a-zA-Z_$][\w$]*)[ \t]*=>)`)
	jsHeader = regexp.MustCompile(`^[ \t]*(?:(?:public|private|protected|static|abstract|async|override|readonly|declare|get|set)[ \t]+)*\*?#?` +
		methodName + `\??[ \t]*` + typeArgs + `[ \t]*\(`)
	kotlinHeader = regexp.MustCompile(`^[ \t]*(?:(?:public|private|protected|internal|inline|open|abstract|override|suspend|operator|infix|tailrec|actual|expect|final|external)[ \t]+)*fun[ \t]+` +
		typeArgs + `[ \t]*(?:[\w.]+` + typeArgs + `\??\.)?` + methodName + `[ \t]*\(`)
	rustHeader = regexp.MustCompile(`^[ \t]*(?:pub(?:\([^)]*\))?[ \t]+)?(?:(?:const|async|unsafe|extern(?:[ \t]+"[^"]+")?)[ \t]+)*fn[ \t]+` + methodName + `[ \t]*[<(]`)
	rubyHeader = regexp.MustCompile(`^[ \t]*def[ \t]+self\.` + methodName)
)

// Prefer methods, named declarations and function assignments. An
// indented variable may be local to the surrounding method. Keep it
// as a fallback when no better name is visible.
func leadingName(lang string, source []byte) (string, bool) {
	if start, stop := methodHeader(lang, source); start >= 0 {
		return string(source[start:stop]), true
	}
	line, _, _ := bytes.Cut(source[:min(len(source), 1024)], []byte{'\n'})
	m := lineDeclaration.FindSubmatchIndex(line)
	if m == nil {
		return "", false
	}
	if m[2] >= 0 {
		return string(line[m[2]:m[3]]), true
	}
	top := line[0] != ' ' && line[0] != '\t'
	return string(line[m[4]:m[5]]), top || assignedFunction.Match(line[m[1]:])
}

func methodHeader(lang string, source []byte) (int, int) {
	line, _, _ := bytes.Cut(source[:min(len(source), 1024)], []byte{'\n'})
	if lang != ".rb" && lang != ".js" && bytes.IndexByte(line, '(') < 0 {
		return -1, 0
	}
	var m []int
	switch lang {
	case ".java", ".cs", ".c":
		m = typedHeader.FindSubmatchIndex(line)
		if m == nil {
			return -1, 0
		}
		switch string(line[m[4]:m[5]]) {
		case "public", "private", "protected", "static", "async", "if", "new", "return", "switch", "while":
			return -1, 0
		}
		switch string(line[m[2]:m[3]]) {
		case "return", "new", "throw", "await", "co_await", "co_return", "yield", "else", "if", "case", "while", "foreach", "switch", "catch", "using", "assert", "sizeof", "delete", "goto", "for", "synchronized", "lock":
			return -1, 0
		}
		return m[4], m[5]
	case ".js":
		if bytes.IndexByte(line, '=') >= 0 {
			if a := jsField.FindSubmatchIndex(line); a != nil && jsArrow.Match(source[a[1]:min(len(source), 1536)]) {
				return a[2], a[3]
			}
		}
		m = jsHeader.FindSubmatchIndex(line)
		if m == nil {
			return -1, 0
		}
		switch string(line[m[2]:m[3]]) {
		case "if", "for", "while", "switch", "catch", "with", "return", "throw", "function", "import", "new", "async":
			return -1, 0
		}
		if !methodBody(source[m[1]:]) {
			return -1, 0
		}
	case ".kt", ".kts":
		m = kotlinHeader.FindSubmatchIndex(line)
	case ".rs":
		m = rustHeader.FindSubmatchIndex(line)
	case ".rb":
		m = rubyHeader.FindSubmatchIndex(line)
	}
	if m == nil {
		return -1, 0
	}
	return m[2], m[3]
}

// A call and a method can both start a line. Require a body or a
// return type after the parameters. Skip quoted defaults and literal types.
// Stop at comments, templates or a masked row.
func methodBody(s []byte) bool {
	s = s[:min(len(s), 1536)]
	depth := 1
	var quote byte
	escape := false
	for i, b := range s {
		if b == 0 {
			return false
		}
		if quote != 0 {
			if escape {
				escape = false
			} else if b == '\\' {
				escape = true
			} else if b == quote {
				quote = 0
			}
			continue
		}
		switch b {
		case '"', '\'':
			quote = b
		case '/', '`':
			return false
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				rest := bytes.TrimLeft(s[i+1:], " \t\r\n")
				return len(rest) > 0 && (rest[0] == '{' || rest[0] == ':')
			}
		}
	}
	return false
}
