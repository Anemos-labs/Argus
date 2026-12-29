package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

// ReviewCoverage counts each path once. Only a complete, independently
// reviewed pass contributes verified files. No model-supplied text is stored.
type ReviewCoverage struct {
	Completed int           `json:"completed,omitempty"`
	Repacked  int           `json:"repacked,omitempty"`
	Rejected  int           `json:"rejected,omitempty"`
	Ballots   *ballotCounts `json:"ballots,omitempty"`
	Parallel  bool          `json:"parallel,omitempty"`
	Batch     int           `json:"batch,omitempty"`
	Fixtures  int           `json:"fixtures,omitempty"`
	Paths     int           `json:"paths"`
	Verified  int           `json:"verified"`
	Binary    int           `json:"binary"`
	Excluded  int           `json:"excluded"`
	Planned   int           `json:"planned"`
	Started   int           `json:"started"`
	Stop      string        `json:"stop,omitempty"`
}

// An evidence failure excludes the whole path, even when other sections
// were reviewed. Retire it from the shared ledger so subsequent sections
// cannot exclude it again or mark it verified.
func (c *ReviewCoverage) excludePass(remaining map[string]int, files []changes.File) {
	for _, f := range files {
		if remaining[f.Path] > 0 {
			delete(remaining, f.Path)
			c.Excluded++
		}
	}
}

func (c *ReviewCoverage) verifyPass(remaining map[string]int, files []changes.File) {
	for _, f := range files {
		if n := remaining[f.Path]; n > 0 {
			remaining[f.Path] = n - 1
			if n == 1 {
				c.Verified++
			}
		}
	}
}

func (c ReviewCoverage) description() string {
	msg := fmt.Sprintf("Verified %d of %d changed paths in %d of %d passes.", c.Verified, c.Paths, c.Started, c.Planned)
	if c.Parallel && c.Ballots != nil {
		msg = fmt.Sprintf("Verified %d of %d changed paths. %d of %d passes verified.", c.Verified, c.Paths, c.Completed, c.Planned-c.Repacked)
		if c.Rejected > 0 {
			msg += fmt.Sprintf(" %d below the verification threshold.", c.Rejected)
		}
	}
	if c.Fixtures > 0 {
		msg = strings.Replace(msg, "changed paths", "in-scope paths", 1)
		msg += fmt.Sprintf(" %d fixture paths outside model scope.", c.Fixtures)
	}
	if c.Stop != "" {
		msg += " " + c.Stop
	}
	if c.Binary > 0 {
		msg += fmt.Sprintf(" %d binary or non-UTF-8 files need manual inspection.", c.Binary)
	}
	if c.Excluded > 0 {
		msg += fmt.Sprintf(" %d changes could not be supplied safely in full.", c.Excluded)
	}
	return msg + " Incomplete review. Findings stay local."
}

// Prefer application logic over supporting material if a review runs out
// of budget. Keep each group in Git order so neighboring edits stay together.
func passPriority(path string) int {
	switch {
	case strings.HasPrefix(path, "benchmarks/"), strings.Contains(path, "/fixtures/"), strings.HasPrefix(path, "docs/"), strings.EqualFold(filepath.Ext(path), ".md"):
		return 2
	case strings.HasPrefix(path, "tests/"), strings.HasSuffix(path, "_test.go"), strings.Contains(path, "/test/"):
		return 1
	}
	return 0
}

// Long path lists alone can exhaust the 2,048 token completion budget.
// Reserve space for findings by splitting the pass on encoded bytes. The
// limit applies to a single reply, never to the number of changed files.
const batchPathBytes = 1200

