package review

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/anemos-labs/argus/internal/webhook"
)

// MaxFindingSummaries bounds the local record independently of the number
// of comments GitHub accepts. Older records don't say whether they clipped.
const MaxFindingSummaries = 100

// recordSummaries receives the actionable findings after the revision checks.
// SummaryComplete is a prerequisite for comparison, never a review verdict.
func (out *Outcome) recordSummaries(j webhook.Job, items []Finding, withheld int) {
	out.SummaryComplete = len(items) <= MaxFindingSummaries && withheld == 0 &&
		out.Unresolved == 0 && out.UnresolvedHigh == 0
	out.UnsavedFindings = max(0, len(items)-MaxFindingSummaries)
	items = items[:min(len(items), MaxFindingSummaries)]
	out.Findings = make([]Summary, len(items))
	for i, f := range items {
		at := f.at()
		s := Summary{
			Confirms: f.Confirms, SupportingModels: out.supportingModels(f),
			Severity: bound(f.Severity, 24), Category: bound(f.Category, 96),
			Title: bound(f.Title, 240), Path: bound(at.File, 320), Line: at.Line,
		}
		out.Findings[i] = s
		// Never substitute a redacted or shortened coordinate for the source.
		if s.Path != at.File || s.Category != f.Category || s.Line <= 0 ||
			strings.TrimSpace(s.Path) == "" || strings.TrimSpace(s.Category) == "" ||
			strings.TrimSpace(at.Quote) == "" || sensitive.MatchString(at.Quote) {
			out.SummaryComplete = false
		}
	}
	if !out.SummaryComplete {
		return
	}
	for i, f := range items {
		out.Findings[i].AnchorKey = summaryAnchor(j, out, f)
	}
}

// Use the exact verified HEAD line from changes.Diff.Quote. GitHub's
// Fingerprint normalizes whitespace and distinguishes duplicate lines by
// occurrence. Neither is appropriate for comparing two independent reviews.
func summaryAnchor(j webhook.Job, out *Outcome, f Finding) string {
	at := f.at()
	h := sha256.New()
	fmt.Fprintf(h, "argus/finding/v1\x00%d:%d:%d:%t\x00", j.Installation, j.RepositoryID, j.Number, out.Restricted)
	for _, v := range []string{strings.ToLower(j.Repo), out.BaseRef, strings.ToLower(out.Base), f.Category, at.File, at.Quote} {
		fmt.Fprintf(h, "%d:%s", len(v), v)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}
