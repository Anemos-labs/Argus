package review

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

// ReviewOmission is local run metadata. Public reports use the counts only.
type ReviewOmission struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Cause  string `json:"cause,omitempty"`
	Source string `json:"source,omitempty"`
	Line   int    `json:"line,omitempty"`
}

const maxReviewOmissions = 100

// ReviewCoverage counts each path once, after all its sections pass.
// No model-supplied text is stored.
type ReviewCoverage struct {
	causes          map[string]string
	Completed       int           `json:"completed,omitempty"`
	PartialPasses   int           `json:"partialPasses,omitempty"`
	Repacked        int           `json:"repacked,omitempty"` // superseded passes, including deletion retries
	DeletionRetries int           `json:"deletionRetries,omitempty"`
	Rejected        int           `json:"rejected,omitempty"`
	FinalFailures   int           `json:"finalFailures,omitempty"`  // rejected passes after reader quorum
	FinalRetries    int           `json:"finalRetries,omitempty"`   // individual format retries
	FinalRecovered  int           `json:"finalRecovered,omitempty"` // valid replacements, before coverage checks
	Ballots         *ballotCounts `json:"ballots,omitempty"`
	Parallel        bool          `json:"parallel,omitempty"`
	Batch           int           `json:"batch,omitempty"`
	Fixtures        int           `json:"fixtures,omitempty"`
	Paths           int           `json:"paths"`
	Verified        int           `json:"verified"`
	Binary          int           `json:"binary"`
	DesktopFiles    int           `json:"desktopFiles,omitempty"` // subset of Binary, by filename only
	PreviewFiles    int           `json:"previewFiles,omitempty"` // other binary paths named like images or PDFs
	Excluded        int           `json:"excluded"`
	OverLimit       int           `json:"overLimit,omitempty"`
	Missing         int           `json:"missing,omitempty"`
	Unsupported     int           `json:"unsupported,omitempty"`
	ContextTrimmed  int           `json:"contextTrimmed,omitempty"`
	// Withheld and Redacted are subsets of Excluded. ReviewedInPart
	// counts redacted paths whose remaining sections all passed.
	Withheld       int              `json:"withheld,omitempty"`
	Redacted       int              `json:"redacted,omitempty"`
	ReviewedInPart int              `json:"reviewedInPart,omitempty"`
	Planned        int              `json:"planned"`
	Started        int              `json:"started"`
	Stop           string           `json:"stop,omitempty"`
	Omissions      []ReviewOmission `json:"omissions,omitempty"`
}

func (c *ReviewCoverage) omit(path, reason string) {
	if len(c.Omissions) >= maxReviewOmissions || !validCitePath(path) || externalURL.MatchString(path) ||
		strings.ContainsAny(path, "<>") || slices.ContainsFunc(c.Omissions, func(o ReviewOmission) bool { return o.Path == path }) {
		return
	}
	o := ReviewOmission{Path: path, Reason: reason}
	if reason == "unverified" {
		o.Cause = c.causes[path]
	} else if reason == "binary" {
		o.Cause = binaryKind(path)
	}
	c.Omissions = append(c.Omissions, o)
}

// These names help explain skipped binary files. A name can never
// remove a change from the inventory or count as verified coverage.
func binaryKind(name string) string {
	switch filepath.Base(name) {
	case ".DS_Store":
		return "finder"
	case "Thumbs.db", "ehthumbs.db":
		return "thumbnails"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".bmp", ".ico", ".psd", ".tif", ".tiff":
		return "image"
	case ".pdf":
		return "pdf"
	}
	return ""
}

func (c ReviewCoverage) binaryOnly() bool {
	return c.Binary > 0 && c.Verified >= 0 && c.Paths > c.Verified &&
		c.Binary == c.Paths-c.Verified && c.Excluded == 0 && c.Stop == ""
}

func (c ReviewCoverage) desktopOnly() bool {
	return c.binaryOnly() && c.DesktopFiles == c.Binary && c.PreviewFiles == 0
}

func (c ReviewCoverage) previewOnly() bool {
	return c.binaryOnly() && c.PreviewFiles == c.Binary && c.DesktopFiles == 0
}

func (c ReviewCoverage) knownBinaries() bool {
	return c.desktopOnly() || c.previewOnly()
}

