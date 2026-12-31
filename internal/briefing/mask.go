package briefing

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strings"
)

// CanMaskAssignments restricts partial source to known line-oriented
// languages. Apply normal path exclusions before using this predicate.
func CanMaskAssignments(name string) bool {
	switch path.Ext(name) {
	case ".js", ".jsx", ".ts", ".tsx", ".mts", ".cts", ".cjs", ".mjs", ".go", ".py", ".java", ".kt", ".rs", ".cs", ".swift", ".cpp", ".c", ".h", ".hpp", ".php":
		return true
	default:
		return false
	}
}

var fieldProperty = regexp.MustCompile(`(?i)` + fieldName + `[ \t]*:[^=]`)

// ClosedAssignment reports whether a source line can be hidden by itself.
// Never accept a prefix, template, unfinished string or multiline expression.
func ClosedAssignment(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsAny(text, "\x60\r\n") || strings.Contains(text, "'''") ||
		strings.Contains(text, "\"\"\"") || strings.Contains(text, "<<") || strings.Contains(text, "/*") ||
		strings.Contains(text, "//") || strings.Contains(text, "#") || !strings.ContainsAny(text[len(text)-1:], ";,") {
		return false
	}
	if strings.HasSuffix(text, ",") && !fieldProperty.MatchString(text) {
		return false
	}
	var quote rune
	var nesting []rune
	escaped := false
	for _, r := range text {
		switch {
		case escaped:
			escaped = false
		case r == '\\':
			if quote == 0 {
				return false
			}
			escaped = true
		case r == quote:
			quote = 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
		case quote == 0 && strings.ContainsRune("([{", r):
			nesting = append(nesting, r)
		case quote == 0 && strings.ContainsRune(")]}", r):
			n := len(nesting)
			if n == 0 || strings.IndexRune("([{", nesting[n-1]) != strings.IndexRune(")]}", r) {
				return false
			}
			nesting = nesting[:n-1]
		}
	}
	return quote == 0 && !escaped && len(nesting) == 0
}

var unfinished = prefixed(fields, `["']?(?m)[ \t]*(?::=|:|=)[ \t]*\r?$`)

// maskedSupport only operates on unchanged source. Replace whole rows
// with spaces to preserve offsets for the code map, then mark a hard
// break with a byte that printableText rejects in the original input.
// Windows may neither include nor cross a break. Never cache the raw text.
func maskedSupport(data []byte) []byte {
	const maxRows = 64
	if len(data) > 512<<10 || !printableText(data) || opaqueValue(data) {
		return nil
	}
	lower := asciiLower(data)
	if credential.match(data, lower) || address(data, lower) || unfinished.match(data, lower) {
		return nil
	}
	hits := assignment.hits(data, lower, maxRows+1)
	if len(hits) == 0 || len(hits) > maxRows {
		return nil
	}
	out := bytes.Clone(data)
	var breaks []int
	last := 0
	for _, hit := range hits {
		if bytes.ContainsAny(data[hit[0]:hit[1]], "\r\n") {
			return nil
		}
		if hit[0] < last {
			continue
		}
		first := bytes.LastIndexByte(data[:hit[0]], '\n') + 1
		last = lineEnd(data, hit[0])
		if !ClosedAssignment(string(data[first:last])) {
			return nil
		}
		breaks = append(breaks, first)
		for i := first; i < last && out[i] != '\n'; i++ {
			out[i] = ' '
		}
	}
	if !safeText(out) {
		return nil
	}
	for _, i := range breaks {
		out[i] = 0
	}
	return out
}

