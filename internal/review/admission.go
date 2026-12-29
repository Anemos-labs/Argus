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

// Supply-chain checks use every changed path, even in projects without
// custom rules. Only changes with actual edited text can satisfy a companion
// rule. Missing coverage remains a separate, blocking outcome.
func (rn *Runner) requirements(ctx context.Context, src, base string, j webhook.Job, out *Outcome) bool {
	out.SupplyReviewed, out.SupplyChecks = "", nil
	out.SupplyChain = nil
	out.Dependencies = nil
	out.ScriptOnlyCount, out.RemovedTestCount = 0, 0
	diff, err := changes.Read(ctx, src, base, out.Head)
	if err != nil {
		return false
	}
	return rn.checkRequirements(ctx, src, base, j, out, diff)
}

func (rn *Runner) checkRequirements(ctx context.Context, src, base string, j webhook.Job, out *Outcome, diff changes.Diff) bool {
	var paths, evidence []string
	for _, f := range diff.Files {
		paths = append(paths, f.Path)
		if f.Evidence {
			evidence = append(evidence, f.Path)
		}
	}
	gitlinks := diff.Gitlinks()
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
	if !diff.InventoryComplete || len(paths) == 0 {
		return false
	}
	if !diff.Partial {
		out.applySupplyApproval(j)
	}
	return true
}

// Bind the operator's answers to the categories observed independently in
// the current diff. A prior run ID alone cannot authorize a new result.
func (o *Outcome) applySupplyApproval(j webhook.Job) {
	o.SupplyReviewed, o.SupplyChecks = "", nil
	a := j.Approval
	if j.Reason != "manual" || a == nil || a.SupplyRun == j.ID || (o.Status != "running" && o.Status != "completed") ||
		o.Head == "" || o.Base == "" || o.BaseRef == "" || a.Head != o.Head || j.Head != o.Head ||
		a.Base != o.Base || a.BaseRef != o.BaseRef || a.Restricted != o.Restricted ||
		!o.validSupplyEvidence(a.SupplyRun, a.SupplyChecks) {
		return
	}
	o.SupplyReviewed = a.SupplyRun
	o.SupplyChecks = slices.Clone(a.SupplyChecks)
}

func (o Outcome) validSupplyEvidence(run string, checks []string) bool {
	return run != "" && len(run) <= 128 && strings.TrimSpace(run) == run && policy.VerifiedSupply(o.SupplyChain, checks)
}

func (o Outcome) supplyPending() bool {
	return len(o.SupplyChain) > 0 && !o.validSupplyEvidence(o.SupplyReviewed, o.SupplyChecks)
}

// Apply only to the current run or a progress copy. Historical catalog
// entries without structured checks remain readable as originally recorded.
func (o *Outcome) retainCompletedSupply() {
	if o.Status != "completed" && o.Status != "partial" {
		o.SupplyInventory = false
	}
	if (o.Status != "completed" && !o.SupplyInventory) || !o.validSupplyEvidence(o.SupplyReviewed, o.SupplyChecks) {
		o.SupplyReviewed, o.SupplyChecks = "", nil
	}
}

// This is an aid for the operator. Even a fully parsed change is never
// evidence of origin, a reason to skip a check or permission to install.
func dependencyChanges(ctx context.Context, src, base, head string) *supply.Summary {
	summary, _, _ := dependencyEvidence(ctx, src, base, head, changes.Diff{})
	return summary
}

// Derive both results from the same immutable blob pairs. A zero-row version
// summary alone cannot establish that only scripts changed.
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
