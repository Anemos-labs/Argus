package review

import (
	"context"
	"fmt"
	"maps"
	"slices"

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
	TestIdea     *TestIdea              `json:"testIdea,omitempty"`
	LostTests    *codemap.LostTestLinks `json:"lostTests,omitempty"`
	Context      *ContextPreview        `json:"context,omitempty"`
	Groups       *GroupPreview          `json:"groups,omitempty"`
}

// TestIdea is a local prompt to try one compatibility check. It contains
// a screened edit coordinate, counts and fixed instructions only.
type TestIdea struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Change string `json:"change"`
	Try    string `json:"try"`
}

// PreviewEdits keeps a local comparison paired with the exact diff that
// supplied its inputs. Targeted follow-ups can supply only the diff.
type PreviewEdits struct {
	Diff  changes.Diff
	index contractIndex
}

func ReadPreviewEdits(ctx context.Context, dir, base, head string) (PreviewEdits, error) {
	d, index, err := (Config{}).readEdits(ctx, dir, base, head, nil)
	return PreviewEdits{d, index}, err
}

func (r *reviewContext) previewIdea() *TestIdea {
	names := slices.Sorted(maps.Keys(r.contracts))
	spot := r.chooseTarget(names, func(string, int) bool { return true })
	if spot.path == "" {
		return nil
	}
	label, tip := spot.suggestion("", "").instructions()
	if label == "" {
		return nil
	}
	return &TestIdea{Path: spot.path, Line: spot.Line, Change: fmt.Sprintf("%s %d → %d", label, spot.Before, spot.After), Try: tip}
}

// PreviewChange uses the same admission, path screening and grouping code
// as a live PR. No provider, installation or saved policy participates.
// A local preview has no ability to pass a check. Callers
// can skip optional context selection without changing gap detection.
func PreviewChange(ctx context.Context, dir, base, head string, inputs PreviewEdits, maps codemap.Revisions, withContext bool) ChangePreview {
	d := inputs.Diff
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
	r.contracts = inputs.index.admitted(base, head, passes)
	if p.LostTests != nil || withContext || len(r.contracts) > 0 {
		r.scope(d, passes, links...)
		p.LostTests = r.losses
		if len(r.contracts) > 0 {
			r.head = head
			p.TestIdea = r.previewIdea()
		}
	}
	if withContext && len(passes) > 0 {
		p.Groups = previewGroups(d, passes, links, limited)
		p.Context = r.previewContext(ctx, dir, head, passes, after)
	}
	return p
}