// Go code commonly imports and refers to versioned packages with paths
// long enough to trigger the opaque-token rule. Never reveal that text.
// Only recover independent lines when every such run is contained in a
// quoted import, a literal argument or a line comment. Reject other
// screening signals, expressions, unfinished files and line continuations.
func maskedGoPaths(data []byte) []byte {
	if len(data) > 512<<10 || !bytes.Contains(data, []byte("/")) || !opaqueValue(data) || !printableText(data) {
		return nil
	}
	lower := asciiLower(data)
	if credential.match(data, lower) || address(data, lower) || assignment.match(data, lower) || unfinished.match(data, lower) {
		return nil
	}
	set := token.NewFileSet()
	source, err := parser.ParseFile(set, "", data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	f := set.File(source.Pos())
	var rows []int
	var out []byte
	hide := func(pos token.Pos, lit string) {
		if len(lit) < 32 || len(rows) >= 64 || !opaqueValue([]byte(lit)) {
			return
		}
		var text string
		switch {
		case lit[0] == '"' && lit[len(lit)-1] == '"':
			text = lit[1 : len(lit)-1]
		case strings.HasPrefix(lit, "//"):
			text = lit[2:]
		default:
			return
		}
		if strings.Count(text, "/") < 2 || strings.ContainsAny(text, "\\\r\n") {
			return
		}
		for part := range strings.SplitSeq(text, "/") {
			if opaqueValue([]byte(part)) {
				return
			}
		}
		// Always use physical byte offsets, even after a line directive.
		start := f.Offset(pos)
		end := start + len(lit)
		if end > len(data) || string(data[start:end]) != lit {
			return
		}
		if out == nil {
			out = bytes.Clone(data)
		}
		for i := start; i < end; i++ {
			out[i] = ' '
		}
		rows = append(rows, start)
	}
	for _, imp := range source.Imports {
		hide(imp.Path.Pos(), imp.Path.Value)
	}
	for _, group := range source.Comments {
		for _, c := range group.List {
			hide(c.Pos(), c.Text)
		}
	}
	for node := range ast.Preorder(source) {
		if call, ok := node.(*ast.CallExpr); ok {
			for _, arg := range call.Args {
				if v, ok := arg.(*ast.BasicLit); ok && v.Kind == token.STRING {
					hide(v.Pos(), v.Value)
				}
			}
		}
	}
	// Do not erase the rest of a row until the file passes without these
	// literals. Every other suspect run, even on the same line, still rejects it.
	if len(rows) == 0 || !safeText(out) {
		return nil
	}
	for _, pos := range rows {
		start := bytes.LastIndexByte(data[:pos], '\n') + 1
		end := lineEnd(data, pos)
		for i := start; i < end && data[i] != '\n'; i++ {
			out[i] = ' '
		}
	}
	if !safeText(out) {
		return nil
	}
	for _, pos := range rows {
		out[bytes.LastIndexByte(data[:pos], '\n')+1] = 0
	}
	return out
}

// A raw literal can contain apparent comment delimiters. Never recover a
// row at or beyond its opener. The rest of the file must still pass intact.
var rawLiteral = regexp.MustCompile(`R"[^()\\ \t\r\n]{0,16}\(`)

// A long generated name in a C or C++ comment can hide thousands of
// unrelated lines. Drop only whole, isolated comments. Treat an adjacent
// run of // rows as one unit. Keep assignments and other signals fatal.
func maskedComments(data []byte) []byte {
	if len(data) > 512<<10 || !printableText(data) || !opaqueValue(data) || bytes.Contains(data, []byte("??/")) {
		return nil
	}
	lower := asciiLower(data)
	if credential.match(data, lower) || address(data, lower) || assignment.match(data, lower) || unfinished.match(data, lower) {
		return nil
	}
	limit := len(data)
	if first := rawLiteral.FindIndex(data); first != nil {
		limit = first[0]
	}
	var breaks []int
	var out []byte
	for i := 0; i < limit; {
		start := i
		end, isolated := commentEnd(data, start)
		i = end
		if !opaqueValue(data[start:end]) {
			continue
		}
		if !isolated || end > limit || bytes.IndexByte(data[start:end], '\\') >= 0 {
			return nil
		}
		if start > 0 {
			prior := bytes.LastIndexByte(data[:start-1], '\n') + 1
			if bytes.HasSuffix(bytes.TrimSpace(data[prior:start]), []byte("\\")) {
				return nil
			}
		}
		if out == nil {
			out = bytes.Clone(data)
		}
		for pos := start; pos < end; pos = lineEnd(data, pos) {
			if len(breaks) >= 64 {
				return nil
			}
			breaks = append(breaks, pos)
			for j := pos; j < end && data[j] != '\n'; j++ {
				out[j] = ' '
			}
		}
	}
	if len(breaks) == 0 || !safeText(out) {
		return nil
	}
	for _, start := range breaks {
		if data[start] != '\n' {
			out[start] = 0
		}
	}
	return out
}

// Advance by at least one physical line. Never hide inline comments,
// incomplete blocks or a line containing trailing code.
func commentEnd(data []byte, start int) (int, bool) {
	trim := func(line []byte) []byte { return bytes.Trim(line, " \t\r\n") }
	end := lineEnd(data, start)
	line := trim(data[start:end])
	switch {
	case bytes.HasPrefix(line, []byte("//")):
		for end < len(data) {
			n := lineEnd(data, end)
			if !bytes.HasPrefix(trim(data[end:n]), []byte("//")) {
				break
			}
			end = n
		}
		return end, true
	case bytes.HasPrefix(line, []byte("/*")):
		content := start + bytes.Index(data[start:end], []byte("/*")) + 2
		complete := bytes.Index(data[content:], []byte("*/"))
		if complete < 0 {
			return len(data), false
		}
		closeAt := content + complete + 2
		next := lineEnd(data, closeAt)
		return next, len(trim(data[closeAt:next])) == 0 && !bytes.Contains(data[content:closeAt-2], []byte("/*"))
	}
	return end, false
}

// Recover independent lines around a hidden path or comment in an
// admitted file. Assignment masking is only for unchanged support.
func maskedSource(name string, data []byte, unchanged bool) []byte {
	if len(data) > 512<<10 {
		return nil
	}
	if opaqueValue(data) {
		switch path.Ext(name) {
		case ".go":
			return maskedGoPaths(data)
		case ".c", ".cpp", ".h", ".hpp", ".cc":
			return maskedComments(data)
		}
	}
	if unchanged && CanMaskAssignments(name) {
		return maskedSupport(data)
	}
	return nil
}