func planPasses(diff changes.Diff, restricted bool, pathBudget int) ([]changes.Diff, ReviewCoverage) {
	c := ReviewCoverage{Paths: len(diff.Files), Binary: diff.BinaryFiles}
	var passes []changes.Diff
	groups := [3][]changes.Diff{}
	for _, piece := range diff.Pieces {
		if restricted && piece.Truncated && len(piece.Segments) > 0 && len(piece.Files) == 1 {
			// Screen the whole file before allowing any part to leave.
			if slices.ContainsFunc(piece.Segments, func(part changes.Diff) bool {
				return part.Partial || part.Truncated || sensitive.MatchString(part.Context)
			}) {
				c.Excluded++
				continue
			}
			priority := passPriority(piece.Files[0].Path)
			groups[priority] = append(groups[priority], piece.Segments...)
			continue
		}
		if len(piece.Files) != 1 || piece.Partial || piece.Context == "" || restricted && (piece.Truncated || sensitive.MatchString(piece.Context)) {
			c.Excluded++
			continue
		}
		priority := passPriority(piece.Files[0].Path)
		groups[priority] = append(groups[priority], piece)
	}
	var pending []changes.Diff
	size, paths := 0, 0
	flush := func() {
		if len(pending) > 0 {
			d := changes.JoinPieces(pending)
			if pathBudget > 0 && len(pending) > 1 {
				// Preserve the admitted single-file evidence in memory only.
				// The slice is retired here, never reused for another pass.
				d.Pieces = pending
			}
			passes = append(passes, d)
			pending = nil
			size, paths = 0, 0
		}
	}
	for _, group := range groups {
		for _, piece := range group {
			cost := 0
			if pathBudget > 0 {
				name, _ := json.Marshal(piece.Files[0].Path)
				cost = len(name) + 1
			}
			if len(pending) > 0 && (size+1+len(piece.Context) > maxEvidenceDiff || paths+cost > pathBudget || pending[len(pending)-1].Files[0].Path == piece.Files[0].Path) {
				flush()
			}
			if len(pending) > 0 {
				size++
			}
			pending = append(pending, piece)
			size += len(piece.Context)
			paths += cost
		}
	}
	flush()
	c.Planned = len(passes)
	return passes, c
}

type assessment func(context.Context, Config, string, string, string, string, string, *Outcome, *changes.Diff) (*Report, harness.Stats, error)

// Only the admitted diff metadata identifies targets. Never parse a model
// response, prompt, tool event or mapped neighbor for live path labels.
func (rn *Runner) startPass(pass changes.Diff) {
	rn.stage("review")
	if rn.Targets == nil {
		return
	}
	const limit = 40
	paths := make([]string, 0, min(limit, len(pass.Files)))
	for _, file := range pass.Files {
		if validCitePath(file.Path) && !slices.Contains(paths, file.Path) {
			paths = append(paths, file.Path)
			if len(paths) == limit {
				break
			}
		}
	}
	rn.Targets(paths)
}

