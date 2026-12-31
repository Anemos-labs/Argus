package review

import (
	"path"
	"regexp"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

// This also catches an assignment split at a section boundary, where
// the first byte of the value is absent from the current prompt.
var openAssignment = regexp.MustCompile(`(?im)` + privateField + `[ \t]*[:=][ \t]*$`)
var fieldProperty = regexp.MustCompile(`(?i)` + privateField + `[ \t]*:[^=]`)

// Only a complete, closed line in source code qualifies. A prefix,
// key block, template, unfinished string or multi-line expression still
// withholds the file. Mask the whole row, including names and comments.
func closedAssignment(text string) bool {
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

func redactAssignments(parts []changes.Diff) ([]changes.Diff, int, bool) {
	if len(parts) == 0 || len(parts[0].Files) != 1 {
		return nil, 0, false
	}
	file := parts[0].Files[0]
	if !briefing.SourceCandidate(file.Path) || file.Deleted || file.Gitlink {
		return nil, 0, false
	}
	switch path.Ext(file.Path) {
	case ".js", ".jsx", ".ts", ".tsx", ".mts", ".cts", ".cjs", ".mjs", ".go", ".py", ".java", ".kt", ".rs", ".cs", ".swift", ".cpp", ".c", ".h", ".hpp", ".php":
	default:
		return nil, 0, false
	}
	var admitted []changes.Diff
	hidden := false
	line := 0
	for _, part := range parts {
		if len(part.Files) != 1 || part.Files[0].Path != file.Path || sensitive.prefixed.MatchString(part.Context) || sensitive.long.MatchString(part.Context) || openAssignment.MatchString(part.Context) {
			return nil, 0, false
		}
		for _, hit := range sensitive.assignment.FindAllString(part.Context, -1) {
			if strings.ContainsAny(hit, "\r\n") {
				return nil, 0, false
			}
		}
		part, _ = part.WithoutSurrounding()
		safe := true
		masked, n, ok := part.RedactRows(func(text string) bool {
			if !sensitive.assignment.MatchString(text) {
				return false
			}
			hidden = true
			safe = safe && closedAssignment(text)
			return true
		})
		if !ok || !safe || !briefing.SafeContextText(masked.Context) {
			return nil, 0, false
		}
		if blocked, _ := screenChange(masked); blocked {
			return nil, 0, false
		}
		if line == 0 {
			line = n
		}
		if !masked.ContextOnly {
			admitted = append(admitted, masked)
		}
	}
	return admitted, line, hidden && len(admitted) > 0
}
