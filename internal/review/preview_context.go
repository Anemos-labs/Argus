package review

import (
	"context"
	"slices"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// ContextPreview is local only. A check can show a developer what the
// automatic selector found without saving the source, asking a model for
// more context or claiming to know what a particular provider will receive.
type ContextPreview struct {
	Files            *ContextFiles `json:"files,omitempty"`
	Searchable       int           `json:"searchable"`
	PartlySearchable int           `json:"partlySearchable,omitempty"`
	OnDemand         int           `json:"onDemand,omitempty"`
	Oversized        int           `json:"oversized,omitempty"`
	MissingObjects   int           `json:"missingObjects,omitempty"`
	SearchSkipped    bool          `json:"searchSkipped,omitempty"`
	Limited          bool          `json:"limited,omitempty"`
	Unavailable      bool          `json:"unavailable,omitempty"`
	Passes           []ContextPass `json:"passes"`
}

type ContextPass struct {
	Number      int                   `json:"number"`
	Files       int                   `json:"files"`
	Excerpts    []ContextExcerpt      `json:"excerpts"`
	Suggestions []briefing.Suggestion `json:"suggestions,omitempty"`
	Limited     bool                  `json:"limited,omitempty"`
}

// ContextExcerpt gives one reason this file qualified for the local
// preview. Keep this annotation out of provider inputs and live reports.
type ContextExcerpt struct {
	briefing.Span
	Reason    string   `json:"reason,omitempty"`
	TestRoute []string `json:"testRoute,omitempty"`
}

func previewExcerpt(span briefing.Span, focus briefing.Focus) ContextExcerpt {
	excerpt := ContextExcerpt{Span: span}
	if span.RelatedTo != "" || span.Kind == "changed" || span.Kind == "guidance" {
		return excerpt
	}
	// A direct match can be selected for its call site even when a
	// popular file has more tests than the path sample can hold.
	if focus.Links != nil {
		for _, edit := range focus.Patch.Files {
			if focus.Links(span.Path, edit.Path) {
				if span.Kind == "test" {
					excerpt.Reason = "test_link"
					excerpt.TestRoute = []string{span.Path, edit.Path}
				} else {
					excerpt.Reason = "linked"
				}
				return excerpt
			}
		}
	}
	between := false
	for _, route := range focus.TestRoutes {
		if len(route) < 2 {
			continue
		}
		if span.Kind == "test" && route[0] == span.Path &&
			(len(excerpt.TestRoute) == 0 || len(route) < len(excerpt.TestRoute)) {
			excerpt.TestRoute = route
		} else if slices.Contains(route[1:len(route)-1], span.Path) {
			between = true
		}
	}
	switch {
	case len(excerpt.TestRoute) > 0:
		excerpt.Reason = "test_link"
	case slices.Contains(focus.LostTests, span.Path):
		excerpt.Reason = "lost_test"
	case slices.Contains(focus.Neighbors, span.Path):
		excerpt.Reason = "linked"
	case between:
		excerpt.Reason = "between"
	case slices.Contains(focus.Together, span.Path):
		excerpt.Reason = "together"
	default:
		excerpt.Reason = "text"
	}
	return excerpt
}

// Reuse the local scan for the direct neighbor sample. Calls and test
// paths use the separate index of the selected revision. The live PR
// impact report can include a newer base and use a smaller sample.
func previewLinks(after codemap.ScanReport, sample []changes.Diff) (codemap.Report, bool) {
	const maxLinks = 512
	m := codemap.Report{Head: after.Base, Patterns: after.Patterns}
	edited := map[string]bool{}
	for _, pass := range sample {
		for _, f := range pass.Files {
			edited[f.Path] = true
		}
	}
	seen := map[string]bool{}
	for _, target := range after.Files {
		for _, caller := range target.Callers {
			src := after.Files[caller]
			if !edited[target.Path] && !edited[src.Path] {
				continue
			}
			if len(m.Links) == maxLinks {
				return m, true
			}
			m.Links = append(m.Links, codemap.Link{From: src.Path, To: target.Path, Kind: "local"})
			for _, f := range []codemap.ScanFile{src, target} {
				if !seen[f.Path] {
					seen[f.Path] = true
					if f.Test {
						m.TestPaths = append(m.TestPaths, f.Path)
					} else {
						m.ImpactedPaths = append(m.ImpactedPaths, f.Path)
					}
				}
			}
		}
	}
	return m, after.Partial
}

func (r *reviewContext) previewContext(ctx context.Context, dir, head string, passes []changes.Diff, after codemap.ScanReport) *ContextPreview {
	const maxPasses = 3
	unavailable := func() *ContextPreview { return &ContextPreview{Unavailable: true, Passes: []ContextPass{}} }
	if after.Base != head {
		return unavailable()
	}
	sample := passes[:min(maxPasses, len(passes))]
	out := ContextPreview{Passes: []ContextPass{}}
	m, limited := previewLinks(after, sample)
	for i, d := range sample {
		pass := ContextPass{Number: i + 1, Files: len(d.Files), Excerpts: []ContextExcerpt{}}
		if !r.canSupport(d) {
			out.Passes = append(out.Passes, pass)
			continue
		}
		if err := r.open(ctx, dir, head, nil, &m); err != nil {
			return unavailable()
		}
		focus, impact := r.focus(d, &m, 3<<10)
		selected, err := r.library.Related(ctx, focus, currentBudget(d, "", "", impact))
		if err != nil {
			return unavailable()
		}
		for _, span := range selected.Spans {
			pass.Excerpts = append(pass.Excerpts, previewExcerpt(span, focus))
		}
		// The local preview spends the entire allowance on automatic
		// excerpts. Offer other places to inspect separately from those.
		pass.Suggestions = selected.Suggestions(selected.Spans, briefing.MaxBytes)
		r.files.add(selected.Spans, 0)
		pass.Limited = selected.Limited
		out.Passes = append(out.Passes, pass)
	}
	out.Limited = limited || r.counts.Limited
	out.Searchable = r.counts.Searchable
	out.PartlySearchable = r.counts.PartlySearchable
	out.OnDemand, out.Oversized = r.counts.OnDemand, r.counts.Oversized
	out.MissingObjects = r.counts.MissingObjects
	out.SearchSkipped = r.library == nil
	if !out.SearchSkipped {
		out.Files = r.files.snapshot()
	}
	return &out
}

// Use only direct links between changed files in this local snapshot.
// Live reviews can have a different (sampled) map and different passes.
func editedLinks(d changes.Diff, scan codemap.ScanReport) ([]codemap.Link, bool) {
	edited := make(map[string]bool, len(d.Files))
	for _, f := range d.Files {
		edited[f.Path] = true
	}
	var links []codemap.Link
	for _, to := range scan.Files {
		if !edited[to.Path] {
			continue
		}
		for _, idx := range to.Callers {
			if idx < 0 || idx >= len(scan.Files) {
				continue
			}
			from := scan.Files[idx]
			if edited[from.Path] && from.Path != to.Path {
				if len(links) == codemap.MaxEditLinks {
					return links, true
				}
				links = append(links, codemap.Link{From: from.Path, To: to.Path, Kind: "local"})
			}
		}
	}
	return links, scan.Partial
}
