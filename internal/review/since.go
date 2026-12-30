package review

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/webhook"
)

// ReviewRevision comes only from this installation's local run history.
type ReviewRevision struct {
	ID, Repo, BaseRef, Base, Head string
	Number                        int
	Restricted                    bool
}

// ReviewUpdate describes file changes, never the status of a finding. Only
// sample paths admitted to the current review. Removed edits are counted
// without keeping their names, earlier source or model output.
type ReviewUpdate struct {
	RunID   string   `json:"runId"`
	From    string   `json:"from"`
	Files   int      `json:"files"`
	Changed int      `json:"changed"`
	Dropped int      `json:"dropped"`
	Paths   []string `json:"paths,omitempty"`
}

const maxUpdatePaths = 8

func (rn *Runner) reviewUpdate(ctx context.Context, src, fork string, j webhook.Job, out *Outcome, diff changes.Diff, passes []changes.Diff) map[string]bool {
	last := rn.Previous
	if last == nil || last.ID == "" || j.Number <= 0 || last.Number != j.Number || last.Repo != j.Repo ||
		last.Restricted != out.Restricted || last.BaseRef == "" || last.BaseRef != out.BaseRef ||
		last.Head == out.Head || !diff.InventoryComplete || len(passes) == 0 {
		return nil
	}
	// This optional comparison must never consume a review's final seconds.
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 5*time.Second {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	paths, err := changes.PathsSince(ctx, src, changes.Revision{Base: last.Base, Head: last.Head},
		changes.Revision{Base: out.Base, Head: out.Head}, fork)
	if err != nil {
		return nil
	}
	update := &ReviewUpdate{RunID: last.ID, From: last.Head, Files: len(diff.Files)}
	since := make(map[string]bool, len(paths))
	for _, p := range paths {
		since[p] = true
	}
	// A file can leave the PR diff because a previous edit was undone.
	// It can never become a new assignment or a path hint in this review.
	changed := make(map[string]bool)
	for _, file := range diff.Files {
		if since[file.Path] {
			changed[file.Path] = true
		}
	}
	update.Changed = len(changed)
	update.Dropped = len(paths) - update.Changed
	seen := map[string]bool{}
	for _, pass := range passes {
		for _, f := range pass.Files {
			p := f.Path
			if !changed[p] || seen[p] || len(update.Paths) == maxUpdatePaths ||
				!validCitePath(p) || externalURL.MatchString(p) || strings.ContainsAny(p, "<>") ||
				IsFixturePath(rn.Cfg.FixturePaths, p) {
				continue
			}
			seen[p] = true
			update.Paths = append(update.Paths, p)
		}
	}
	out.SinceReview = update
	prioritizeUpdates(passes, changed)
	return changed
}

// Keep the approved groups, pass count, application/test/docs priorities
// and order of split files intact. Within each run of interchangeable
// groups, put those containing new work first. No old verdict is reused.
func prioritizeUpdates(passes []changes.Diff, changed map[string]bool) {
	if len(changed) == 0 || len(passes) < 2 {
		return
	}
	count := map[string]int{}
	for _, pass := range passes {
		for _, file := range pass.Files {
			count[file.Path]++
		}
	}
	start, tier := 0, -1
	var recent, rest []changes.Diff
	flush := func() {
		n := copy(passes[start:], recent)
		copy(passes[start+n:], rest)
		recent, rest = recent[:0], rest[:0]
	}
	for i, pass := range passes {
		priority, updated := 2, false
		for _, file := range pass.Files {
			if count[file.Path] > 1 {
				priority = -1
				break
			}
			priority = min(priority, passPriority(file.Path))
			updated = updated || changed[file.Path]
		}
		if tier != priority || priority < 0 {
			flush()
			start, tier = i, priority
		}
		if updated {
			recent = append(recent, pass)
		} else {
			rest = append(rest, pass)
		}
	}
	flush()
}

// The model already receives the complete admitted patch in this order.
// Point it to changed entries by position. Never send a previous commit,
// file list, verdict or reply as part of this hint.
func (r *reviewContext) updateHint(d changes.Diff) string {
	if r == nil || len(r.updated) == 0 || len(d.Files) < 2 {
		return ""
	}
	var positions []string
	for i, file := range d.Files {
		if r.updated[file.Path] {
			if len(positions) == 16 {
				return ""
			}
			positions = append(positions, strconv.Itoa(i+1))
		}
	}
	if len(positions) == 0 || len(positions) == len(d.Files) {
		return ""
	}
	label := "file "
	if len(positions) > 1 {
		label = "files "
	}
	return "Start with changes since the previous review in " + label + strings.Join(positions, ", ") +
		" (count from 1 in diff order). Check interactions and independently review every assigned file.\n"
}
