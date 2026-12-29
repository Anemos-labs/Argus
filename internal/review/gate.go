package review

import "fmt"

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
	return "success", "Required checks completed. No corroborated finding met the selected threshold."
}