// Record the reader's explicit reasons, independent of pass grouping or
// fixture exclusions. Counts cover all paths even if names are withheld.
func (c *ReviewCoverage) recordInputs(d changes.Diff) {
	if !d.CanPlanReview() {
		return
	}
	for _, f := range d.Files {
		switch f.Omission {
		case "binary":
			switch binaryKind(f.Path) {
			case "finder", "thumbnails":
				c.DesktopFiles++
			case "image", "pdf":
				c.PreviewFiles++
			}
		case "size", "lines", "diff":
			c.OverLimit++
			c.Excluded++
		case "unsupported":
			c.Unsupported++
			c.Excluded++
		case "missing":
			c.Missing++
			c.Excluded++
		default:
			continue
		}
		c.omit(f.Path, f.Omission)
	}
}

// Deleted files only exist at the actual fork point, not necessarily the
// current tip of the target branch. Never link an unsupported object.
func (c *ReviewCoverage) locateRemoved(d changes.Diff, base string) {
	if len(c.Omissions) == 0 || !objectID.MatchString(base) || strings.Trim(base, "0") == "" {
		return
	}
	removed := map[string]bool{}
	for _, f := range d.Files {
		if f.Deleted {
			removed[f.Path] = true
		}
	}
	for i, o := range c.Omissions {
		if removed[o.Path] && o.Reason != "unsupported" {
			c.Omissions[i].Source = base
		}
	}
}

func (c ReviewCoverage) publish(out *Outcome) {
	c.causes = nil
	c.Omissions = slices.Clone(c.Omissions)
	out.Coverage = &c
}

// Only the final ledger knows which admitted paths never reached quorum.
// Iterate the original passes in order. Repacked passes share this ledger.
func (c *ReviewCoverage) finish(out *Outcome, remaining map[string]int, passes []changes.Diff, base string) {
	for _, pass := range passes {
		for _, file := range pass.Files {
			if remaining[file.Path] > 0 {
				before := len(c.Omissions)
				c.omit(file.Path, "unverified")
				// A removed path exists at the actual fork point, which can
				// differ from both the PR head and the current base tip.
				source := out.Head
				if file.Deleted {
					source = base
				}
				if len(c.Omissions) > before && objectID.MatchString(source) && strings.Trim(source, "0") != "" {
					c.Omissions[before].Source = source
				}
			}
		}
	}
	c.publish(out)
}

func (c *ReviewCoverage) excludePiece(piece changes.Diff, gap ReviewOmission) {
	reason := gap.Reason
	c.Excluded++
	switch reason {
	case "wide":
		c.OverLimit++
	case "withheld":
		c.Withheld++
	case "redacted":
		c.Redacted++
	}
	if len(piece.Files) == 1 {
		before := len(c.Omissions)
		c.omit(piece.Files[0].Path, reason)
		if len(c.Omissions) > before && (reason == "withheld" || reason == "redacted") {
			c.Omissions[before].Line = gap.Line
			c.Omissions[before].Cause = gap.Cause
		}
	}
}

// An evidence failure excludes the whole path, even when other sections
// were reviewed. Retire it from the shared ledger so subsequent sections
// cannot exclude it again or mark it verified.
func (c *ReviewCoverage) excludePass(remaining map[string]int, files []changes.File) {
	for _, f := range files {
		if remaining[f.Path] > 0 {
			delete(remaining, f.Path)
			if f.Redacted {
				continue
			}
			c.Excluded++
			c.omit(f.Path, "incomplete")
		}
	}
}

func (c *ReviewCoverage) verifyPass(remaining map[string]int, files []changes.File) {
	c.Completed++
	c.credit(remaining, files)
}

func (c *ReviewCoverage) credit(remaining map[string]int, files []changes.File) {
	for _, f := range files {
		if n := remaining[f.Path]; n > 0 {
			remaining[f.Path] = n - 1
			if n == 1 && f.Redacted {
				c.ReviewedInPart++
			} else if n == 1 {
				c.Verified++
			}
		}
	}
}

// HasReviewedFiles permits a partial report after visible sections
// passed. Full coverage still requires every changed path in Verified.
func (c *ReviewCoverage) HasReviewedFiles() bool {
	return c != nil && (c.Verified > 0 || c.ReviewedInPart > 0 && c.ReviewedInPart <= c.Redacted && c.Redacted <= c.Paths)
}

const reviewTimeLimit = "Argus reached the review time limit."

func (c ReviewCoverage) hasResults() bool {
	return c.Completed > 0 || c.PartialPasses > 0
}

