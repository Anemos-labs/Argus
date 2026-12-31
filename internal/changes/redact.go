package changes

import (
	"strconv"
	"strings"
)

// RedactRows replaces whole numbered source rows in one complete review
// section. Keep the original Git object and its quote map untouched for
// policy checks. Rebuild the model's citation set from visible rows only,
// including when the section is later split out for another attempt.
//
// hide receives the physical line number on its own side of the diff
// and the rendered text without its line marker or number.
// A caller must screen the result again before sending it anywhere.
func (d Diff) RedactRows(hide func(int, string) bool) (Diff, int, bool) {
	if hide == nil || !d.InventoryComplete || d.Truncated || d.Partial || len(d.Files) != 1 ||
		len(d.Pieces) != 0 || len(d.Segments) != 0 || d.quotes == nil || d.Files[0].Gitlink {
		return Diff{}, 0, false
	}
	f := d.Files[0]
	f.Lines, f.DeletionAnchors = nil, nil
	f.Redacted, f.Evidence = true, false
	visible := map[int]string{}
	first := 0
	var text strings.Builder
	for row := range strings.Lines(d.Context) {
		if strings.HasPrefix(row, "--- ") || strings.HasPrefix(row, "+++ ") ||
			(row[0] != '+' && row[0] != '-' && row[0] != ' ') {
			text.WriteString(row)
			continue
		}
		raw, body, ok := strings.Cut(row[1:], "|")
		n, err := strconv.Atoi(raw)
		if !ok || err != nil || n <= 0 || strconv.Itoa(n) != raw || !strings.HasSuffix(body, "\n") {
			return Diff{}, 0, false
		}
		quote, anchored := d.Quote(f.Path, n)
		if row[0] == '+' && !anchored {
			return Diff{}, 0, false
		}
		// No clipped, escaped, or mislabeled row can introduce a new quote.
		// Unusual line endings use a different representation. If one is
		// also sensitive, withhold that file.
		if row[0] != '-' && anchored && strings.TrimSuffix(body, "\n") != quote {
			return Diff{}, 0, false
		}
		if hide(n, strings.TrimSuffix(body, "\n")) {
			if first == 0 && row[0] == '+' {
				first = n
			}
			text.WriteString("[hidden]\n")
			continue
		}
		text.WriteString(row)
		if row[0] == '-' || !anchored {
			continue
		}
		visible[n] = quote
		f.anchor(n, n)
		if row[0] == ' ' {
			f.DeletionAnchors = append(f.DeletionAnchors, n)
		} else if strings.TrimSpace(quote) != "" {
			f.Evidence = d.Files[0].Evidence
		}
	}
	d.Files = []File{f}
	d.quotes = map[string]map[int]string{f.Path: visible}
	d.Context, d.OmitExcerpts, d.expanded = text.String(), true, ""
	// Never send a section consisting of removals and gaps alone. A hidden
	// replacement could otherwise be mistaken for a deliberate deletion.
	d.ContextOnly = !f.Evidence
	return d, first, true
}
