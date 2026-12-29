package changes

import (
	"strconv"
	"strings"
)

// MaxDeletionBytes includes the 8 KiB normally reserved for optional HEAD
// excerpts. A removed file has no HEAD excerpt of its own.
const MaxDeletionBytes = maxPrompt + (8 << 10)

// splitEvidence partitions the complete numbered rendering only between
// lines. No shortened line or guessed anchor is eligible. Each fragment
// can cite only HEAD lines actually supplied in that fragment.
func splitEvidence(header, body string, f File, quotes map[int]string) []Diff {
	// Prefer one complete assignment when a deletion fits without the
	// optional excerpt. Never recover an oversized line by shortening it.
	if size := len(header) + len(body); f.Deleted && !f.Gitlink && size > maxPrompt && size <= MaxDeletionBytes {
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
