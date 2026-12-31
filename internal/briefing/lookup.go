package briefing

import (
	"bytes"
	"context"
	"path"
	"slices"
	"strings"
)

// A Lookup is a location or identifier, never a command, expression,
// revision, or Git pathspec. It can only select already-screened bytes.
type Lookup struct {
	// Find optionally narrows a symbol to one kind of evidence.
	Find   string `json:"find,omitempty"`
	Symbol string `json:"symbol,omitempty"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
}

const MaxLookups = 4

// AsIdentifier accepts a dotted or namespace-qualified name with optional
// empty parentheses. Our lexical search can only match the final identifier.
// No part of a symbol can supply a path, expression or pattern.
func (q Lookup) AsIdentifier() (Lookup, bool) {
	if q.Path != "" || q.Line != 0 || q.Symbol == "" || len(q.Symbol) > 96 {
		return Lookup{}, false
	}
	name := strings.ReplaceAll(strings.TrimSuffix(q.Symbol, "()"), "::", ".")
	for part := range strings.SplitSeq(name, ".") {
		if !identifierName(part) {
			return Lookup{}, false
		}
		q.Symbol = part
	}
	return q, q.Valid()
}

func (q Lookup) Valid() bool {
	if q.Symbol != "" {
		switch q.Find {
		case "", "uses", "tests", "docs", "definition":
			return q.Path == "" && q.Line == 0 && validSymbol(q.Symbol)
		default:
			return false
		}
	}
	return q.Find == "" && q.Line >= 1 && q.Line <= maxLibraryBlob && sourcePath(q.Path, true)
}

// LookupScope limits selection to this assignment. Nearby can break ties
// between candidates in the screened library. It cannot add a file.
type LookupScope struct {
	Prior  []Span
	Nearby []string
	Bytes  int
}

// LookupCounts partitions requests without saving names or line numbers.
type LookupCounts struct {
	Matched     int // added an excerpt
	Included    int // supplied by an existing excerpt or another request
	Repeated    int // identical request in the same pass
	Unavailable int // no eligible match
	Limited     int // match could not fit
}

type lookupResult struct {
	definitions, references   []candidate
	included, added, tooLarge bool
	visibleDefinition         bool
}

// Each signal outweighs all weaker tie breakers combined. Keep syntax
// first so a use in another language can still beat a passing mention.
const (
	callSyntax = 1 << iota
	withDefinition
	production
	sameLanguage
	directLink
	linkedCaller
	syntaxWeight
)

type lookupHints struct {
	nearby, languages map[string]bool
}

func languageGroup(name string) string {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".js", ".jsx", ".cjs", ".mjs", ".ts", ".tsx", ".cts", ".mts", ".vue", ".svelte":
		return ".js"
	case ".c", ".cc", ".cpp", ".h", ".hpp":
		return ".c"
	case ".pyi":
		return ".py"
	case ".phpt":
		return ".php"
	default:
		return ext
	}
}

func (h lookupHints) boost(name, kind string) int {
	score := 0
	if h.nearby[name] {
		score += directLink
	}
	if h.languages[languageGroup(name)] {
		score += sameLanguage
	}
	if kind == "source" {
		score += production
	}
	return score
}

// A lexical match can suggest a definition or call, never prove binding.
func lookupScore(lang string, data []byte, pos, rank int) (int, bool) {
	score := syntaxWeight * rank
	// A receiver helps distinguish a call from an interface signature.
	if rank == 3 && pos > 0 && data[pos-1] == '.' {
		score += callSyntax
	}
	// Inspect a bounded line prefix even for a long generated line.
	left := max(0, pos-1024)
	begin := left + bytes.LastIndexByte(data[left:pos], '\n') + 1
	if begin == left && left != 0 {
		return score, false
	}
	prefix := bytes.TrimSpace(data[begin:pos])
	if bytes.HasPrefix(prefix, []byte("//")) || bytes.HasPrefix(prefix, []byte("#")) ||
		bytes.HasPrefix(prefix, []byte("/*")) || bytes.HasPrefix(prefix, []byte("* ")) {
		return 0, false
	}
	if lo, _ := methodHeader(lang, data[begin:]); lo == pos-begin {
		return syntaxWeight*4 + callSyntax, true
	}
	// Only a name preceded by horizontal space can match the declaration
	// grammar. Anchor at this line to avoid scanning the rest of the window.
	if len(prefix) == 0 || data[pos-1] != ' ' && data[pos-1] != '\t' {
		return score, false
	}
	// A declaration here follows a keyword or a Go receiver. Avoid
	// matching the whole line for each argument after a comma.
	if end := prefix[len(prefix)-1]; end != ')' && (end < 'a' || end > 'z') {
		return score, false
	}
	line, _, _ := bytes.Cut(data[begin:min(len(data), begin+1024)], []byte{'\n'})
	if m := lineDeclaration.FindSubmatchIndex(line); m != nil && (m[2] == pos-begin || m[4] == pos-begin) {
		const definition = syntaxWeight * 4
		if rank == 3 || m[4] >= 0 && assignedFunction.Match(line[m[1]:]) {
			return definition + callSyntax, true
		}
		return definition, true
	}
	return score, false
}

// Selected views only narrow the existing pool of screened matches.
// Names and syntax suggest roles. They don't prove a binding or a call.
func (q Lookup) eligible(kind string) bool {
	switch q.Find {
	case "uses", "definition":
		return kind == "source"
	case "tests":
		return kind == "test"
	case "docs":
		return kind == "docs"
	}
	return q.Find == ""
}

// Keep a definition and a separate use even when both live in one file.
// An earlier call or doc comment must not hide a later declaration.
func (r *lookupResult) search(f *file, data []byte, q Lookup, prior []Span, hints lookupHints) {
	var def, ref candidate
	kind := ""
	boost := 0
	line, start, seen := 1, 0, 0
	lang := languageGroup(f.name)
	for pos, rank := range identifiers(data, q.Symbol) {
		line += bytes.Count(data[start:pos], []byte{'\n'})
		start = pos
		if kind == "" {
			kind = category(f.name, false)
			boost = hints.boost(f.name, kind)
		}
		visible := includes(prior, f.name, "", line)
		if !visible {
			// Bound work even on frequent names with no match for this role.
			if seen == 64 {
				break
			}
			seen++
		} else if q.Find != "definition" && q.Find != "uses" && (r.visibleDefinition || !hints.nearby[f.name] || kind == "docs") {
			r.included = true
			continue
		}
		score, declared := lookupScore(lang, data, pos, rank)
		if q.Find == "definition" && !declared || q.Find == "uses" && (declared || score == 0) {
			continue
		}
		if visible {
			r.included = true
			if !r.visibleDefinition && hints.nearby[f.name] && kind != "docs" {
				r.visibleDefinition = declared
			}
			continue
		}
		if kind == "docs" {
			score, declared = 0, false
		}
		score += boost
		best := &ref
		if declared {
			best = &def
		}
		if best.f == nil || score > best.score {
			*best = candidate{location: location{f: f, offset: pos, kind: kind}, score: score}
		}

	}
	if def.f != nil {
		r.definitions = append(r.definitions, def)
	}
	if ref.f != nil {
		r.references = append(r.references, ref)
	}
}

func (l *Library) find(ctx context.Context, q Lookup, prior []Span, hints lookupHints) (lookupResult, error) {
	var r lookupResult
	if !q.Valid() {
		return r, nil
	}
	// Scoped guides are eligible only through automatic selection.
	if q.Path != "" {
		f := l.byPath[q.Path]
		if f == nil || isGuide(f.name) {
			return r, nil
		}
		read := func(data []byte) {
			if pos := lineOffset(data, q.Line); pos >= 0 && pos < len(data) && data[pos] != 0 {
				// An empty physical row in a hidden block has only a
				// newline. It cannot carry the usual zero-byte marker.
				if f.masked && data[pos] == '\n' {
					return
				}
				if includes(prior, q.Path, "", q.Line) {
					r.included = true
					return
				}
				p := location{f: f, offset: pos, kind: category(f.name, false)}
				if f.data == nil {
					p.retain(data)
				}
				r.references = []candidate{{location: p}}
			}
		}
		if f.data != nil {
			read(f.data)
			return r, nil
		}
		err := l.readObjects(ctx, []*file{f}, func(_ int, data []byte) { read(data) })
		return r, err
	}
	err := l.scan(ctx, func(f *file) bool {
		return !isGuide(f.name) && possible(f.pages, q.Symbol) && (q.Find == "" || q.eligible(category(f.name, false)))
	}, func(_ int, f *file, data []byte) {
		r.search(f, data, q, prior, hints)
	})
	if err != nil {
		return lookupResult{}, err
	}
	// Once the pass has a nearby definition and we can follow a linked
	// call, don't spend the first slot on another package's namesake.
	// Keep other linked implementations and the usual fallback when we
	// have no such call. An earlier revision doesn't count as visible.
	if r.visibleDefinition && slices.ContainsFunc(r.references, func(c candidate) bool {
		return hints.nearby[c.f.name] && c.score >= 3*syntaxWeight
	}) {
		r.definitions = slices.DeleteFunc(r.definitions, func(c candidate) bool {
			return !hints.nearby[c.f.name]
		})
	}
	slices.SortFunc(r.definitions, compareCandidates)
	// Prefer a caller in another linked file. Without a direct link,
	// a local use beats a coincidental method name elsewhere.
	if len(r.definitions) > 0 {
		for i, ref := range r.references {
			if ref.f == r.definitions[0].f {
				r.references[i].score += withDefinition
			} else if hints.nearby[ref.f.name] {
				r.references[i].score += linkedCaller
			}
		}
	}
	slices.SortFunc(r.references, compareCandidates)
	r.definitions, err = l.hydrate(ctx, r.definitions)
	if err != nil {
		return lookupResult{}, err
	}
	r.references, err = l.hydrate(ctx, r.references)
	return r, err
}

func (r *lookupResult) pending() bool {
	return len(r.definitions)+len(r.references) > 0
}

// Add one record. Give a use the second slot ahead of a second definition.
// Try shorter candidates if a whole line would overrun this request's share.
func (r *lookupResult) take(b *selectionBuilder, share, maxShare int) {
	for r.pending() {
		list := &r.definitions
		if len(r.definitions) == 0 || r.added && len(r.references) > 0 {
			list = &r.references
		}
		p := (*list)[0].location
		if p.offset < 0 || p.offset >= len(p.f.data) {
			r.tooLarge = true
			b.limited = true
			*list = (*list)[1:]
			continue
		}
		line := p.line()
		if includes(b.spans, p.f.name, "", line) {
			r.included = true
			*list = (*list)[1:]
			continue
		}
		if len(b.prior)+len(b.spans) >= maxOutputFiles || b.limit-b.body.Len() < 128 {
			b.limited = true
			return
		}
		*list = (*list)[1:]
		limited := b.limited
		if b.add(p, share) || share < maxShare && b.add(p, maxShare) {
			b.limited = limited
			r.added = true
			return
		}
		r.tooLarge = true
	}
}

// Resolve serves at most two excerpts per distinct request. Reserve space
// for each first answer, and redistribute unused space to later requests.
func (l *Library) Resolve(ctx context.Context, queries []Lookup, scope LookupScope) (Selection, LookupCounts, error) {
	var counts LookupCounts
	if err := ctx.Err(); err != nil {
		return Selection{}, counts, err
	}
	if len(queries) == 0 || len(queries) > MaxLookups {
		return Selection{}, counts, nil
	}
	b := selectionBuilder{limit: min(scope.Bytes, MaxBytes), prior: scope.Prior}
	hints := lookupHints{nearby: make(map[string]bool, len(scope.Nearby)), languages: map[string]bool{}}
	for _, name := range scope.Nearby {
		hints.nearby[name] = true
		hints.languages[languageGroup(name)] = true
	}
	var results []lookupResult
	for i, q := range queries {
		if slices.Contains(queries[:i], q) {
			counts.Repeated++
			continue
		}
		r, err := l.find(ctx, q, scope.Prior, hints)
		if err != nil {
			return Selection{}, LookupCounts{}, err
		}
		results = append(results, r)
	}
	for round := range 2 {
		active, pairs := 0, 0
		for i := range results {
			if results[i].pending() {
				active++
			}
			if round == 0 && len(results[i].definitions) > 0 && len(results[i].references) > 0 {
				pairs++
			}
		}
		// A long definition should leave room for a caller. Under tight
		// limits, prioritize giving every request its first complete line.
		if b.limit/(max(active+pairs, 1)) < 768 {
			pairs = 0
		}
		for i := range results {
			if !results[i].pending() {
				continue
			}
			remaining := b.limit - b.body.Len()
			results[i].take(&b, min(maxExcerpt, remaining/(active+pairs)), min(maxExcerpt, remaining/active))
			active--
		}
	}
	for _, r := range results {
		switch {
		case r.added:
			counts.Matched++
		case r.included:
			counts.Included++
		case r.pending() || r.tooLarge:
			counts.Limited++
		default:
			counts.Unavailable++
		}
	}
	return b.selection(), counts, ctx.Err()
}
