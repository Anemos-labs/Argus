package changes

import (
	"strconv"
	"strings"
)

// splitEvidence partitions the complete numbered rendering only between
// lines. No shortened line or guessed anchor is eligible. Each fragment
// can cite only HEAD lines actually supplied in that fragment.
func splitEvidence(header, body string, f File, quotes map[int]string) []Diff {
	header += "[One section of this file. Check only the numbered changes below.]\n"
	var result []Diff
	var b strings.Builder
	var listed map[int]string
	var changed bool
	section := f
	section.Lines = nil
	flush := func() {
		if b.Len() == 0 {
			return
		}
		result = append(result, Diff{InventoryComplete: true, Files: []File{section}, ContextOnly: !changed && len(listed) == 0, Context: header + b.String(), quotes: map[string]map[int]string{f.Path: listed}})
		b.Reset()
		listed = nil
		section.Lines = nil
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
		}
	}
	flush()
	return result
}
