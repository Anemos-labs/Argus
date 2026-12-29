package review

import (
	"context"
	"strings"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

const maintenanceStopped = "The automatic refresh could not confirm the approved private project, branch, revision and policy."

// Only the control plane can bind a runner to an opted-in project. A malformed
// maintenance job must never fall through to PR review or an unpinned map.
func (rn *Runner) maintenanceAllowed(ctx context.Context, job webhook.Job, branch string) bool {
	return job.Reason == "map_refresh" && job.Number == 0 && job.CommentID == 0 && job.Approval == nil &&
		branch != "" && rn.MaintenanceBranch == branch && objectID.MatchString(job.Head) && strings.Trim(job.Head, "0") != "" &&
		rn.Memory != nil && rn.PolicyCurrent != nil && ctx.Err() == nil && rn.PolicyCurrent() && ctx.Err() == nil
}

// Policy can change during the two read-only GitHub requests. A fresh head
// must match the queued commit, even if the new head would itself be trusted.
func (rn *Runner) maintenanceCurrent(ctx context.Context, reader *github.Client, job webhook.Job, branch string) bool {
	if !rn.maintenanceAllowed(ctx, job, branch) {
		return false
	}
	head, err := reader.MaintenanceHead(ctx, job.Repo, job.RepositoryID, branch)
	return err == nil && head == job.Head && rn.maintenanceAllowed(ctx, job, branch)
}
