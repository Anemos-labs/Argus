package review

import (
	"strconv"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
)

// Each selected model still needs a worker on the retained files. A model
// that only reviewed a missing file cannot stand in for a second opinion.
func retainedModels(models []string, workers map[string]ballot, assigned map[string]bool, gaps map[string]string) bool {
	if len(models) == 0 || len(gaps) == len(assigned) {
		// A group with no retained files can still explain the gaps.
		return true
	}
	seen := make(map[string]bool, len(models))
	for id, w := range workers {
		model, _, ok := strings.Cut(id, "/")
		if !ok || seen[model] {
			continue
		}
		for _, p := range w.Checked {
			if assigned[p] && gaps[p] == "" {
				seen[model] = true
				break
			}
		}
	}
	for m := range models {
		if !seen["m"+strconv.Itoa(m+1)] {
			return false
		}
	}
	return true
}

// A pass is separable only when assemble accounted for every shortfall
// against a specific assigned path. Keep the original findings, citations
// and independent verdicts intact. Never infer coverage from a finding.
func (r *Report) verifiedPart(d changes.Diff) (*Report, []changes.File) {
	if r == nil || r.Phase != "partial" || len(r.gaps) == 0 || len(r.gaps) >= len(d.Files) ||
		d.Partial || d.Truncated || len(r.Changes) != len(d.Files) || len(r.Map.Nodes) != len(d.Files) {
		return nil, nil
	}
	part := &Report{Scan: r.Scan, Commit: r.Commit, Base: r.Base, Depth: r.Depth, Phase: "done"}
	var files []changes.File
	for i, file := range d.Files {
		if r.Changes[i].File != file.Path || r.Map.Nodes[i].Label != file.Path {
			return nil, nil
		}
		if r.gaps[file.Path] != "" {
			continue
		}
		files = append(files, file)
		part.Changes = append(part.Changes, r.Changes[i])
		part.Map.Nodes = append(part.Map.Nodes, r.Map.Nodes[i])
		for _, lines := range file.Lines {
			part.Counts.Lines += lines[1] - lines[0] + 1
		}
	}
	part.Counts.Files, part.Counts.Shards = len(files), len(files)
	part.Counts.Mapped, part.Counts.Hunted = len(files), len(files)
	for _, f := range r.Findings {
		if f.Anchor == nil {
			return nil, nil
		}
		if r.gaps[f.Anchor.File] != "" {
			continue
		}
		part.Findings = append(part.Findings, f)
		if f.Status == "confirmed" {
			part.Counts.Confirmed++
		} else {
			part.Counts.Unproven++
		}
	}
	part.Counts.Leads = len(part.Findings)
	return part, files
}

// Merge only sections covered by the report. The same per-file ledger
// counts sections from ordinary passes, partial groups and targeted retries.
func (c *ReviewCoverage) retain(remaining map[string]int, combined, report *Report, d changes.Diff) bool {
	if report == nil || report.Commit != combined.Commit || report.Base != combined.Base {
		return false
	}
	for path, reason := range report.gaps {
		if c.causes == nil {
			c.causes = map[string]string{}
		}
		c.causes[path] = reason
	}
	part, files := report.verifiedPart(d)
	if !complete(part) {
		return false
	}
	c.PartialPasses++
	c.credit(remaining, files)
	combined.appendPass(part)
	return true
}
