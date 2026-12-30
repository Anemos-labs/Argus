package briefing

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"iter"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/changes"
)

// This is lexical retrieval, not a new source of static-analysis facts.
// Names at the edit get priority over names merely present in the patch.
const maxSymbols = 24

const declarationPattern = `^[ \t]*(?:(?:(?:export|default|async|pub|public|private|protected|static|abstract|final|const|let|var)[ \t]+)*(?:func(?:[ \t]+\([^)\n]*\))?|function|fn|def|class|type|struct|interface|enum|trait|module)[ \t]+([[:alpha:]_$][[:alnum:]_$]*)|(?:export[ \t]+)?(?:const|let|var)[ \t]+([[:alpha:]_$][[:alnum:]_$]*)[ \t]*=)`

var (
	declaration      = regexp.MustCompile("(?m)" + declarationPattern)
	lineDeclaration  = regexp.MustCompile(declarationPattern)
	assignedFunction = regexp.MustCompile(`^[ \t]*(?:async[ \t]+)?(?:(?:function|func)\b|(?:\([^\n)]*\)|[[:alpha:]_$][[:alnum:]_$]*)[ \t]*=>)`)
)

func identifier(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func validSymbol(s string) bool {
	return len(s) >= 2 && identifierName(s)
}

func identifierName(s string) bool {
	if s == "" || len(s) > 96 || !utf8.ValidString(s) {
		return false
	}
	for i, r := range s {
		if !identifier(r) || i == 0 && unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func useful(s string) bool {
	if len(s) < 4 || !validSymbol(s) {
		return false
	}
	switch strings.ToLower(s) {
	case "this", "that", "with", "from", "const", "type", "true", "false", "null", "none", "else", "case",
		"string", "bool", "error", "class", "function", "func", "return", "switch", "range", "break", "default",
		"public", "private", "static", "void", "async", "await", "interface", "struct", "import", "export",
		"require", "undefined", "self", "make", "test", "tests", "readme", "main", "index", "then", "throw":
		return false
	}
	return true
}

type symbol struct {
	name         string
	declarations []string
	weight       int
	topic        bool
	subject      bool
}

var words = regexp.MustCompile(`[A-Z]?[a-z]{3,}`)

func declarationNear(data []byte, offset int) string {
	if offset < 0 || offset >= len(data) {
		return ""
	}
	near := data[max(offset-4096, 0):min(lineEnd(data, offset), offset+1024)]
	if m := declaration.FindAllSubmatch(near, -1); len(m) > 0 {
		last := m[len(m)-1]
		return string(last[1]) + string(last[2])
	}
	return ""
}

// A hunk can touch several functions or start far below a declaration.
// Match physical line numbers, ignoring any line-mapping directives.
func changedGoFunctions(data []byte, spans [][2]int, add func(string)) {
	fs := token.NewFileSet()
	tree, err := parser.ParseFile(fs, "", data, parser.SkipObjectResolution)
	if err != nil {
		return
	}
	for _, node := range tree.Decls {
		fn, ok := node.(*ast.FuncDecl)
		if !ok {
			continue
		}
		start := fs.PositionFor(fn.Pos(), false).Line
		for len(spans) > 0 && spans[0][1] < start {
			spans = spans[1:]
		}
		if len(spans) == 0 {
			return
		}
		if spans[0][0] <= fs.PositionFor(fn.End(), false).Line {
			add(fn.Name.Name)
		}
	}
}

func (l *Library) terms(d changes.Diff) []symbol {
	weights := make(map[string]int)
	declarations := make(map[string][]string)
	topics := make(map[string]int)
	stems := make(map[string]bool)
	var names []string
	// A new name such as collectInvoices may never occur elsewhere as a
	// whole identifier. Preserve recurring words and file stems for docs,
	// tests and surrounding code which use other naming conventions.
	count := func(s string, boost int) {
		for _, word := range words.FindAllString(s, -1) {
			if len(word) < 5 || !useful(word) {
				continue
			}
			word = strings.ToLower(word)
			if len(word) > 5 && !strings.HasSuffix(word, "ss") && !strings.HasSuffix(word, "us") {
				word = strings.TrimSuffix(word, "s")
			}
			if boost > 1 {
				stems[word] = true
			}
			topics[word] += boost
		}
	}
	add := func(name string, priority int) {
		if !useful(name) && declarations[name] == nil {
			return
		}
		if weights[name] == 0 {
			names = append(names, name)
		}
		weights[name] = max(weights[name], priority)
	}
	// Only parse small, screened inputs. Keep the original lexical
	// search available after the per-assignment allowance runs out.
	parseRoom := 2 << 20
	for _, target := range d.Files {
		stem := strings.TrimSuffix(path.Base(target.Path), path.Ext(target.Path))
		add(stem, 6)
		count(stem, 2)
		f := l.byPath[target.Path]
		if f == nil {
			continue
		}
		declare := func(name string) {
			if (useful(name) || len(name) < 4 && validSymbol(name)) && !slices.Contains(declarations[name], f.name) {
				declarations[name] = append(declarations[name], f.name)
				add(name, 10)
			}
		}
		if strings.HasSuffix(f.name, ".go") && len(f.data) <= parseRoom && len(target.Lines) > 0 {
			parseRoom -= len(f.data)
			changedGoFunctions(f.data, target.Lines, declare)
		}
		for _, span := range target.Lines[:min(len(target.Lines), 4)] {
			declare(declarationNear(f.data, lineOffset(f.data, span[0])))
		}
	}
	// Include removed identifiers. A deleted function can still have live callers.
	for line := range strings.Lines(d.Context) {
		if len(line) < 3 || line[0] != '+' && line[0] != '-' || line[1] < '0' || line[1] > '9' {
			continue
		}
		_, code, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		count(code, 1)
		for _, name := range strings.FieldsFunc(code, func(r rune) bool { return !identifier(r) }) {
			if len(name) > 96 {
				continue
			}
			weight := 2
			if strings.Contains(name, "_") || strings.IndexFunc(name, unicode.IsUpper) >= 0 {
				weight += 2
			}
			if strings.Contains(code, name+"(") {
				weight += 3
			}
			add(name, weight)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(weights[b], weights[a]), cmp.Compare(len(b), len(a)))
	})
	var terms []symbol
	for _, name := range names[:min(len(names), maxSymbols)] {
		terms = append(terms, symbol{name: name, weight: weights[name], declarations: declarations[name]})
	}
	var keys []string
	for word, freq := range topics {
		if freq >= 3 {
			keys = append(keys, word)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		if stems[a] != stems[b] {
			if stems[a] {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(topics[b], topics[a]), cmp.Compare(len(b), len(a)), strings.Compare(a, b))
	})
	for _, name := range keys[:min(len(keys), 10)] {
		terms = append(terms, symbol{name: name, weight: min(12, topics[name]), topic: true, subject: stems[name]})
	}
	return terms
}

func (s symbol) find(data []byte) (int, int) {
	if !s.topic {
		return occurrence(data, s.name)
	}
	for _, word := range []string{s.name, strings.ToUpper(s.name[:1]) + s.name[1:]} {
		for pos := 0; pos < len(data); {
			i := bytes.Index(data[pos:], []byte(word))
			if i < 0 {
				break
			}
			i += pos
			pos = i + len(word)
			if i > 0 && data[i] >= 'a' && data[i] <= 'z' && identifier(rune(data[i-1])) && data[i-1] != '_' {
				continue
			}
			if pos < len(data) && data[pos] == 's' {
				pos++
			}
			if pos == len(data) || data[pos] < 'a' || data[pos] > 'z' {
				return i, 2
			}
		}
	}
	return -1, 0
}

// Both automatic selection and explicit lookups use whole, case-sensitive
// identifiers. Yield byte offsets and a cheap hint about the surrounding syntax.
func identifiers(data []byte, name string) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		for pos := 0; name != "" && pos < len(data); {
			i := bytes.Index(data[pos:], []byte(name))
			if i < 0 {
				return
			}
			i += pos
			pos = i + len(name)
			before, _ := utf8.DecodeLastRune(data[:i])
			after, _ := utf8.DecodeRune(data[pos:])
			if identifier(before) || identifier(after) {
				continue
			}
			quality := 1
			if after == '(' {
				quality = 3
			} else if before == '.' || after == '.' || after == '[' {
				quality = 2
			}
			if !yield(i, quality) {
				return
			}
		}
	}
}

func occurrence(data []byte, name string) (int, int) {
	offset, quality, seen := -1, 0, 0
	for i, rank := range identifiers(data, name) {
		seen++
		if rank > quality {
			offset, quality = i, rank
		}
		if quality == 3 || seen == 32 {
			break
		}
	}
	return offset, quality
}