// A deadline ends model work. Keep only sections that already cleared all
// checks. Queue cancellation and a superseding push still discard results.
func (c *ReviewCoverage) timedOut(ctx context.Context) bool {
	if context.Cause(ctx) != context.DeadlineExceeded {
		return false
	}
	c.Stop = reviewTimeLimit
	return true
}

func (c ReviewCoverage) result(r *Report, partial bool) *Report {
	// A large path may occupy multiple passes. The per-path ledger, not
	// the number of sections in the combined report, counts whole files.
	r.Counts.Files = c.Verified
	if c.Verified != c.Paths || c.Stop != "" || partial {
		r.Phase = "partial"
	}
	return r
}

// Only fixed descriptions and counts may leave the console. The same
// limits apply whether one file or the combined change used the budget.
func (c ReviewCoverage) inputNotice() string {
	var parts []string
	if c.previewOnly() {
		if c.Binary == 1 {
			return "Argus skipped one binary file. Its name suggests an image or PDF."
		}
		return fmt.Sprintf("Argus skipped %d binary files. Their names suggest images or PDFs.", c.Binary)
	}
	if c.desktopOnly() {
		return fmt.Sprintf("Argus skipped %d binary %s that look%s like desktop metadata.", c.Binary, plural(c.Binary, "file", "files"), plural(c.Binary, "s", ""))
	}
	if c.FinalFailures > 0 && c.FinalFailures <= c.Rejected {
		parts = append(parts, fmt.Sprintf("Reviewers returned answers, but %d final %s could not be verified.", c.FinalFailures, plural(c.FinalFailures, "check", "checks")))
	}
	if c.Missing > 0 {
		parts = append(parts, fmt.Sprintf("Git could not return the contents of %d %s.", c.Missing, plural(c.Missing, "file", "files")))
	}
	if c.OverLimit > 0 {
		parts = append(parts, fmt.Sprintf("%d %s exceeded a review limit.", c.OverLimit, plural(c.OverLimit, "file", "files")))
	}
	if c.Unsupported > 0 {
		parts = append(parts, fmt.Sprintf("%d %s had an unsupported type.", c.Unsupported, plural(c.Unsupported, "file", "files")))
	}
	if c.Withheld > 0 {
		parts = append(parts, fmt.Sprintf("The privacy filter withheld %d %s.", c.Withheld, plural(c.Withheld, "file", "files")))
	}
	if c.Redacted > 0 {
		parts = append(parts, fmt.Sprintf("The privacy filter hid possible credentials in %d %s.", c.Redacted, plural(c.Redacted, "file", "files")))
		if c.ReviewedInPart > 0 {
			parts = append(parts, fmt.Sprintf("Argus reviewed %d %s in part.", c.ReviewedInPart, plural(c.ReviewedInPart, "file", "files")))
		}
	}
	return strings.Join(parts, " ")
}

func (c ReviewCoverage) description() string {
	msg := fmt.Sprintf("Verified %d of %d changed paths in %d of %d passes.", c.Verified, c.Paths, c.Started, c.Planned)
	if c.Planned == 0 && c.Paths > 0 {
		msg = "No files could be sent for review."
	} else if c.PartialPasses > 0 {
		msg = fmt.Sprintf("Verified %d of %d changed paths. %s.", c.Verified, c.Paths, c.retainedDescription())
	} else if c.Completed > 0 || c.Parallel && c.Ballots != nil {
		msg = fmt.Sprintf("Verified %d of %d changed paths. %d of %d passes verified.", c.Verified, c.Paths, c.Completed, c.Planned-c.Repacked)
		if n := c.Rejected - c.FinalFailures; n > 0 {
			msg += fmt.Sprintf(" %d below the verification threshold.", n)
		}
	}
	if c.Fixtures > 0 {
		msg = strings.Replace(msg, "changed paths", "in-scope paths", 1)
		msg += fmt.Sprintf(" %d fixture %s outside model scope.", c.Fixtures, plural(c.Fixtures, "path", "paths"))
	}
	if c.Stop != "" {
		msg += " " + c.Stop
	}
	if c.Binary > 0 && !c.knownBinaries() {
		msg += fmt.Sprintf(" Skipped %d binary or non-UTF-8 %s.", c.Binary, plural(c.Binary, "file", "files"))
	}
	if why := c.inputNotice(); why != "" {
		msg += " " + why
	}
	if other := c.Excluded - c.OverLimit - c.Unsupported - c.Withheld - c.Redacted - c.Missing; other > 0 {
		msg += fmt.Sprintf(" %d %s could not be supplied safely in full.", other, plural(other, "change", "changes"))
	}
	if c.Completed > 0 && c.Completed == c.Planned-c.Repacked && c.Verified < c.Paths && c.Stop == "" {
		return msg + " All passes finished with partial file coverage. Findings stay local."
	}
	return msg + " Incomplete review. Findings stay local."
}

