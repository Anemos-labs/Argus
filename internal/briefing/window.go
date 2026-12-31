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

type excerptRow struct {
	Span
	Text    string `json:"text"`
	Clipped bool   `json:"clipped,omitempty"`
}

// Numbered labels current-revision lines for reviewers who can cite
// supporting evidence. Fit whole excerpts first. The extra byte allowance
// can add labels but cannot displace code, alter coordinates or clip a row.
func (p Selection) Numbered(extra int) string {
	if extra <= 0 || len(p.Spans) == 0 {
		return p.Context
	}
	var b strings.Builder
	i := 0
	for row := range strings.Lines(p.Context) {
		var e excerptRow
		if i >= len(p.Spans) || json.Unmarshal([]byte(row), &e) != nil || e.Span != p.Spans[i] {
			return p.Context
		}
		i++
		if e.Revision != "" || e.Start < 1 || e.Text == "" {
			b.WriteString(row)
			continue
		}
		var lines strings.Builder
		n := e.Start
		for line := range strings.Lines(e.Text) {
			fmt.Fprintf(&lines, "%d|%s", n, line)
			n++
		}
		added := lines.Len() - len(e.Text)
		if n-1 != e.End || added > extra {
			b.WriteString(row)
			continue
		}
		e.Text = lines.String()
		numbered, err := json.Marshal(e)
		if err != nil || len(numbered)+1 != len(row)+added {
			b.WriteString(row)
			continue
		}
		extra -= added
		b.Write(numbered)
		b.WriteByte('\n')
	}
	return b.String()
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

const windowRadius = 32

// Extend outwards from the relevant line. Never split a line, UTF-8
// character or JSON record, even if escaping consumes the entire allowance.
func (p location) window(budget int) (Span, []byte) {
	return p.windowWithin(budget, windowRadius, windowRadius)
}

func (p location) windowWithin(budget, above, below int) (Span, []byte) {
	if p.f == nil || p.offset < 0 || p.offset >= len(p.f.data) || budget <= 0 {
		return Span{}, nil
	}
	data := p.f.data
	first := bytes.LastIndexByte(data[:p.offset], '\n') + 1
	if data[first] == 0 {
		return Span{}, nil
	}
	last := lineEnd(data, first)
	limit := min(budget, maxExcerpt)
	for size := limit; size >= last-first; {
		start, end := first, last
		for i := range windowRadius {
			before, after := start, end
			if i < above && start > 0 {
				prev := bytes.LastIndexByte(data[:start-1], '\n') + 1
				if data[prev] != 0 && end-prev <= size {
					start = prev
				}
			}
			if i < below && end < len(data) && data[end] != 0 {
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
		row := excerptRow{span, string(text), start != 0 || end != len(data) || p.f.size > len(data)}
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
	// Further edits in the same file may fall just outside an
	// earlier excerpt. Don't spend the next allowance on repeated lines.
	above, below := windowRadius, windowRadius
	if p.kind == "changed" {
		for _, s := range b.spans {
			if s.Path != p.f.name || s.Revision != p.revision {
				continue
			}
			if s.End < line {
				above = min(above, line-s.End-1)
			} else {
				below = min(below, s.Start-line-1)
			}
		}
	}
	span, encoded := p.windowWithin(min(b.limit-b.body.Len(), allowance), above, below)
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
