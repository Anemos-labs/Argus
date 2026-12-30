package briefing

import (
	"bytes"
	"context"
	"slices"
	"strings"
)

// A Lookup is a location or identifier, never a command, expression,
// revision, or Git pathspec. It can only select already-screened bytes.
type Lookup struct {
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
		return q.Path == "" && q.Line == 0 && validSymbol(q.Symbol)
	}
	return q.Line >= 1 && q.Line <= maxLibraryBlob && sourcePath(q.Path, true)
}

func lookupMatch(f *file, name string, prior []Span) (int, int) {
	// Continue beyond an existing excerpt when the same symbol occurs
	// again later in the file. Restart only at whole line boundaries.
	for start := 0; start < len(f.data); {
		pos, quality := occurrence(f.data[start:], name)
		if pos < 0 {
			break
		}
		pos += start
		covered := false
		for _, s := range prior {
			if s.Path != f.name || s.Revision != "" {
				continue
			}
			line := bytes.Count(f.data[:pos], []byte{'\n'}) + 1
			if line < s.Start || line > s.End {
				continue
			}
			start = lineOffset(f.data, s.End+1)
			if start <= pos {
				return -1, 0
			}
			covered = true
			break
		}
		if covered {
			continue
		}
		// Prefer definitions, then calls, before incidental mentions.
		begin := bytes.LastIndexByte(f.data[:pos], '\n') + 1
		end := min(lineEnd(f.data, begin), begin+1024)
		if m := declaration.FindSubmatch(f.data[begin:end]); m != nil && (string(m[1]) == name || string(m[2]) == name) {
			quality += 5
		}
		return pos, quality
	}
	return -1, 0
}

// Resolve serves at most two excerpts per distinct request. Keep room
// for each request's first match. Results contain only source records.
func (l *Library) Resolve(ctx context.Context, queries []Lookup, prior []Span, budget int) (Selection, int, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, 0, err
	}
	if len(queries) == 0 || len(queries) > MaxLookups || len(prior) >= maxOutputFiles || budget <= 0 {
		return Selection{}, 0, nil
	}
	b := selectionBuilder{limit: min(budget, MaxBytes), prior: prior}
	results := make([][]candidate, len(queries))
	for i, q := range queries {
		if !q.Valid() || slices.Contains(queries[:i], q) {
			continue
		}
		if q.Path != "" {
			// Scoped guides are eligible only through automatic selection.
			if f := l.byPath[q.Path]; f != nil && !isGuide(f.name) {
				results[i] = []candidate{{location: location{f: f, offset: lineOffset(f.data, q.Line), kind: category(f.name, false)}}}
			}
			continue
		}
		for _, f := range l.files {
			if err := ctx.Err(); err != nil {
				return Selection{}, 0, err
			}
			if isGuide(f.name) {
				continue
			}
			if pos, quality := lookupMatch(f, q.Symbol, prior); pos >= 0 {
				results[i] = append(results[i], candidate{location{f: f, offset: pos, kind: category(f.name, false)}, quality})
			}
		}
		slices.SortFunc(results[i], compareCandidates)
	}
	answered := 0
	share := min(3072, b.limit/len(queries))
	for round := range 2 {
		for i := range results {
			for len(results[i]) > 0 {
				if len(prior)+len(b.spans) >= maxOutputFiles || b.limit-b.body.Len() < 128 {
					b.limited = true
					return b.selection(), answered, nil
				}
				match := results[i][0]
				results[i] = results[i][1:]
				if b.add(match.location, share) {
					if round == 0 {
						answered++
					}
					break
				}
			}
		}
	}
	return b.selection(), answered, ctx.Err()
}