func (rn *Runner) reviewPasses(ctx context.Context, src, dir, base string, j webhook.Job, diff changes.Diff, out *Outcome, progress func(string), run assessment) (*Report, error) {
	cfg := rn.Cfg
	cfg.Restricted = out.Restricted
	hints := out.Memory.Context
	if out.Map != nil {
		cfg.RelatedPaths = out.Map.ImpactedPaths
		hints = out.Map.Context(12288) + "\n" + hints
	}
	pathBudget := 0
	if cfg.nativeBatch() {
		pathBudget = batchPathBytes
	}
	scoped, fixtures := modelScope(cfg, j, diff)
	passes, c := planPasses(scoped, cfg.Restricted, pathBudget)
	c.Fixtures = fixtures
	c.Paths -= fixtures
	// Publish immutable progress snapshots, never an in-place counter.
	publish := func() { snapshot := c; out.Coverage = &snapshot }
	publish()
	if len(passes) == 0 {
		return nil, nil
	}
	limit := len(passes)
	if len(cfg.Models) == 0 {
		limit = 1
		if j.Reason == "manual" && j.Approval != nil {
			limit = max(1, j.Approval.Passes)
		}
	}
	combined := &Report{Scan: "review-" + short(out.Head), Commit: out.Head, Base: base, Depth: cfg.Depth, Phase: "done"}
	remaining := map[string]int{}
	for _, batch := range passes {
		for _, f := range batch.Files {
			remaining[f.Path]++
		}
	}
	if cfg.nativeBatch() {
		return rn.parallelPasses(ctx, src, base, out, passes, c, combined, remaining, diff.Partial, progress, harness.Batch)
	}
	for i := range passes {
		if i >= limit {
			c.Stop = "Astra pass budget reached."
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if i > 0 && rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
			c.Stop = "Review settings changed."
			break
		}
		if len(cfg.Models) > 0 {
			// Shares within a pass are split by Mixed. Subsequent passes
			// can only spend the balance reported by all previous groups.
			cfg.Budget = math.Floor((rn.Cfg.Budget-out.CostUSD)*1e6) / 1e6
			if cfg.Budget < float64(len(cfg.Models))/1e6 {
				c.Stop = "Heimdallm budget exhausted."
				break
			}
		}
		c.Started++
		publish()
		rn.startPass(passes[i])
		progress(fmt.Sprintf("Reviewing pass %d of %d · %d of %d paths verified.", i+1, len(passes), c.Verified, c.Paths))
		part := *out
		part.Teams = nil
		rep, stats, err := run(ctx, cfg, src, dir, base, out.Head, hints, &part, &passes[i])
		out.InputTokens += stats.InputTokens
		out.OutputTokens += stats.OutputTokens
		out.Workers += stats.Workers
		out.CostUSD += stats.CostUSD
		out.Teams = mergePassTeams(out.Teams, part.Teams)
		if err != nil {
			if errors.Is(err, ErrEvidenceDiff) || errors.Is(err, ErrEvidenceData) {
				c.excludePass(remaining, passes[i].Files)
				combined.Phase = "partial"
				continue
			}
			if i == 0 {
				return nil, err
			}
			c.Stop = "A reviewer pass failed. No further passes were started."
			break
		}
		if rep == nil || rep.Commit != out.Head || rep.Base != base || rep.Counts.Files != len(passes[i].Files) {
			return nil, errors.New("Reviewer results did not match the selected changes.")
		}
		if len(cfg.Models) > 0 && (stats.CostUSD < 0 || stats.CostUSD > cfg.Budget || math.IsNaN(stats.CostUSD) || math.IsInf(stats.CostUSD, 0)) {
			return nil, errors.New("Heimdallm usage could not be reconciled with the review budget.")
		}
		if complete(rep) {
			c.verifyPass(remaining, passes[i].Files)
			combined.appendPass(rep)
		} else {
			// No nominations from an incomplete team can be displayed,
			// even if a different pass on this revision was successful.
			combined.Phase = "partial"
		}
	}
	if c.Verified != c.Paths || c.Stop != "" || diff.Partial {
		combined.Phase = "partial"
	}
	publish()
	return combined, nil
}

func mergePassTeams(prior, part []TeamEvidence) []TeamEvidence {
	if len(prior) == 0 {
		return slices.Clone(part)
	}
	result := slices.Clone(prior)
	for i, t := range part {
		if i >= len(result) || result[i].Model != t.Model {
			continue
		}
		dest := &result[i]
		dest.Requested += t.Requested
		dest.Responded += t.Responded
		dest.Usable += t.Usable
		dest.InputTokens += t.InputTokens
		dest.OutputTokens += t.OutputTokens
		dest.CostUSD += t.CostUSD
		dest.Nominated += t.Nominated
	}
	return result
}

func (r *Report) appendPass(p *Report) {
	for _, f := range p.Findings {
		f.ID = fmt.Sprintf("F%d", len(r.Findings)+1)
		r.Findings = append(r.Findings, f)
	}
	for _, n := range p.Map.Nodes {
		n.ID = fmt.Sprintf("file-%d", len(r.Map.Nodes)+1)
		r.Map.Nodes = append(r.Map.Nodes, n)
	}
	r.Changes = append(r.Changes, p.Changes...)
	a, b := &r.Counts, p.Counts
	a.Files += b.Files
	a.Shards += b.Shards
	a.Lines += b.Lines
	a.Mapped += b.Mapped
	a.Hunted += b.Hunted
	a.Open += b.Open
	a.Confirmed += b.Confirmed
	a.Unproven += b.Unproven
	a.Leads += b.Leads
}
