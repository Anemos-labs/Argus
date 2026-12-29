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

// gateResult cannot approve or merge. A repository administrator chooses
// whether to make this App's check required in GitHub branch protection.
func gateResult(mode string, out Outcome) (string, string) {
	if out.Status == "canceled" || out.Status == "skipped" {
		return "cancelled", "The pull request changed or the review was canceled."
	}
	if out.Status != "completed" {
		return "action_required", "Review incomplete. Retry the current revision before merging."
	}
	if mode != "high" && mode != "all" {
		return "action_required", "Check the required review policy."
	}
	if len(out.PolicyFailures) > 0 {
		return "failure", fmt.Sprintf("%d required project rules need attention. See Argus for details.", len(out.PolicyFailures))
	}
	if out.supplyPending() {
		return "action_required", "Independent verification of dependency or build inputs is required in Argus for this revision."
	}
	for _, f := range out.Findings {
		if mode == "all" || f.Severity == "critical" || f.Severity == "high" {
			if out.Restricted {
				return "failure", "The review threshold was reached. Check the private results in Argus."
			}
			return "failure", "A corroborated finding met the selected threshold. See the pull request review."
		}
	}
	if out.UnresolvedHigh > 0 || (mode == "all" && out.Unresolved > 0) {
		return "action_required", "A reviewer concern at the selected threshold lacks independent agreement. Check the change before merging."
	}
	if g := out.DiscussionGate; g != nil {
		if g.Unavailable || g.Open < 0 || g.MissingReasons < 0 || g.Open > g.Total || g.MissingReasons > g.Total {
			return "action_required", "Argus could not verify all review discussions. Check GitHub access and publication, then rerun the review."
		}
		if g.Open > 0 || g.MissingReasons > 0 {
			return "action_required", fmt.Sprintf("Argus threads across all revisions. %d open, %d missing a reason. A maintainer must reply with Fixed, Intentional, False positive or Not applicable followed by a colon and an explanation. Resolve each thread and rerun the review.", g.Open, g.MissingReasons)
		}
	}
	return "success", "Required checks completed. No corroborated finding met the selected threshold."
}
