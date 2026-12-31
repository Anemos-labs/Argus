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
	InventoryComplete  bool             `json:"inventoryComplete"`
	FileListIncomplete bool             `json:"fileListIncomplete,omitempty"`
	Paths              int              `json:"paths"`
	ParallelPasses     int              `json:"parallelPasses"`
	StandardPasses     int              `json:"standardPasses"`
	Binary             int              `json:"binary"`
	Excluded           int              `json:"excluded"`
	Redacted           int              `json:"redacted,omitempty"`
	Trimmed            int              `json:"trimmed"`
	Omissions          []ReviewOmission `json:"omissions"`
	// The JSON key is retained for existing CLI consumers. These are categories only.
	Requirements []policy.InputChange   `json:"requirements"`
	RemovedTests int                    `json:"removedTests"`
	LostTests    *codemap.LostTestLinks `json:"lostTests,omitempty"`
	Context      *ContextPreview        `json:"context,omitempty"`
	Groups       *GroupPreview          `json:"groups,omitempty"`
}

// PreviewChange uses the same admission, path screening and grouping code
// as a live PR. No provider, installation or saved policy participates.
// A local preview has no ability to pass a check. Callers
// can skip optional context selection without changing gap detection.
func PreviewChange(ctx context.Context, dir, base, head string, d changes.Diff, maps codemap.Revisions, withContext bool) ChangePreview {
	after := maps.After
	out := Outcome{Head: head}
	(&Runner{}).checkRequirements(ctx, dir, base, &out, d)
	p := ChangePreview{
		InventoryComplete: d.InventoryComplete, FileListIncomplete: !d.CanPlanReview(), Paths: len(d.Files), Binary: d.BinaryFiles,
		Omissions: []ReviewOmission{}, Requirements: append([]policy.InputChange{}, out.SupplyChain...),
		RemovedTests: out.RemovedTestCount,
	}
	if p.FileListIncomplete || p.Paths == 0 {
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
		if d.InventoryComplete && maps.Before.Base == base && base != "" {
			edited := make(map[string]bool, len(d.Files))
			for _, f := range d.Files {
				edited[f.Path] = true
			}
			p.LostTests = maps.CompareTestLinks().Summary(edited)
			if p.LostTests != nil {
				// Local comparisons can use temporary commits for staged edits.
				p.LostTests.Base = ""
			}
		}
	}
	passes, parallel := planPasses(d, batchPathBytes, links...)
	_, standard := planPasses(d, 0, links...)
	p.StandardPasses, p.ParallelPasses = standard.Planned, parallel.Planned
	p.Trimmed, p.Excluded = parallel.ContextTrimmed, parallel.Excluded
	p.Redacted = parallel.Redacted
	p.Omissions = append(p.Omissions, parallel.Omissions...)
	r := reviewContext{links: after.ReviewLinks, losses: p.LostTests}
	if p.LostTests != nil || withContext {
		r.scope(d, passes, links...)
		p.LostTests = r.losses
	}
	if withContext && len(passes) > 0 {
		p.Groups = previewGroups(d, passes, links, limited)
		p.Context = r.previewContext(ctx, dir, head, passes, after)
	}
	return p
}
