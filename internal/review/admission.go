package review

import (
	"context"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/supply"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Verify the administrator's decision against a new read of GitHub metadata.
// A signed event can request work but can never grant manual authorization.
func admitted(j webhook.Job, pr *github.PullRequest, repo *github.Repository, fileOnly bool) bool {
	if pr == nil || repo == nil || j.Number < 1 || pr.Number != j.Number || pr.State != "open" ||
		j.RepositoryID != repo.ID || pr.Base.Repo.ID != repo.ID || !strings.EqualFold(j.Repo, repo.FullName) ||
		!strings.EqualFold(j.Repo, pr.Base.Repo.FullName) || repo.Disabled || repo.Archived ||
		!objectID.MatchString(pr.Head.SHA) || !objectID.MatchString(pr.Base.SHA) {
		return false
	}
	restricted := pr.NeedsApproval(repo)
	switch j.Reason {
	case "manual":
		a := j.Approval
		return a != nil && (!restricted || fileOnly) && a.Restricted == restricted &&
			j.Head == pr.Head.SHA && a.Head == pr.Head.SHA && a.Base == pr.Base.SHA && a.BaseRef == pr.Base.Ref
	case "command":
		return !restricted && j.Approval == nil && j.CommentID > 0 && (j.Head == "" || j.Head == pr.Head.SHA)
	case "opened", "synchronize", "reopened", "ready_for_review":
		return !restricted && j.Approval == nil && !pr.Draft && j.Head == pr.Head.SHA
	default:
		return false
	}
}

// Supply-chain checks use every changed path, even in projects without
// custom rules. Only changes with actual edited text can satisfy a companion
// rule. Missing coverage remains a separate, blocking outcome.
func (rn *Runner) requirements(ctx context.Context, src, base string, j webhook.Job, out *Outcome) bool {
	out.SupplyReviewed = ""
	out.SupplyChain = nil
	out.Dependencies = nil
	diff, err := changes.Read(ctx, src, base, out.Head)
	if err != nil {
		return false
	}
	var paths, evidence []string
	for _, f := range diff.Files {
		paths = append(paths, f.Path)
		if f.Evidence {
			evidence = append(evidence, f.Path)
		}
	}
	out.SupplyChain = policy.SupplyChainWithGitlinks(paths, diff.Gitlinks())
	if len(out.SupplyChain) != 0 && slices.ContainsFunc(paths, supply.Supported) {
		out.Dependencies = dependencyChanges(ctx, src, base, out.Head)
	}
	out.PolicyFailures = policy.EvaluateWithEvidence(rn.Cfg.Rules, paths, evidence)
	if diff.Partial || len(paths) == 0 {
		return false
	}
	if a := j.Approval; len(out.SupplyChain) != 0 && j.Reason == "manual" && a != nil &&
		a.Head == out.Head && j.Head == out.Head && a.Base == out.Base && a.BaseRef == out.BaseRef && a.Restricted == out.Restricted {
		out.SupplyReviewed = a.SupplyRun
	}
	return true
}

func (o Outcome) supplyPending() bool { return len(o.SupplyChain) > 0 && o.SupplyReviewed == "" }

// This is an aid for the operator. Even a fully parsed change is never
// evidence of origin, a reason to skip a check or permission to install.
func dependencyChanges(ctx context.Context, src, base, head string) *supply.Summary {
	inputs, partial, err := changes.Snapshots(ctx, src, base, head, supply.Supported)
	result := &supply.Summary{Changes: []supply.Delta{}, Partial: partial || err != nil || len(inputs) == 0}
	for _, input := range inputs {
		if ctx.Err() != nil {
			result.Partial = true
			break
		}
		s := supply.Compare(input.Path, input.Before, input.After)
		result.Total += s.Total
		result.Partial = result.Partial || s.Partial || result.Total > supply.MaxChanges
		room := supply.MaxChanges - len(result.Changes)
		result.Changes = append(result.Changes, s.Changes[:min(room, len(s.Changes))]...)
	}
	return result
}
