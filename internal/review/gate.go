package review

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/github"
)

// CheckDecision records the rule and reason sent to GitHub. A later
// settings change or thread sync cannot change an earlier decision.
type CheckDecision struct {
	ID        int64              `json:"id,string,omitempty"`
	Refreshed bool               `json:"refreshed,omitempty"`
	Mode      string             `json:"mode"`
	Reason    github.CheckReason `json:"reason"`
}

// DiscussionGate is the whole-PR snapshot at check time. Syncing just the
// links on this report cannot establish a new verdict for the whole PR.
type DiscussionGate struct {
	github.DiscussionStatus
	Unavailable bool `json:"unavailable,omitempty"`
}

func verifyDiscussions(ctx context.Context, client *github.Client, repo string, number int, out Outcome, reports bool) *DiscussionGate {
	unavailable := &DiscussionGate{Unavailable: true}
	if client == nil {
		return unavailable
	}
	// Check even when this head has no findings. A push can make an
	// earlier thread outdated without anyone having addressed it.
	status, err := client.ReviewResolutions(ctx, repo, number)
	if err != nil || ctx.Err() != nil || status.Total < out.Posted {
		return unavailable
	}
	if receipt := out.GitHubReport; receipt != nil {
		if receipt.Failed || receipt.ThreadFailure || status.Total < receipt.Shown {
			return unavailable
		}
	} else if reports && out.Restricted && len(out.Findings) > 0 {
		return unavailable
	}
	return &DiscussionGate{DiscussionStatus: status}
}

// ValidGate accepts the saved project modes. Strict modes require a human
// check for unconfirmed concerns at the selected severity as well.
func ValidGate(mode string) bool {
	switch mode {
	case "off", "high", "all", "high-strict", "all-strict":
		return true
	}
	return false
}

// Keep the human-readable policy for older clients. Preserve the delivery
// suffix so posting a saved report can still update it. Never infer the
// decision from this text or the current project settings.
func policyNotice(mode string) string {
	switch mode {
	case "high":
		return "This run checked for confirmed high and critical findings. Unconfirmed concerns were advisory."
	case "all":
		return "This run checked for any confirmed finding. Unconfirmed concerns were advisory."
	case "high-strict":
		return "This run used strict mode for high and critical findings, including unconfirmed concerns at those severities."
	case "all-strict":
		return "This run used strict mode for all severities, including unconfirmed concerns."
	}
	return ""
}

// CompareChecks replays today's thresholds on the evidence from a single
// finished check. No lookup, publication or change to the recorded verdict.
func (o Outcome) CompareChecks() map[string]string {
	if o.Status != "completed" || o.DiscussionGate == nil ||
		(o.GateConclusion != "success" && o.GateConclusion != "failure" && o.GateConclusion != "action_required") ||
		o.UnresolvedHigh < 0 || o.Unresolved < o.UnresolvedHigh || o.UnsavedFindings != 0 ||
		(len(o.Findings) >= MaxFindingSummaries && !o.SummaryComplete) {
		return nil
	}
	for _, f := range o.Findings {
		if _, known := sevOrder[f.Severity]; !known {
			return nil
		}
	}
	results := make(map[string]string, 4)
	for _, mode := range []string{"all", "high", "all-strict", "high-strict"} {
		results[mode], _ = gateResult(mode, o)
	}
	return results
}

// gateResult cannot approve or merge. A repository administrator chooses
// whether to make this App's check required in GitHub branch protection.
func gateResult(mode string, out Outcome) (string, string) {
	reason, summary := gateDecision(mode, out)
	return reason.Conclusion(), summary
}

func gateDecision(mode string, out Outcome) (github.CheckReason, string) {
	reason, summary := checkRequirements(mode, out)
	// A finding or rule can still block a partial review. Show the gap in
	// that case too. Keep the public text within the Checks client limit.
	if out.Status == "partial" {
		notice := out.coverageNotice()
		if len(notice)+1+len(summary) > 320 {
			notice = "Partial review."
		}
		summary = notice + " " + summary
	}
	return reason, summary
}

// A generic check is the only publication permitted for some restricted
// PRs. Keep private diagnostics, paths and unmatched source out of every
// check. Restricted PRs can share counts in a separate authorized report.
func (o Outcome) coverageNotice() string {
	c := o.Coverage
	if o.Restricted ||
		c == nil || c.Paths <= 0 || c.Verified < 0 || c.Verified >= c.Paths {
		return "Partial review."
	}
	scope := "changed"
	if c.Fixtures > 0 {
		scope = "in-scope"
	}
	missed := c.Paths - c.Verified
	notice := fmt.Sprintf("Argus verified %d of %d %s %s. It could not verify %d %s.",
		c.Verified, c.Paths, scope, plural(c.Paths, "file", "files"), missed, plural(missed, "file", "files"))
	if c.Redacted > 0 || c.Withheld > 0 || c.knownBinaries() {
		notice = fmt.Sprintf("Argus fully verified %d of %d %s %s.", c.Verified, c.Paths, scope, plural(c.Paths, "file", "files"))
	}
	if why := c.inputNotice(); why != "" {
		notice += " " + why
	}
	if c.Stop == reviewTimeLimit {
		return "Time limit reached. " + notice
	}
	return notice
}