func (c ReviewCoverage) retainedDescription() string {
	return fmt.Sprintf("Kept verified results from %d partial %s", c.PartialPasses, plural(c.PartialPasses, "pass", "passes"))
}

// Prefer application logic over supporting material if a review runs out
// of budget. Use Git order within each category before grouping linked edits.
func passPriority(path string) int {
	switch {
	case strings.HasPrefix(path, "benchmarks/"), strings.Contains(path, "/fixtures/"), strings.HasPrefix(path, "docs/"), strings.EqualFold(filepath.Ext(path), ".md"):
		return 2
	case strings.HasPrefix(path, "tests/"), strings.HasSuffix(path, "_test.go"), strings.Contains(path, "/test/"):
		return 1
	}
	return 0
}

// First try every changed line and anchor with and without surrounding
// text. A final attempt can send visible edits as a partial review only.
// Screen every section before admitting any, including context-only sections.
func screenPieces(piece changes.Diff) ([]changes.Diff, ReviewOmission) {
	if len(piece.Files) != 1 || piece.Partial {
		return nil, ReviewOmission{Reason: "incomplete"}
	}
	parts := []changes.Diff{piece}
	if piece.Truncated {
		if len(piece.Segments) == 0 {
			if piece.LineTooLong {
				return nil, ReviewOmission{Reason: "wide"}
			}
			return nil, ReviewOmission{Reason: "incomplete"}
		}
		parts = piece.Segments
	}
	trim := false
	for _, part := range parts {
		if part.Partial || part.Truncated || part.Context == "" {
			return nil, ReviewOmission{Reason: "incomplete"}
		}
		if blocked, _ := screenChange(part); blocked {
			trim = true
		}
	}
	admitted := make([]changes.Diff, 0, len(parts))
	for _, part := range parts {
		if trim {
			part, _ = part.WithoutSurrounding()
			if blocked, line := screenChange(part); blocked {
				visible, gap := redactAssignments(parts)
				if len(visible) == 0 || gap.Cause == "tail" {
					// A declaration or fenced example can have a known
					// end even when an individual row does not.
					if blocks, omission := redactBlocks(parts); len(blocks) > 0 && preferBlocks(visible, blocks) {
						return blocks, omission
					}
				}
				if len(visible) > 0 {
					// A hidden suffix always starts at the first hidden
					// line, even if the blocking match was much later.
					if gap.Cause == "rows" && line > 0 {
						gap.Line = line
					}
					return visible, gap
				}
				why := withheldChange(part, line)
				if why.Cause == "assignment" && gap.Cause != "" {
					why.Cause = gap.Cause
				}
				return nil, why
			}
			part.OmitExcerpts = true
		}
		if !part.ContextOnly {
			admitted = append(admitted, part)
		}
	}
	if len(admitted) == 0 {
		return nil, ReviewOmission{Reason: "incomplete"}
	}
	if !trim && len(admitted) > 1 {
		if one, ok := piece.CompactReview(); ok {
			if blocked, _ := screenChange(one); !blocked {
				return []changes.Diff{one}, ReviewOmission{}
			}
		}
	}
	return admitted, ReviewOmission{}
}

// Long path lists can crowd out predictions and verified findings.
// Reserve space for findings by splitting the pass on encoded bytes. The
// limit applies to a single reply, never to the number of changed files.
const batchPathBytes = 1200

func planPasses(diff changes.Diff, pathBudget int, links ...codemap.Link) ([]changes.Diff, ReviewCoverage) {
	return planWithin(diff, pathBudget, 0, links)
}

func planWithin(diff changes.Diff, pathBudget, passLimit int, links []codemap.Link) ([]changes.Diff, ReviewCoverage) {
	c := ReviewCoverage{Paths: len(diff.Files), Binary: diff.BinaryFiles}
	c.recordInputs(diff)
	groups := [3][]changes.Diff{}
	for _, piece := range diff.Pieces {
		parts, gap := screenPieces(piece)
		if gap.Reason != "" {
			c.excludePiece(piece, gap)
			if len(parts) == 0 {
				continue
			}
		} else if parts[0].OmitExcerpts || len(parts) < len(piece.Segments) {
			c.ContextTrimmed++
		}
		priority := passPriority(piece.Files[0].Path)
		groups[priority] = append(groups[priority], parts...)
	}
	passes := groupPasses(groups, pathBudget, passLimit, links)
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
	return rn.dispatchPasses(ctx, src, dir, base, j, diff, out, progress, run, harness.Batch)
}

