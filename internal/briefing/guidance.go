package briefing

import (
	"bytes"
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
)

// A reviewed change to a guide is evidence about that change, never a
// standard for the rest of the PR. Only the screened tree can supply one.
var guideNames = [...]string{"REVIEW.md", "AGENTS.md", "CLAUDE.md", "GEMINI.md", "CONTRIBUTING.md"}

func isGuide(name string) bool {
	return slices.Contains(guideNames[:], path.Base(name))
}

// The library file limit can otherwise exclude even a package's only
// guide if its directory sorts late in a large tree. Only reprioritize
// already eligible objects. Per-pass scope is checked again at selection.
func prioritizeGuides(priority []string, candidates []*file, selectFile func(string)) {
	if len(priority) == 0 {
		return
	}
	sorted := slices.Clone(priority)
	slices.Sort(sorted)
	for _, f := range candidates {
		if !isGuide(f.name) {
			continue
		}
		dir, _ := path.Split(f.name)
		if i, _ := slices.BinarySearch(sorted, dir); i < len(sorted) && strings.HasPrefix(sorted[i], dir) {
			selectFile(f.name)
		}
	}
}

var reviewSection = regexp.MustCompile(`(?im)^[ \t]{0,3}#{1,6}[ \t]+(?:(?:code|pull request)[ \t]+)?(?:review(?:s|er|ing)?|requirements?|invariants?|testing|tests?)\b`)

// Prefer guidance about an edited symbol. Otherwise start near a review
// or testing section, even when setup instructions fill the first page.
func guideOffset(f *file, terms []symbol) int {
	best, offset := 0, -1
	for _, term := range terms {
		if !term.subject || term.weight < 6 {
			continue
		}
		if pos, quality := term.find(f.data); pos >= 0 {
			if score := term.weight * (quality + 2); score > best {
				offset, best = pos, score
			}
		}
	}
	if offset >= 0 {
		return offset
	}
	if loc := reviewSection.FindIndex(f.data); loc != nil {
		return loc[0]
	}
	return max(0, bytes.IndexFunc(f.data, func(r rune) bool { return r > ' ' }))
}

// Enumerate parent directories nearest first, taking turns between changed
// files. No directory names become Git arguments or filesystem operations.
func (l *Library) guidance(ctx context.Context, focus Focus, terms []symbol, assigned map[string]bool) ([]candidate, error) {
	changed := make(map[string]bool)
	for _, name := range focus.Changed {
		if isGuide(name) {
			changed[name] = true
		}
	}
	var dirs []string
	queued := map[string]bool{}
	queue := func(dir string) {
		if !queued[dir] {
			queued[dir] = true
			dirs = append(dirs, dir)
		}
	}
	for _, f := range focus.Patch.Files {
		if SourceCandidate(f.Path) {
			queue(path.Dir(f.Path))
		}
	}
	var rows [][]*file
	for i := 0; i < len(dirs); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := dirs[i]
		var row []*file
		for _, base := range guideNames {
			name := path.Join(dir, base)
			if f := l.byPath[name]; f != nil && !assigned[name] && !changed[name] {
				row = append(row, f)
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
		if dir != "." {
			queue(path.Dir(dir))
		}
	}
	var result []candidate
	for column := range guideNames {
		for _, row := range rows {
			if column < len(row) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				f := row[column]
				result = append(result, candidate{location: location{f: f, offset: guideOffset(f, terms), kind: "guidance"}})
			}
		}
	}
	return result, nil
}
