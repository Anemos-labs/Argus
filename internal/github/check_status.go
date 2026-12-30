package github

import (
	"context"
	"fmt"
	"net/http"
)

// A reason selects both the GitHub conclusion and a fixed, public title.
// Keep this set independent of local review text, paths and model output.
// These codes are stored in completed reviews. Keep them stable even if
// the wording of a GitHub title changes.
type CheckReason string

const (
	CheckPassed           CheckReason = "passed"
	CheckCanceled         CheckReason = "canceled"
	CheckIncomplete       CheckReason = "incomplete"
	CheckInterrupted      CheckReason = "interrupted"
	CheckPolicy           CheckReason = "policy"
	CheckRules            CheckReason = "rules"
	CheckFinding          CheckReason = "finding"
	CheckStrict           CheckReason = "strict"
	CheckDiscussionAccess CheckReason = "discussion_access"
	CheckDiscussions      CheckReason = "discussions"
)

var checkResult = map[CheckReason]struct{ conclusion, title string }{
	CheckPassed:           {"success", "Argus review passed"},
	CheckCanceled:         {"cancelled", "Argus review canceled"},
	CheckIncomplete:       {"action_required", "Review incomplete · Inspect the run in Argus"},
	CheckInterrupted:      {"action_required", "Review stopped · Check the run in Argus"},
	CheckPolicy:           {"action_required", "Check the review policy in Argus"},
	CheckRules:            {"failure", "Required project rules unmet"},
	CheckFinding:          {"failure", "Confirmed finding meets the blocking threshold"},
	CheckStrict:           {"action_required", "Strict mode · Check unconfirmed concerns"},
	CheckDiscussionAccess: {"action_required", "Could not verify Argus discussions"},
	CheckDiscussions:      {"action_required", "Explain and resolve Argus discussions, then rerun"},
}

func (r CheckReason) Conclusion() string { return checkResult[r].conclusion }

type checkOutput struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
}

// No free text or counts from the job can enter an in-progress check.
// These messages are also used for restricted PRs without public reports.
var checkStages = map[string]checkOutput{
	"fetch":     {"Preparing the review", "Argus is fetching this revision and checking the commits. Follow the run under Live activity in Argus."},
	"map":       {"Mapping dependencies", "Argus is tracing links between files to locate relevant code and tests."},
	"inventory": {"Checking the change list", "Argus is reading the diff and checking project requirements before review."},
	"search":    {"Selecting related code", "Argus is gathering supporting code for review. Open Live activity in Argus to see progress."},
	"review":    {"Reviewing changes", "Reviewers are examining the changes. Larger reviews can take several passes. Open Live activity in Argus to see outstanding replies."},
	"synthesis": {"Checking reviewer responses", "Argus is checking the reviewers' evidence. More passes may follow before the final check."},
}

// UpdateCheck changes only the display text on an existing check. Even a
// delayed update cannot set a conclusion, reopen a check or create a new one.
func (c *Client) UpdateCheck(ctx context.Context, repo string, id int64, stage string) error {
	output, ok := checkStages[stage]
	if id <= 0 || !ok {
		return errInput
	}
	return c.request(ctx, repo, checks, http.MethodPatch, fmt.Sprintf("/check-runs/%d", id), map[string]checkOutput{"output": output}, nil)
}