// Missing coverage is advisory. Never let a worker error or a withheld
// file hide a blocker that the finished work has already established.
func checkRequirements(mode string, out Outcome) (github.CheckReason, string) {
	if out.Status == "canceled" || out.Status == "skipped" {
		return github.CheckCanceled, "The pull request changed or the review was canceled."
	}
	if out.Status != "completed" && out.Status != "partial" && out.Status != "failed" {
		return github.CheckPolicy, "Check the required review state in Argus."
	}
	if mode == "off" || !ValidGate(mode) {
		return github.CheckPolicy, "Check the required review policy."
	}
	if len(out.PolicyFailures) > 0 {
		return github.CheckRules, fmt.Sprintf("%d required project rules need attention. See Argus for details.", len(out.PolicyFailures))
	}
	anySeverity := mode == "all" || mode == "all-strict"
	for _, f := range out.Findings {
		if anySeverity || f.Severity == "critical" || f.Severity == "high" {
			if out.Restricted || out.Status == "failed" {
				return github.CheckFinding, "The review threshold was reached. Check the private results in Argus."
			}
			return github.CheckFinding, "A corroborated finding met the selected threshold. See the pull request review."
		}
	}
	strict := mode == "high-strict" || mode == "all-strict"
	if strict && (out.UnresolvedHigh > 0 || (anySeverity && out.Unresolved > 0)) {
		return github.CheckStrict, "Strict mode blocks this check on an unconfirmed concern. Resolving GitHub threads cannot clear it. Inspect the revision in Argus and run the review again."
	}
	if g := out.DiscussionGate; g != nil {
		if g.Unavailable || g.Open < 0 || g.MissingReasons < 0 || g.Open > g.Total || g.MissingReasons > g.Total {
			return github.CheckDiscussionAccess, "Argus could not verify all review discussions. Check GitHub access and publication, then rerun the review."
		}
		if g.Open > 0 || g.MissingReasons > 0 {
			return github.CheckDiscussions, fmt.Sprintf("Argus threads across all revisions. %d open, %d missing a reason. A maintainer must reply with Fixed, Intentional, False positive or Not applicable followed by a colon and an explanation. Resolve each thread. Argus rechecks automatically.", g.Open, g.MissingReasons)
		}
	}
	switch out.Status {
	case "partial":
		return github.CheckIncomplete, "This check does not block merging. Open coverage in Argus to see what was missed."
	case "failed":
		return github.CheckInterrupted, "Argus could not finish the review. This check does not block merging. See the run in Argus for details."
	}
	if !strict {
		return github.CheckPassed, "Required checks passed. No confirmed finding met the threshold. Unconfirmed concerns are advisory."
	}
	return github.CheckPassed, "Required checks passed. No confirmed finding or unconfirmed concern met the strict threshold."
}

// Compare the exact Markdown emitted by Comment or GitHubThreadPlan.
// For restricted threads also require the original discussion marker.
// That marker binds the unescaped title, including literal entity text,
// to this project, PR, path and line.
func (o Outcome) matchesDiscussion(repo string, number int, f Summary, a github.ResolvedAnchor) bool {
	if a.Commit != o.Head || a.Path != f.Path || a.Line != f.Line || a.OriginalLine != f.Line ||
		f.Line <= 0 || f.Path == "" || f.Title == "" || a.Title == "" ||
		len(f.Title) > 240-utf8.UTFMax || len(f.Path) > 320-utf8.UTFMax || f.Title == "Sensitive text omitted" {
		return false
	}
	if o.Restricted {
		return a.DiscussionKey == githubDiscussionKey(repo, number, f) && a.Title == markdown(f.Title, 480)
	}
	// Ordinary comments lack a title key. Reject lossy transformations
	// such as clipping, replacing an external URL or folding mentions.
	if a.DiscussionKey != "" || strings.HasSuffix(a.Title, "…") || f.Title != oneLine(f.Title) ||
		strings.ContainsAny(f.Title, "@#＠＃") || strings.IndexFunc(f.Title, unsafeRune) >= 0 ||
		sensitive.MatchString(f.Title) || externalURL.MatchString(f.Title) {
		return false
	}
	return a.Title == markdown(f.Title, 220)
}

// Reconsider keeps the original findings for history. Only a resolved
// discussion on this very revision can satisfy a finding for this check.
func (o Outcome) Reconsider(repo string, number int, status github.DiscussionStatus, anchors []github.ResolvedAnchor) (github.CheckReason, string, bool) {
	if o.CheckDecision == nil || o.DiscussionGate == nil || o.DiscussionGate.Unavailable || o.UnsavedFindings != 0 || len(o.Findings) >= MaxFindingSummaries && !o.SummaryComplete || o.CheckProblem != "" {
		return "", "", false
	}
	if report := o.GitHubReport; report != nil && (report.Failed || report.ThreadFailure || report.Shown > status.Total) {
		return "", "", false
	}
	previous := o.CheckDecision
	if status.Total < max(o.Posted, o.DiscussionGate.Total) && !previous.Refreshed {
		return "", "", false
	}
	o.DiscussionGate = &DiscussionGate{DiscussionStatus: status}
	if status.Total < o.Posted {
		o.DiscussionGate.Unavailable = true
	}
	findings := o.Findings
	o.Findings = nil
	used := map[int]bool{}
	for _, f := range findings {
		matched := false
		for i, a := range anchors {
			if !used[i] && o.matchesDiscussion(repo, number, f, a) {
				matched = true
				used[i] = true
				break
			}
		}
		if !matched {
			o.Findings = append(o.Findings, f)
		}
	}
	reason, summary := gateDecision(previous.Mode, o)
	if reason == previous.Reason {
		return "", "", false
	}
	if reason == github.CheckPassed || reason == github.CheckIncomplete {
		if status.Total == 0 || status.Total < o.Posted || status.Open != 0 || status.MissingReasons != 0 {
			return "", "", false
		}
		summary = "Maintainers explained and resolved the blocking discussions. No other merge requirement failed."
		if reason == github.CheckIncomplete {
			summary = o.coverageNotice() + " Resolved discussions no longer block merging."
		}
	} else if !previous.Refreshed || reason != github.CheckFinding && reason != github.CheckDiscussions {
		return "", "", false
	}
	return reason, summary, true
}
