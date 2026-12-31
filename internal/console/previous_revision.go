package console

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/anemos-labs/argus/internal/review"
)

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

// Compare only the two revisions already verified by Git. A missing,
// overlapping or ineligible run breaks continuity. Earlier titles, paths
// and keys stay in the service. No prior verdict is used to review code.
func reportLocations(runs []Run, r *Run, verified review.Outcome) *review.LocationChanges {
	u := verified.SinceReview
	c := verified.Coverage
	if r == nil || u == nil || r.Head != verified.Head || u.From == verified.Head ||
		c == nil || c.Paths <= 0 || c.Verified != c.Paths || c.Stop != "" || c.Binary != 0 || c.Excluded != 0 ||
		verified.UnsavedFindings != 0 {
		return nil
	}
	current := *r
	current.Outcome = verified
	if current.FinishedAt != nil {
		if comparisonBlock(&current) != "" {
			return nil
		}
	} else if (verified.Status != "completed" && verified.Status != "running") || summaryBlock(&current) != "" {
		return nil
	}
	prev := previousRevision(runs, &current)
	if prev == nil || prev.ID != u.RunID || prev.Head != u.From {
		return nil
	}
	for i := range runs {
		p := &runs[i]
		if p.ID != prev.ID {
			continue
		}
		if comparisonBlock(p) != "" || comparisonScope(&current, p) != "" || p.UnsavedFindings != 0 ||
			p.Coverage == nil || p.Coverage.Fixtures != c.Fixtures {
			return nil
		}
		if p.Restricted {
			// A manually approved review can have a local-only result.
			// It must not be revealed by a later public comparison.
			g := p.GitHubReport
			if g == nil || !publishedSummary(p, g.URL) || g.Failed || g.Withheld != 0 || g.Shown != len(p.Findings) ||
				(g.Mode != "threads" && g.Mode != "findings" && g.Mode != "summary") {
				return nil
			}
		}
		return locationCounts(current.Findings, p.Findings)
	}
	return nil
}

func publishedSummary(p *Run, address string) bool {
	part, ok := strings.CutPrefix(address, fmt.Sprintf("https://github.com/%s/pull/%d#issuecomment-", p.Repo, p.Number))
	if !ok {
		return false
	}
	id, err := strconv.ParseInt(part, 10, 64)
	return err == nil && id > 0 && part == strconv.FormatInt(id, 10)
}

func locationCounts(current, previous []review.Summary) *review.LocationChanges {
	a, b := indexFindings(current), indexFindings(previous)
	var c review.LocationChanges
	for i := range current {
		switch state, _ := a.match(i, b); state {
		case "new":
			c.New++
		case "same_anchor":
			c.Same++
		case "possible_move":
			c.Moved++
		default:
			return nil
		}
	}
	for i := range previous {
		switch state, _ := b.match(i, a); state {
		case "new":
			c.PriorOnly++
		case "same_anchor", "possible_move":
		default:
			return nil
		}
	}
	if len(current)+len(previous) == 0 || c.PriorOnly+c.Same+c.Moved != len(previous) {
		return nil
	}
	return &c
}
