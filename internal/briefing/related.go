package briefing

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// Focus contains only this assignment's edits and map hints. A hint can
// improve ranking but cannot add a file to the screened revision.
type Focus struct {
	Patch     changes.Diff
	Changed   []string // admitted edits across all passes, including this assignment
	Neighbors []string
	Tests     []string
	Together  []string // current paths often edited with an assigned file
}

func category(name string, test bool) string {
	lower := strings.ToLower(name)
	ext := path.Ext(lower)
	switch ext {
	case ".md", ".mdx", ".rst", ".adoc", ".txt":
		return "docs"
	}
	if documentation(path.Base(name)) {
		return "docs"
	}
	stem := strings.TrimSuffix(path.Base(lower), ext)
	if test || strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") ||
		strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") ||
		strings.Contains("/"+lower, "/tests/") || strings.Contains("/"+lower, "/__tests__/") ||
		strings.Contains("/"+lower, "/test/") {
		return "test"
	}
	return "source"
}

type candidate struct {
	location
	score int
}

func compareCandidates(a, b candidate) int {
	return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.f.name, b.f.name))
}

// Collect one match per symbol per file. Rank uncommon names above generic
// helpers. Sharing the scan between all terms keeps memory independent of
// the number of occurrences in any individual blob.
func (l *Library) related(ctx context.Context, focus Focus) (map[string][]candidate, error) {
	terms := l.terms(focus.Patch)
	group := map[string][]candidate{}
	assigned := make(map[string]bool)
	for _, target := range focus.Patch.Files {
		assigned[target.Path] = true
		f := l.byPath[target.Path]
		if f == nil || len(target.Lines) == 0 {
			continue
		}
		offset := lineOffset(f.data, target.Lines[0][0])
		group["changed"] = append(group["changed"], candidate{location: location{f: f, offset: offset, kind: "changed"}})
	}
	guidance, err := l.guidance(ctx, focus, terms, assigned)
	if err != nil {
		return nil, err
	}
	group["guidance"] = guidance
	type hit struct{ index, offset, quality, strength int }
	hits := make([][]hit, len(l.files))
	frequency := make([]int, len(terms))
	for i, f := range l.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if assigned[f.name] || isGuide(f.name) {
			continue
		}
		for j, term := range terms {
			if offset, quality := term.find(f.data); offset >= 0 {
				hits[i] = append(hits[i], hit{index: j, offset: offset, quality: quality})
				frequency[j]++
			}
		}
	}
	for i, f := range l.files {
		if assigned[f.name] || isGuide(f.name) {
			continue
		}
		best, score, offset := 0, 0, 0
		for j, h := range hits[i] {
			weight := terms[h.index].weight
			// Discount ubiquitous names. Multiple distinct matches still
			// matter, especially for requirements prose and test suites.
			strength := 100 * weight * (h.quality + 2) / (frequency[h.index] + 4)
			if terms[h.index].subject && weight >= 6 {
				strength *= 3
			}
			if terms[h.index].topic && strings.Contains(strings.ToLower(path.Base(f.name)), terms[h.index].name) {
				strength += 600
			}
			hits[i][j].strength = strength
			score += strength / 12
		}
		// Prefer several related terms within one excerpt. File-wide
		// overlap alone rewards the longest, broadest helper files.
		for j, h := range hits[i] {
			strength := h.strength
			for k, other := range hits[i] {
				if j != k && max(h.offset, other.offset)-min(h.offset, other.offset) < 1024 {
					strength += other.strength / 2
				}
			}
			if strength > best {
				best, offset = strength, h.offset
			}
		}
		neighbor := slices.Contains(focus.Neighbors, f.name)
		recurring := slices.Contains(focus.Together, f.name)
		if !neighbor && !recurring && best < 180 {
			continue
		}
		score += best
		if neighbor {
			score += 160
		} else if recurring {
			// Give a current test or caller with no matching symbols a
			// chance after stronger matches and direct dependencies.
			score += 80
		}
		k := category(f.name, slices.Contains(focus.Tests, f.name))
		group[k] = append(group[k], candidate{location{f: f, offset: offset, kind: k}, score})
	}
	for _, k := range []string{"source", "test", "docs"} {
		slices.SortFunc(group[k], compareCandidates)
	}
	return group, ctx.Err()
}

// Related alternates between edits, callers or dependencies, tests, local
// guidance and docs. Many changes or callers cannot crowd out every test.
func (l *Library) Related(ctx context.Context, focus Focus, budget int) (Selection, error) {
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	b := selectionBuilder{limit: min(MaxBytes, budget)}
	if budget <= 0 || focus.Patch.OmitExcerpts || focus.Patch.Truncated || focus.Patch.Partial || len(focus.Patch.Files) == 0 {
		return Selection{}, nil
	}
	groups, err := l.related(ctx, focus)
	if err != nil {
		return Selection{}, err
	}
	share := min(2800, max(768, b.limit/6))
	for more := true; more; {
		more = false
		for _, k := range []string{"changed", "source", "test", "guidance", "docs"} {
			list := groups[k]
			if len(list) == 0 {
				continue
			}
			if b.limit-b.body.Len() < 128 || len(b.spans) >= maxOutputFiles {
				b.limited = true
				return b.selection(), nil
			}
			b.add(list[0].location, share)
			groups[k] = list[1:]
			more = more || len(list) > 1
		}
	}
	return b.selection(), ctx.Err()
}
