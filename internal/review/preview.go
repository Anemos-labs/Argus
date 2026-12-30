package review

import (
	"context"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/policy"
)

// ChangePreview describes what could be assigned to a review of these
// objects, independent of any project's provider, path rules or budget.
// It contains no source text and never asserts successful verification.
type ChangePreview struct {
	InventoryComplete bool             `json:"inventoryComplete"`
	Paths             int              `json:"paths"`
	ParallelPasses    int              `json:"parallelPasses"`
	StandardPasses    int              `json:"standardPasses"`
	Binary            int              `json:"binary"`
	Excluded          int              `json:"excluded"`
	Trimmed           int              `json:"trimmed"`
	Omissions         []ReviewOmission `json:"omissions"`
	// The JSON key is retained for existing CLI consumers. These are categories only.
	Requirements []policy.InputChange `json:"requirements"`
	RemovedTests int                  `json:"removedTests"`
	Context      *ContextPreview      `json:"context,omitempty"`
	Groups       *GroupPreview        `json:"groups,omitempty"`
}

// PreviewChange uses the same admission, path screening and grouping code
// as a live PR. No provider, installation or saved policy participates.
// A local preview has no ability to pass a check. Callers
// can skip optional context selection without changing gap detection.
func PreviewChange(ctx context.Context, dir, base, head string, d changes.Diff, after codemap.ScanReport, withContext bool) ChangePreview {
	out := Outcome{Head: head}
	(&Runner{}).checkRequirements(ctx, dir, base, &out, d)
	p := ChangePreview{
		InventoryComplete: d.InventoryComplete, Paths: len(d.Files), Binary: d.BinaryFiles,
		Omissions: []ReviewOmission{}, Requirements: append([]policy.InputChange{}, out.SupplyChain...),
		RemovedTests: out.RemovedTestCount,
	}
	if !d.InventoryComplete || p.Paths == 0 {
		var gaps ReviewCoverage
		for _, f := range d.Files {
			if f.Omission != "" {
				gaps.omit(f.Path, f.Omission)
				if f.Omission != "binary" {
					p.Excluded++
				}
			}
		}
		p.Omissions = append(p.Omissions, gaps.Omissions...)
		return p
	}
	var links []codemap.Link
	limited := true
	if after.Base == head && head != "" {
		links, limited = editedLinks(d, after)
	}
	passes, parallel := planPasses(d, batchPathBytes, links...)
	_, standard := planPasses(d, 0, links...)
	p.StandardPasses, p.ParallelPasses = standard.Planned, parallel.Planned
	p.Trimmed, p.Excluded = parallel.ContextTrimmed, parallel.Excluded
	p.Omissions = append(p.Omissions, parallel.Omissions...)
	if withContext && len(passes) > 0 {
		p.Groups = previewGroups(d, passes, links, limited)
		p.Context = previewContext(ctx, dir, head, d, passes, after)
	}
	return p
}
