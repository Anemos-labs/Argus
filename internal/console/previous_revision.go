package console

import "github.com/anemos-labs/argus/internal/review"

// Identify the immediately preceding review and copy its commit coordinates.
// A partial or overlapping run breaks continuity. Never search past it for
// an older green result. Git and the live PR determine comparability later.
func previousRevision(runs []Run, current *Run) *review.ReviewRevision {
	if current == nil || current.Number <= 0 || current.ProjectID == "" || current.ID == "" || current.StartedAt == nil {
		return nil
	}
	found := false
	for i := range runs {
		r := &runs[i]
		if !found {
			found = r.ID == current.ID
			continue
		}
		if r.ProjectID != current.ProjectID || r.Number != current.Number {
			continue
		}
		if r.Repo != current.Repo || r.BaseRef == "" || r.ID == "" || r.ID == current.ID || r.CreatedAt.After(current.CreatedAt) ||
			r.Status != "completed" || r.FinishedAt == nil || r.FinishedAt.Before(r.CreatedAt) || r.FinishedAt.After(*current.StartedAt) ||
			r.Coverage == nil || r.Coverage.Paths <= 0 || r.Coverage.Paths != r.Coverage.Verified || r.Coverage.Stop != "" ||
			r.Coverage.Binary != 0 || r.Coverage.Excluded != 0 {
			return nil
		}
		return &review.ReviewRevision{ID: r.ID, Repo: r.Repo, Number: r.Number, BaseRef: r.BaseRef, Base: r.Base, Head: r.Head, Restricted: r.Restricted}
	}
	return nil
}

// Drop comparisons that have lost their original report, even if an
// earlier review of the same commit survives. Runs are newest first.
func retainReviewUpdates(runs []Run) {
	type pull struct {
		project string
		number  int
	}
	previous := make(map[pull]*Run)
	for i := len(runs) - 1; i >= 0; i-- {
		r := &runs[i]
		key := pull{r.ProjectID, r.Number}
		if u := r.SinceReview; u != nil {
			p := previous[key]
			if p == nil || p.ID != u.RunID || p.Head != u.From || p.Repo != r.Repo ||
				p.BaseRef != r.BaseRef || p.Restricted != r.Restricted || p.Status != "completed" {
				r.SinceReview = nil
			}
		}
		previous[key] = r
	}
}
