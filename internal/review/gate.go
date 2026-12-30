package review

import (
	"context"
	"fmt"

	"github.com/anemos-labs/argus/internal/github"
)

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

// A completed run keeps the policy it actually used in its local message.
// Preserve the delivery suffix so posting a saved report can still update it.
// Check comparisons never infer a mode from this text or project settings.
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
		(len(o.Findings) >= MaxFindingSummaries && !o.SummaryComplete) ||
		(o.SupplyReviewed != "" && !o.validSupplyEvidence(o.SupplyReviewed, o.SupplyChecks)) {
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
	if out.Status == "canceled" || out.Status == "skipped" {
		return github.CheckCanceled, "The pull request changed or the review was canceled."
	}
	// Public check text stays independent of the local errors, paths and
	// omission reasons, including on restricted pull requests.
	if out.Status == "partial" {
		return github.CheckIncomplete, "Review incomplete. Check coverage in Argus before retrying. Another review of the same revision may leave the same gaps."
	}
	if out.Status != "completed" {
		return github.CheckInterrupted, "Review incomplete. Check the run error in Argus before retrying the current revision."
	}
	if mode == "off" || !ValidGate(mode) {
		return github.CheckPolicy, "Check the required review policy."
	}
	if len(out.PolicyFailures) > 0 {
		return github.CheckRules, fmt.Sprintf("%d required project rules need attention. See Argus for details.", len(out.PolicyFailures))
	}
	if out.supplyPending() {
		return github.CheckSupply, "Independent verification of dependency or build inputs is required in Argus for this revision."
	}
	anySeverity := mode == "all" || mode == "all-strict"
	for _, f := range out.Findings {
		if anySeverity || f.Severity == "critical" || f.Severity == "high" {
			if out.Restricted {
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
			return github.CheckDiscussions, fmt.Sprintf("Argus threads across all revisions. %d open, %d missing a reason. A maintainer must reply with Fixed, Intentional, False positive or Not applicable followed by a colon and an explanation. Resolve each thread and rerun the review.", g.Open, g.MissingReasons)
		}
	}
	if !strict {
		return github.CheckPassed, "Required checks passed. No confirmed finding met the threshold. Unconfirmed concerns are advisory."
	}
	return github.CheckPassed, "Required checks passed. No confirmed finding or unconfirmed concern met the strict threshold."
}
