package changes

import (
	"strconv"
	"strings"
)

// MaxExpandedBytes borrows 8 KiB from the optional excerpt allowance.
// This is reserved for an intact deletion or an otherwise indivisible
// change (including a required surviving deletion anchor).
const MaxExpandedBytes = maxPrompt + (8 << 10)

// WideChange is true only for the exact unabridged, single-file rendering
// produced from the mandatory rows after ordinary splitting failed.
func (d Diff) WideChange() bool {
	return d.expanded != "" && d.expanded == d.Context && d.OmitExcerpts &&
		len(d.Files) == 1 && !d.Files[0].Gitlink && !d.Files[0].Redacted &&
		d.InventoryComplete && !d.Partial && !d.Truncated
}

// Try normal sections first. When one mandatory line exceeds their
// capacity, keep the entire change in one packet if it fits without the
// optional context. Never increase the allowance for unrelated files.
func requiredSections(header, body string, f File, quotes map[int]string) []Diff {
	parts := splitEvidence(header, body, f, quotes)
	if len(parts) == 0 && !f.Gitlink && len(header)+len(body) <= MaxExpandedBytes {
		text := header + body
		return []Diff{{InventoryComplete: true, Files: []File{f}, Context: text, expanded: text,
			OmitExcerpts: true, quotes: map[string]map[int]string{f.Path: quotes}}}
	}
	for j := range parts {
		parts[j].OmitExcerpts = true
	}
	return parts
}

// A long unchanged row can force a small edit into many independent
// assignments. Keep the changed rows, hunk headers and surviving deletion
// anchors together when they fit. Use remaining space for whole nearby
// lines, shortest first. The original sections are still screened in full.
func compactContext(header, body string, quotes map[int]string) string {
	const note = "[Some unchanged lines omitted. All edits are shown.]\n"
	if len(header)+len(note) >= maxPrompt || len(quotes) == 0 {
		return ""
	}
	// Match the ordinary rendering's 512-byte source line allowance. Even
	// the widest line numbers and ending labels fit in the extra 32 bytes.
	const labelBytes = 32
	var costs [maxPromptLine + labelBytes + 1]int
	optional := func(row string) bool {
		if row[0] != ' ' {
			return false
		}
		raw, _, ok := strings.Cut(row[1:], "|")
		n, err := strconv.Atoi(raw)
		_, anchor := quotes[n]
		return ok && err == nil && n > 0 && !anchor
	}
	free := maxPrompt - len(header) - len(note)
	for row := range strings.Lines(body) {
		if !optional(row) {
			free -= len(row)
			if free < 0 {
				return ""
			}
		} else if len(row) < len(costs) {
			costs[len(row)] += len(row)
		}
	}
	maximum := 0
	for size, cost := range costs {
		if cost > free {
			break
		}
		maximum = size
		free -= cost
	}
	var text strings.Builder
	text.WriteString(header)
	text.WriteString(note)
	for row := range strings.Lines(body) {
		if len(row) <= maximum || !optional(row) {
			text.WriteString(row)
		}
	}
	if text.Len() > maxPrompt {
		return ""
	}
	return text.String()
}

// CompactReview offers one complete change after every original section
// has passed the reviewer's privacy checks. Retain the original file's
// line ranges and quotes. No clipped or hidden edit is eligible.
func (d Diff) CompactReview() (Diff, bool) {
	if d.compact == "" || !d.InventoryComplete || d.Partial || !d.Truncated || len(d.Files) != 1 || d.Files[0].Redacted || d.OmitExcerpts {
		return Diff{}, false
	}
	d.Context, d.compact = d.compact, ""
	d.Segments = nil
	d.Truncated = false
	return d, true
}

// splitEvidence partitions the complete numbered rendering only between
// lines. No shortened line or guessed anchor is eligible. Each fragment
// can cite only HEAD lines actually supplied in that fragment.
func splitEvidence(header, body string, f File, quotes map[int]string) []Diff {
	// Prefer one complete assignment when a deletion fits without the
	// optional excerpt. Never recover an oversized line by shortening it.
	if size := len(header) + len(body); f.Deleted && !f.Gitlink && size > maxPrompt && size <= MaxExpandedBytes {
		return []Diff{{InventoryComplete: true, Files: []File{f}, Context: header + body}}
	}
	header += "[One section of this file. Check only the numbered changes below.]\n"
	var result []Diff
	var b strings.Builder
	var listed map[int]string
	var changed bool
	section := f
	section.Lines = nil
	section.DeletionAnchors = nil
	flush := func() {
		if b.Len() == 0 {
			return
		}
		result = append(result, Diff{InventoryComplete: true, Files: []File{section}, ContextOnly: !changed && len(listed) == 0, Context: header + b.String(), quotes: map[string]map[int]string{f.Path: listed}})
		b.Reset()
		listed = nil
		section.Lines = nil
		section.DeletionAnchors = nil
		changed = false
	}
	for line := range strings.Lines(body) {
		if len(header)+len(line) > maxPrompt {
			return nil
		}
		if len(header)+b.Len()+len(line) > maxPrompt {
			flush()
		}
		b.WriteString(line)
		changed = changed || line[0] == '+' || line[0] == '-'
		if line[0] != '+' && line[0] != ' ' {
			continue
		}
		raw, _, ok := strings.Cut(line[1:], "|")
		if !ok {
			return nil
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil
		}
		if text, ok := quotes[n]; ok {
			if listed == nil {
				listed = make(map[int]string)
			}
			listed[n] = text
			section.anchor(n, n)
			if line[0] == ' ' {
				section.DeletionAnchors = append(section.DeletionAnchors, n)
			}
		}
	}
	flush()
	return result
}

// WithoutSurrounding removes only optional numbered rows from a ReadReview
// piece. The renderer uses a space for unchanged lines, including surviving
// deletion anchors. Never drop anchors, additions, removals or metadata.
// Preserve the original line numbers and ranges for the reviewer.
func (d Diff) WithoutSurrounding() (Diff, bool) {
	if !d.InventoryComplete || d.Partial || d.Truncated || len(d.Files) != 1 || d.quotes == nil || len(d.Pieces) != 0 || len(d.Segments) != 0 {
		return d, false
	}
	path := d.Files[0].Path
	var out strings.Builder
	for row := range strings.Lines(d.Context) {
		if row[0] == ' ' {
			raw, _, ok := strings.Cut(row[1:], "|")
			n, err := strconv.Atoi(raw)
			if !ok || err != nil || n <= 0 || strconv.Itoa(n) != raw {
				return d, false
			}
			if _, required := d.Quote(path, n); !required {
				continue
			}
		}
		out.WriteString(row)
	}
	if out.Len() == len(d.Context) {
		return d, false
	}
	d.Context = out.String()
	return d, true
}
