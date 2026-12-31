package review

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strings"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

// A regular string used as the default value of a parameter can
// contain // without starting a comment. Never expose any of this
// row. Reject additional literals, escapes, operators or open lists.
var defaultArgument = regexp.MustCompile(`^[\w \t.,<>?\[\]]+\([\w \t.,<>?\[\]]*\bstring\??[ \t]+\w+[ \t]*=[ \t]*"([^"\\\s]+)"(?:[ \t]*,[\w \t.?<>\[\],]+(?:=[\w \t]+)?)*[ \t]*\)$`)

func privateStringDefault(text string) bool {
	line := strings.TrimSpace(text)
	m := defaultArgument.FindStringSubmatchIndex(line)
	if len(m) != 4 {
		return false
	}
	hits := sensitive.assignment.FindAllStringIndex(line, -1)
	if len(hits) == 0 {
		return false
	}
	for _, hit := range hits {
		if hit[0] < m[2] || hit[1] > m[3] {
			return false
		}
	}
	return true
}

// A new source file is the only case where every line is present
// in the patch. Establish both ends of each block from the complete
// addition, never from a clipped section or the contents of one hit.
func redactBlocks(parts []changes.Diff) ([]changes.Diff, ReviewOmission) {
	if len(parts) == 0 || len(parts[0].Files) != 1 {
		return nil, ReviewOmission{}
	}
	f := parts[0].Files[0]
	count := f.AddedLines()
	ext := path.Ext(f.Path)
	if count <= 0 || count > 16384 || ext != ".md" && ext != ".go" && ext != ".ts" || !briefing.SourceCandidate(f.Path) {
		return nil, ReviewOmission{}
	}
	rows, text := addedRows(parts, f.Path, count)
	if rows == nil || sensitive.prefixed.MatchString(text) || sensitive.long.MatchString(text) {
		return nil, ReviewOmission{}
	}
	hidden := make([]bool, count)
	var ok bool
	switch ext {
	case ".md":
		ok = hideExamples(rows, hidden)
	case ".ts":
		ok = hideScript(rows, hidden)
	case ".go":
		ok = hideDeclarations(text, rows, hidden)
	}
	if !ok {
		return nil, ReviewOmission{}
	}
	first := 0
	var keep []changes.Diff
	for _, part := range parts {
		next, n, valid := part.RedactRows(func(i int, _ string) bool { return i < 1 || i > len(hidden) || hidden[i-1] })
		if !valid || len(next.Context) > maxEvidenceDiff || !briefing.SafeContextText(next.Context) || sensitive.MatchString(next.Context) {
			return nil, ReviewOmission{}
		}
		if n > 0 && first == 0 {
			first = n
		}
		if !next.ContextOnly {
			// A known end leaves independent visible operations. They can
			// guide a search in other files, never in this original blob.
			next.Files[0].IsolatedRows = true
			keep = append(keep, next)
		}
	}
	if first == 0 || len(keep) == 0 {
		return nil, ReviewOmission{}
	}
	return keep, ReviewOmission{Reason: "redacted", Cause: "blocks", Line: first}
}

// Check every numbered addition against the original quote map, including
// the part boundaries. No skipped, clipped or repeated lines can contribute.
func addedRows(parts []changes.Diff, name string, count int) ([]string, string) {
	var text strings.Builder
	rows := make([]string, 0, count)
	for _, part := range parts {
		if len(part.Files) != 1 || part.Files[0].Path != name || part.Files[0].AddedLines() != count ||
			!strings.HasPrefix(part.Context, "--- /dev/null\n+++ b/"+name+"\n") {
			return nil, ""
		}
		for row := range strings.Lines(part.Context) {
			if row[0] == ' ' || row[0] == '-' && !strings.HasPrefix(row, "--- ") {
				return nil, ""
			}
			if row[0] != '+' || strings.HasPrefix(row, "+++ ") {
				continue
			}
			n, _ := addedSource(part, name, row)
			if n != len(rows)+1 || n > count {
				return nil, ""
			}
			source, ok := part.Quote(name, n)
			if !ok || text.Len()+len(source)+1 > 512<<10 {
				return nil, ""
			}
			rows = append(rows, source)
			text.WriteString(source)
			text.WriteByte('\n')
		}
	}
	if len(rows) != count {
		return nil, ""
	}
	return rows, text.String()
}

// Only recognize complete, unindented, plain backtick fences in a
// newly added Markdown file. Keep nested or ambiguous blocks private.
var plainFence = regexp.MustCompile("^\x60\x60\x60[A-Za-z0-9+_-]{0,32}$")

func hideExamples(rows []string, hidden []bool) bool {
	start := -1
	for i, line := range rows {
		if strings.Contains(line, "~~~") {
			return false
		}
		if !strings.Contains(line, "\x60\x60\x60") {
			if start < 0 && sensitive.assignment.MatchString(line) {
				return false
			}
			continue
		}
		if start < 0 {
			if !plainFence.MatchString(line) {
				return false
			}
			start = i
			continue
		}
		if line != "\x60\x60\x60" {
			return false
		}
		body := strings.Join(rows[start:i+1], "\n")
		if sensitive.assignment.MatchString(body) || !briefing.SafeContextText(body) {
			for j := start; j <= i; j++ {
				hidden[j] = true
			}
		}
		start = -1
	}
	return start < 0
}

func hideDeclarations(text string, rows []string, hidden []bool) bool {
	set := token.NewFileSet()
	src, err := parser.ParseFile(set, "", text, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return false
	}
	// Block comments can start after the last token of a declaration
	// and continue into otherwise independent lines. Stay conservative.
	for _, group := range src.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "/*") {
				return false
			}
		}
	}
	last := 0
	for _, decl := range src.Decls {
		pos := decl.Pos()
		var doc *ast.CommentGroup
		switch v := decl.(type) {
		case *ast.GenDecl:
			doc = v.Doc
		case *ast.FuncDecl:
			doc = v.Doc
		default:
			return false
		}
		if doc != nil {
			pos = doc.Pos()
		}
		a, b := set.PositionFor(pos, false).Line, set.PositionFor(decl.End(), false).Line
		if a <= last || b < a || b > len(rows) {
			return false
		}
		last = b
		block := strings.Join(rows[a-1:b], "\n")
		if sensitive.assignment.MatchString(block) || !briefing.SafeContextText(block) {
			for j := a - 1; j < b; j++ {
				hidden[j] = true
			}
		}
	}
	return true
}

// Keep the existing TypeScript prefix if the containing test suite
// would hide at least as much code as we would recover afterwards.
func preferBlocks(prefix, blocks []changes.Diff) bool {
	if len(prefix) == 0 || path.Ext(blocks[0].Files[0].Path) != ".ts" {
		return true
	}
	visible := func(parts []changes.Diff) int {
		n := 0
		for _, part := range parts {
			for _, span := range part.Files[0].Lines {
				n += span[1] - span[0] + 1
			}
		}
		return n
	}
	return visible(blocks) > visible(prefix)
}
