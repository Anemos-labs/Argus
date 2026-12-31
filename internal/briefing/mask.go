package briefing

import (
	"bytes"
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

var unfinished = regexp.MustCompile(`(?im)` + fieldName + `[ \t]*(?::=|:|=)[ \t]*\r?$`)

// maskedSupport only operates on unchanged source. Replace whole rows
// with spaces to preserve offsets for the code map, then mark a hard
// break with a byte that printableText rejects in the original input.
// Windows may neither include nor cross a break. Never cache the raw text.
func maskedSupport(data []byte) []byte {
	const maxRows = 64
	if len(data) > 512<<10 || !printableText(data) || opaqueValue(data) ||
		credential.Match(data) || privateAddress.Match(data) || unfinished.Match(data) {
		return nil
	}
	hits := assignment.FindAllIndex(data, maxRows+1)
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
