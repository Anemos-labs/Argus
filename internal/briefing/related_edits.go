package briefing

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// RelatedEdit is a planning hint. It cannot authorize a path or supply
// text. Only the current revision's library can supply a window.
type RelatedEdit struct {
	Assigned string
	Other    changes.File
}

// Pick a real change, preferably a use or definition of a name from the
// assigned diff. Walk the file once, skipping surviving deletion anchors.
func editedLine(data []byte, edit changes.File, weights map[string]int) (int, int) {
	if !edit.Evidence || edit.Deleted || edit.Gitlink || edit.Omission != "" {
		return -1, 0
	}
	best, score := -1, 0
	offset, line := 0, 1
	for _, span := range edit.Lines {
		for line <= span[1] && offset < len(data) {
			start, n := offset, line
			offset, line = lineEnd(data, start), line+1
			if n < span[0] || !codeLine(data, start) {
				continue
			}
			if _, removed := slices.BinarySearch(edit.DeletionAnchors, n); removed {
				continue
			}
			row := bytes.TrimSpace(data[start:offset])
			if len(bytes.Trim(row, "{}()[];,")) == 0 {
				continue
			}
			value := 1
			for _, word := range strings.FieldsFunc(string(row), func(r rune) bool { return !identifier(r) }) {
				value = max(value, 1+weights[word])
			}
			if value > score {
				best, score = start, value
			}
		}
	}
	return best, score
}

// The planner can use a newer target branch or a packaging dependency.
// Require a direct code link in this exact revision as well. One file
// earns at most one excerpt, even if several assigned edits refer to it.
func (l *Library) relatedChanges(ctx context.Context, focus Focus, assigned map[string]bool, terms []symbol) ([]candidate, error) {
	if len(focus.RelatedEdits) == 0 || focus.Links == nil {
		return nil, ctx.Err()
	}
	weights := make(map[string]int)
	for _, term := range terms {
		if !term.topic {
			weights[term.name] = term.weight
		}
	}
	seen := make(map[string]bool)
	var picks []candidate
	for _, pair := range focus.RelatedEdits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		a, p := pair.Assigned, pair.Other.Path
		if seen[p] || !assigned[a] || assigned[p] || !l.Contains(a) || !l.Contains(p) ||
			isGuide(a) || isGuide(p) || !slices.Contains(focus.Changed, p) ||
			!focus.Links(a, p) && !focus.Links(p, a) {
			continue
		}
		seen[p] = true
		f := l.byPath[p]
		offset, score := editedLine(f.data, pair.Other, weights)
		if offset >= 0 {
			kind := category(p, slices.Contains(focus.Tests, p))
			loc := location{f: f, offset: offset, kind: kind, relatedTo: a}
			picks = append(picks, candidate{location: loc, score: score})
		}
	}
	slices.SortFunc(picks, compareCandidates)
	return picks, ctx.Err()
}

// Reserve at most a quarter of the existing allowance. Keep space for
// unchanged callers, tests and requirements, even with a large fan-out.
func (b *selectionBuilder) addRelated(list []candidate) map[string]bool {
	if len(list) == 0 {
		return nil
	}
	const maxRelated = 6
	full := b.limit
	b.limit /= 4
	shown := make(map[string]bool)
	for i, pick := range list {
		slots := min(maxRelated-len(shown), len(list)-i)
		if slots == 0 || b.limit-b.body.Len() < 128 {
			b.limited = true
			break
		}
		room := min(1024, max(640, (b.limit-b.body.Len())/slots))
		if b.add(pick.location, room) {
			shown[pick.f.name] = true
		}
	}
	b.limit = full
	return shown
}
