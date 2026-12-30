package review

import (
	"context"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// ContextPreview is local only. A check can show a developer what the
// automatic selector found without saving the source, asking a model for
// more context or claiming to know what a particular provider will receive.
type ContextPreview struct {
	Files         *ContextFiles `json:"files,omitempty"`
	Searchable    int           `json:"searchable"`
	SearchSkipped bool          `json:"searchSkipped,omitempty"`
	Limited       bool          `json:"limited,omitempty"`
	Unavailable   bool          `json:"unavailable,omitempty"`
	Passes        []ContextPass `json:"passes"`
}

type ContextPass struct {
	Number   int             `json:"number"`
	Files    int             `json:"files"`
	Excerpts []briefing.Span `json:"excerpts"`
	Limited  bool            `json:"limited,omitempty"`
}

// Reuse the local scan instead of building another map. Only direct edges
// touching this sample can affect focus. The local map may be more complete
// than the live PR map, which can use a newer base and a smaller sample.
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

func previewContext(ctx context.Context, dir, head string, diff changes.Diff, passes []changes.Diff, after codemap.ScanReport) *ContextPreview {
	const maxPasses = 3
	unavailable := func() *ContextPreview { return &ContextPreview{Unavailable: true, Passes: []ContextPass{}} }
	if after.Base != head {
		return unavailable()
	}
	sample := passes[:min(maxPasses, len(passes))]
	r := reviewContext{}
	r.scope(diff, passes)
	out := ContextPreview{Passes: []ContextPass{}}
	m, limited := previewLinks(after, sample)
	for i, d := range sample {
		pass := ContextPass{Number: i + 1, Files: len(d.Files), Excerpts: []briefing.Span{}}
		if d.OmitExcerpts || len(d.Context) > maxEvidenceDiff {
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
		pass.Excerpts = append(pass.Excerpts, selected.Spans...)
		r.files.add(selected.Spans, 0)
		pass.Limited = selected.Limited
		out.Passes = append(out.Passes, pass)
	}
	out.Limited = limited || r.counts.Limited
	out.Searchable = r.counts.Searchable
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
