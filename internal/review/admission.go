package review

import (
	"context"
	"path"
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
	case "poll":
		if !fileOnly || j.CommentID != 0 || !pr.Head.Repo.Private || !pr.Base.Repo.Private {
			return false
		}
		fallthrough
	case "opened", "synchronize", "reopened", "ready_for_review":
		return !restricted && j.Approval == nil && !pr.Draft && j.Head == pr.Head.SHA
	default:
		return false
	}
}

// Describe dependency and build changes from the complete path list.
// Only actual edited text can satisfy a companion rule. A missing
// path list stops the review. A missing file body only excludes that file.
func (rn *Runner) checkRequirements(ctx context.Context, src, base string, out *Outcome, diff changes.Diff) bool {
	var paths, evidence []string
	for _, f := range diff.Files {
		paths = append(paths, f.Path)
		if f.Evidence {
			evidence = append(evidence, f.Path)
		}
	}
	gitlinks := diff.Gitlinks()
	out.Dependencies = nil
	out.SupplyChain = policy.SupplyChainWithGitlinks(paths, gitlinks)
	out.ScriptOnlyCount, out.RemovedTestCount = 0, 0
	if len(out.SupplyChain) != 0 && slices.ContainsFunc(paths, supply.Supported) {
		var scripts map[string]policy.ScriptEdit
		out.Dependencies, scripts, out.RemovedTestCount = dependencyEvidence(ctx, src, base, out.Head, diff)
		if len(scripts) != 0 {
			out.SupplyChain = policy.SupplyChainWithScripts(paths, gitlinks, scripts)
			for _, kind := range scripts {
				if kind == policy.ScriptAutomation {
					out.ScriptOnlyCount++
				}
			}
		}
	}
	out.PolicyFailures = policy.EvaluateWithEvidence(rn.Cfg.Rules, paths, evidence)
	return diff.CanPlanReview() && len(paths) > 0
}

// Derive both results from the same immutable blob pairs. A zero-row version
// summary alone cannot establish that only scripts changed. Parsed versions
// are an operator aid, never proof of origin or authorization to install.
func dependencyEvidence(ctx context.Context, src, base, head string, diff changes.Diff) (*supply.Summary, map[string]policy.ScriptEdit, int) {
	inputs, partial, err := changes.Snapshots(ctx, src, base, head, supply.Supported)
	result := &supply.Summary{Changes: []supply.Delta{}, Partial: partial || err != nil || len(inputs) == 0}
	scripts := make(map[string]policy.ScriptEdit)
	removedTests := make(map[string]struct{})
	var changed map[string]changes.File
	if diff.InventoryComplete && !diff.Partial && !partial && err == nil {
		changed = make(map[string]changes.File, len(diff.Files))
		for _, f := range diff.Files {
			changed[f.Path] = f
		}
	}
	for _, input := range inputs {
		if ctx.Err() != nil {
			result.Partial = true
			break
		}
		s := supply.Compare(input.Path, input.Before, input.After)
		// Only an exact comparison of both manifests can establish a
		// script-only change. A zero version count is insufficient.
		if path.Base(input.Path) == "package.json" && s.Total == 0 {
			only, removed := supply.InspectScripts(input.Before, input.After)
			file, known := changed[input.Path]
			switch {
			case only && len(removed) > 0 && !s.Partial && known && !file.ModeChanged && !file.Gitlink &&
				allTestsDeleted(input.Path, removed, changed):
				scripts[input.Path] = policy.RemovedTestInputs
				// Root and workspace test scripts can name the same file.
				for _, name := range removed {
					removedTests[path.Join(path.Dir(input.Path), name)] = struct{}{}
				}
			case only:
				scripts[input.Path] = policy.ScriptAutomation
			}
		}
		result.Total += s.Total
		result.Partial = result.Partial || s.Partial || result.Total > supply.MaxChanges
		room := supply.MaxChanges - len(result.Changes)
		result.Changes = append(result.Changes, s.Changes[:min(room, len(s.Changes))]...)
	}
	return result, scripts, len(removedTests)
}

// A test omitted from a command may still exist. Only a regular file
// deletion in the same commit pair proves that its old path is gone.
func allTestsDeleted(manifest string, names []string, changed map[string]changes.File) bool {
	dir := path.Dir(manifest)
	for _, name := range names {
		f := changed[path.Join(dir, name)]
		if !f.Deleted || f.Gitlink {
			return false
		}
	}
	return true
}
