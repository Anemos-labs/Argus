package localcheck

import (
	"context"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/testcoverage"
)

// Keep observations distinct from the graph. A file can still report
// execution after losing a link, or have misses despite a direct test.
func (r *Report) testEvidence() map[string]codemap.TestEvidence {
	observations := make(map[string]codemap.TestEvidence)
	if r.Coverage != nil {
		for _, f := range r.Coverage.Files {
			if f.State == "measured" {
				observations[f.Path] = codemap.TestEvidence{
					Measured: true, Missed: f.Lines.Missed > 0 || f.Blocks.Missed > 0,
				}
			}
		}
	}
	if r.Comparison != nil {
		for _, p := range r.Comparison.Lost {
			e := observations[p]
			e.Lost = true
			observations[p] = e
		}
	}
	return observations
}

// The review diff uses the next surviving line (or EOF) for pure deletion
// comments. Remove these anchors from merged ranges before matching results.
func addedRanges(f changes.File) [][2]int {
	if !f.Evidence || f.Deleted || f.Gitlink || f.Omission != "" {
		return nil
	}
	if len(f.DeletionAnchors) == 0 {
		return f.Lines
	}
	var out [][2]int
	anchors := f.DeletionAnchors
	for _, span := range f.Lines {
		start, end := span[0], span[1]
		for len(anchors) > 0 && anchors[0] <= end {
			n := anchors[0]
			anchors = anchors[1:]
			if n > start {
				out = append(out, [2]int{start, n - 1})
			}
			start = max(start, n+1)
		}
		if start <= end {
			out = append(out, [2]int{start, end})
		}
	}
	return out
}

func coverageReport(ctx context.Context, root string, req Request, files []codemap.ScanFile, diff changes.Diff, targets map[string]bool) (*testcoverage.Report, error) {
	edits := map[string][][2]int{}
	for _, f := range diff.Files {
		if targets[f.Path] {
			edits[f.Path] = addedRanges(f)
		}
	}
	sources := make([]testcoverage.Source, 0, len(files))
	for _, f := range files {
		ranges := edits[f.Path]
		sources = append(sources, testcoverage.Source{Path: f.Path, Lines: f.SourceLines, GoPath: f.GoFile, Test: f.Test,
			Selected: !f.Test && (req.Scope == Scan || len(ranges) > 0), Changes: ranges})
	}
	return testcoverage.Read(ctx, root, sources, req.Coverage)
}