func (rn *Runner) dispatchPasses(ctx context.Context, src, dir, base string, j webhook.Job, diff changes.Diff, out *Outcome, progress func(string), run assessment, launch batchLauncher) (*Report, error) {
	cfg := rn.Cfg.forReview(out)
	pathBudget := 0
	if cfg.nativeBatch() {
		pathBudget = batchPathBytes
	}
	scoped, fixtures := modelScope(cfg, j, diff)
	limit := 0
	if len(cfg.Models) == 0 {
		limit = 1
		if j.Reason == "manual" && j.Approval != nil {
			limit = max(1, j.Approval.Passes)
		}
	}
	links := out.Map.EditLinks()
	passes, c := planWithin(scoped, pathBudget, limit, links)
	c.locateRemoved(diff, base)
	c.Fixtures = fixtures
	c.Paths -= fixtures
	c.publish(out)
	if len(passes) == 0 {
		return nil, nil
	}
	cfg.live.updated = rn.reviewUpdate(ctx, src, base, j, out, diff, passes)
	if diff.InventoryComplete {
		cfg.live.losses = cfg.live.links.LostTests(base, out.Head)
	}
	cfg.live.scope(diff, passes, links...)
	cfg.live.contracts = rn.contracts.admitted(base, out.Head, passes)
	out.LostTests = cfg.live.losses
	if cfg.DiscussionContext && j.Number > 0 {
		if progress != nil {
			if cfg.MergedDiscussions {
				progress("Checking resolved discussions on this PR and matching lines from merged PRs.")
			} else {
				progress("Checking resolved Argus discussions on this pull request.")
			}
		}
		if err := cfg.live.loadDecisions(ctx, cfg, j, diff); err != nil {
			c.Stop = "The pull request or its authorization changed."
			c.publish(out)
			return nil, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
			c.Stop = "Review settings changed."
			c.publish(out)
			return nil, nil
		}
	}
	cfg.readDecisions = nil
	cfg.readMerged = nil
	defer cfg.live.publish(out)
	if limit == 0 {
		limit = len(passes)
	}
	combined := &Report{Scan: "review-" + short(out.Head), Commit: out.Head, Base: base, Depth: cfg.Depth, Phase: "done"}
	remaining := map[string]int{}
	for _, batch := range passes {
		for _, f := range batch.Files {
			remaining[f.Path]++
		}
	}
	if j.Number > 0 {
		// The ledger distinguishes a fully verified path (zero) from
		// an excluded one (absent), including after a targeted retry.
		defer func() {
			cfg.live.prepareTestFocus(combined, out, remaining)
			if !out.Restricted {
				cfg.live.prepareBrief(combined, out)
			}
		}()
	}
	if cfg.nativeBatch() {
		batch := *rn
		batch.Cfg = cfg
		return batch.parallelPasses(ctx, src, base, out, passes, c, combined, remaining, diff.Partial, progress, launch)
	}
	defer c.finish(out, remaining, passes, base)
	for i := range passes {
		if i >= limit {
			c.Stop = "Astra pass budget reached."
			break
		}
		if c.timedOut(ctx) {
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
		c.publish(out)
		rn.startPass(passes[i])
		progress(fmt.Sprintf("Reviewing pass %d of %d · %d of %d paths verified.", i+1, len(passes), c.Verified, c.Paths))
		part := *out
		part.Teams = nil
		rep, stats, err := run(ctx, cfg, src, dir, base, out.Head, "", &part, &passes[i])
		cfg.live.publish(out)
		out.InputTokens += stats.InputTokens
		out.OutputTokens += stats.OutputTokens
		out.Workers += stats.Workers
		out.CostUSD += stats.CostUSD
		out.Teams = mergePassTeams(out.Teams, part.Teams)
		if err != nil {
			if c.timedOut(ctx) {
				break
			}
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
			c.retain(remaining, combined, rep, passes[i])
			combined.Phase = "partial"
		}
	}
	return c.result(combined, diff.Partial), nil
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
