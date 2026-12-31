package briefing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Span identifies whole lines of one verified object. It is transient. The
// review report only retains aggregate counts, never the path or contents.
type Span struct {
	Kind        string `json:"kind"`
	Path        string `json:"path"`
	Start       int    `json:"start"`
	End         int    `json:"end"`
	Revision    string `json:"revision,omitempty"`
	RelatedTo   string `json:"relatedTo,omitempty"`
	ChangedLine int    `json:"changedLine,omitempty"`
}

type Selection struct {
	Context string `json:"-"`
	Spans   []Span `json:"-"`
	Limited bool
}

func (p Selection) String() string {
	return fmt.Sprintf("briefing: %d excerpts, %d bytes", len(p.Spans), len(p.Context))
}
func (p Selection) GoString() string { return p.String() }

type location struct {
	f              *file
	offset         int
	kind, revision string
	relatedTo      string
}

func (p location) line() int {
	return p.f.before + bytes.Count(p.f.data[:p.offset], []byte{'\n'}) + 1
}

func lineOffset(data []byte, line int) int {
	if line < 1 {
		return -1
	}
	start := 0
	for i := 1; i < line; i++ {
		next := bytes.IndexByte(data[start:], '\n')
		if next < 0 {
			return -1
		}
		start += next + 1
	}
	if start >= len(data) {
		return -1
	}
	return start
}

func lineEnd(data []byte, start int) int {
	if n := bytes.IndexByte(data[start:], '\n'); n >= 0 {
		return start + n + 1
	}
	return len(data)
}

// Extend outwards from the relevant line. Never split a line, UTF-8
// character or JSON record, even if escaping consumes the entire allowance.
func (p location) window(budget int) (Span, []byte) {
	if p.f == nil || p.offset < 0 || p.offset >= len(p.f.data) || budget <= 0 {
		return Span{}, nil
	}
	data := p.f.data
	first := bytes.LastIndexByte(data[:p.offset], '\n') + 1
	last := lineEnd(data, first)
	limit := min(budget, maxExcerpt)
	for size := limit; size >= last-first; {
		start, end := first, last
		for range 32 {
			before, after := start, end
			if start > 0 {
				prev := bytes.LastIndexByte(data[:start-1], '\n') + 1
				if end-prev <= size {
					start = prev
				}
			}
			if end < len(data) {
				next := lineEnd(data, end)
				if next-start <= size {
					end = next
				}
			}
			if start == before && end == after {
				break
			}
		}
		text := data[start:end]
		line := p.f.before + bytes.Count(data[:start], []byte{'\n'}) + 1
		span := Span{Kind: p.kind, Path: p.f.name, Start: line, End: line + bytes.Count(bytes.TrimSuffix(text, []byte{'\n'}), []byte{'\n'}), Revision: p.revision}
		if p.relatedTo != "" {
			span.RelatedTo = p.relatedTo
			span.ChangedLine = line + bytes.Count(data[start:p.offset], []byte{'\n'})
		}
		row := struct {
			Span
			Text    string `json:"text"`
			Clipped bool   `json:"clipped,omitempty"`
		}{span, string(text), start != 0 || end != len(data) || p.f.size > len(data)}
		encoded, err := json.Marshal(row)
		if err != nil {
			break
		}
		if len(encoded)+1 <= limit {
			if len(bytes.TrimSpace(text)) == 0 {
				return Span{}, nil
			}
			return span, append(encoded, '\n')
		}
		if end-start == last-first {
			break
		}
		size = max(last-first, min(end-start-1, (end-start)*limit/(len(encoded)+1)))
	}
	return Span{}, nil
}

type selectionBuilder struct {
	body    strings.Builder
	spans   []Span
	prior   []Span
	limit   int
	limited bool
}

func includes(set []Span, name, revision string, line int) bool {
	for _, s := range set {
		if s.Path == name && s.Revision == revision && line >= s.Start && line <= s.End {
			return true
		}
	}
	return false
}

func (b *selectionBuilder) add(p location, allowance int) bool {
	if p.f == nil || p.offset < 0 || p.offset >= len(p.f.data) {
		return false
	}
	line := p.line()
	if includes(b.prior, p.f.name, p.revision, line) || includes(b.spans, p.f.name, p.revision, line) {
		return false
	}
	span, encoded := p.window(min(b.limit-b.body.Len(), allowance))
	if len(encoded) == 0 || len(b.spans) >= maxOutputFiles {
		b.limited = true
		return false
	}
	b.body.Write(encoded)
	b.spans = append(b.spans, span)
	return true
}

func (b *selectionBuilder) selection() Selection {
	return Selection{Context: b.body.String(), Spans: b.spans, Limited: b.limited}
}
