package review

import (
	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

// ContextFiles counts distinct paths in the optional current-revision
// excerpts. An edited file stays in Edited even if it supplies context for
// a different pass. None of these counts establish review coverage.
type ContextFiles struct {
	Edited      int `json:"edited"`
	LinkedEdits int `json:"linkedEdits,omitempty"` // subset of Edited shown across passes
	Source      int `json:"source"`
	Tests       int `json:"tests"`
	Docs        int `json:"docs"`
	LookupOnly  int `json:"lookupOnly,omitempty"`
}

func (f ContextFiles) Outside() int { return f.Source + f.Tests + f.Docs }

// Keep names in the transient review only. A progress update copies the
// totals regardless of how many files, passes or retries have occurred.
type contextTally struct {
	paths  map[string]contextPath
	counts ContextFiles
}

type contextPath struct {
	edited, lookupOnly, linked bool
	kind                       string
}

func newContextTally(diff changes.Diff) contextTally {
	if !diff.CanPlanReview() {
		return contextTally{}
	}
	t := contextTally{paths: make(map[string]contextPath, len(diff.Files))}
	for _, f := range diff.Files {
		t.paths[f.Path] = contextPath{edited: true}
	}
	return t
}

// A supplement starts with the requested ranges. Any remaining ranges
// came from the automatic selection. Count a file as lookup-only only
// when no automatic excerpt from it appeared anywhere in the review.
func (t *contextTally) add(spans []briefing.Span, requested int) {
	if t.paths == nil {
		return
	}
	for i, s := range spans {
		if s.Kind == "earlier" || s.Path == "" {
			continue
		}
		f := t.paths[s.Path]
		if f.edited && !f.linked && s.RelatedTo != "" && s.ChangedLine > 0 {
			f.linked = true
			t.counts.LinkedEdits++
		}
		if f.kind == "" {
			switch {
			case f.edited:
				t.counts.Edited++
			case s.Kind == "test":
				t.counts.Tests++
			case s.Kind == "docs" || s.Kind == "guidance":
				t.counts.Docs++
			case s.Kind == "source":
				t.counts.Source++
			default:
				continue
			}
			f.kind = s.Kind
			if !f.edited && i < requested {
				f.lookupOnly = true
				t.counts.LookupOnly++
			}
		} else {
			if f.lookupOnly && i >= requested {
				f.lookupOnly = false
				t.counts.LookupOnly--
			}
			// Automatic selection has test hints from the map that a
			// lookup by exact name can lack. Honor them in either order.
			if !f.edited && f.kind == "source" && s.Kind == "test" {
				f.kind = s.Kind
				t.counts.Source--
				t.counts.Tests++
			}
		}
		t.paths[s.Path] = f
	}
}

func (t contextTally) snapshot() *ContextFiles {
	if t.paths == nil {
		return nil
	}
	files := t.counts
	return &files
}
