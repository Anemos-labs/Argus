package console

import (
	"regexp"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

// FindingDelta compares retained observations. Only an available comparison
// refers to another run. Every index addresses the original stored order.
type FindingDelta struct {
	State        string         `json:"state"`
	PriorRunID   string         `json:"priorRunId,omitempty"`
	Current      []FindingMatch `json:"current"`
	PriorOnly    []int          `json:"priorOnly"`
	RecheckPrior []int          `json:"recheckPrior"`
}

// FindingMatch includes a prior index only for a unique anchor. An anchor
// can cite a surviving line after a deletion, so it cannot identify an issue.
type FindingMatch struct {
	Index      int    `json:"index"`
	State      string `json:"state"`
	PriorIndex *int   `json:"priorIndex,omitempty"`
}

// CompareFindings reads the catalog in its newest-first admission order.
// Never skip a gap in the PR history to find a more convenient baseline.
// Results contain no code, private anchor keys or feedback.
func CompareFindings(runs []Run, currentID string) FindingDelta {
	d := FindingDelta{State: "unavailable", Current: []FindingMatch{}, PriorOnly: []int{}, RecheckPrior: []int{}}
	var current *Run
	finished := 0
	for i := range runs {
		r := &runs[i]
		if r.FinishedAt != nil {
			finished++
			if finished > maxHistory {
				break
			}
		}
		if current == nil {
			if r.ID != currentID {
				continue
			}
			if state := comparisonBlock(r); state != "" {
				d.State = state
				return d
			}
			current, d.State = r, "no_baseline"
			continue
		}
		if r.ProjectID != current.ProjectID || r.Number != current.Number {
			continue
		}
		if state := comparisonBlock(r); state != "" {
			d.State = state
			return d
		}
		if r.ID == current.ID || r.CreatedAt.After(current.CreatedAt) || r.FinishedAt.After(*current.FinishedAt) {
			d.State = "unavailable"
			return d
		}
		if state := comparisonScope(current, r); state != "" {
			d.State = state
			return d
		}
		if strings.EqualFold(r.Head, current.Head) {
			continue
		}
		d.State, d.PriorRunID = "available", r.ID
		next, prior := indexFindings(current.Findings), indexFindings(r.Findings)
		d.Current = make([]FindingMatch, len(current.Findings))
		// Allocate optional index values together, independently of the catalog.
		matches := make([]int, len(current.Findings))
		for idx := range current.Findings {
			state, j := next.match(idx, prior)
			d.Current[idx] = FindingMatch{Index: idx, State: state}
			if j >= 0 {
				matches[idx] = j
				d.Current[idx].PriorIndex = &matches[idx]
			}
		}
		for idx := range r.Findings {
			switch state, _ := prior.match(idx, next); state {
			case "new":
				d.PriorOnly = append(d.PriorOnly, idx)
			case "needs_recheck":
				d.RecheckPrior = append(d.RecheckPrior, idx)
			}
		}
		return d
	}
	return d
}

var summaryKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

func comparisonScope(current, prior *Run) string {
	if prior.ProjectID != current.ProjectID || prior.Number != current.Number ||
		!strings.EqualFold(prior.Repo, current.Repo) || prior.Restricted != current.Restricted ||
		prior.BaseRef != current.BaseRef || !strings.EqualFold(prior.Base, current.Base) {
		return "scope_changed"
	}
	if prior.Team != current.Team || prior.Depth != current.Depth || prior.Panel != current.Panel ||
		prior.EarlierCode != current.EarlierCode || prior.DiscussionContext != current.DiscussionContext ||
		prior.MergedDiscussions != current.MergedDiscussions || !slices.Equal(prior.Models, current.Models) {
		return "profile_changed"
	}
	return ""
}

func comparisonBlock(r *Run) string {
	if r.Status != "completed" || r.FinishedAt == nil {
		return "incomplete"
	}
	if r.FinishedAt.IsZero() || r.FinishedAt.Before(r.CreatedAt) {
		return "unavailable"
	}
	return summaryBlock(r)
}

// The live publisher calls this after checking both revisions and recording
// the summaries. Its run isn't finished until publication succeeds.
func summaryBlock(r *Run) string {
	if r.ID == "" || len(r.ID) > 128 || r.ProjectID == "" || r.Number <= 0 || !github.ValidRepo(r.Repo) {
		return "unavailable"
	}
	if !r.SummaryComplete ||
		r.Findings == nil || len(r.Findings) > review.MaxFindingSummaries ||
		r.Unresolved != 0 || r.UnresolvedHigh != 0 || r.Map != nil && r.Map.Partial {
		return "incomplete"
	}
	if !feedbackHead.MatchString(r.Head) || !feedbackHead.MatchString(r.Base) || len(r.Head) != len(r.Base) ||
		strings.Trim(r.Head, "0") == "" || strings.Trim(r.Base, "0") == "" || strings.TrimSpace(r.BaseRef) == "" ||
		!validReviewProfile(r.Team, r.Depth, r.Models, r.Panel) {
		return "unavailable"
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		if !feedbackEligible(r, i) || !summaryKey.MatchString(f.AnchorKey) || strings.TrimSpace(f.Category) == "" {
			return "incomplete"
		}
	}
	return ""
}

type findingPosition struct {
	path string
	line int
}

type findingIndex struct {
	items []review.Summary
	keys  map[string]int // unique index, or -1 for a repeated key
	lines map[findingPosition]int
}

func indexFindings(items []review.Summary) findingIndex {
	x := findingIndex{items, make(map[string]int, len(items)), make(map[findingPosition]int, len(items))}
	for i, f := range items {
		if _, repeated := x.keys[f.AnchorKey]; repeated {
			x.keys[f.AnchorKey] = -1
		} else {
			x.keys[f.AnchorKey] = i
		}
		x.lines[findingPosition{f.Path, f.Line}]++
	}
	return x
}

// Check for competing matches at both ends of a potential move. For
// example, do not pair A at line 5 with A at line 8 when B now occupies
// line 5. Reversing the comparison yields the same ambiguity.
func (x findingIndex) match(i int, other findingIndex) (state string, index int) {
	f := x.items[i]
	p := findingPosition{f.Path, f.Line}
	j, present := other.keys[f.AnchorKey]
	if x.keys[f.AnchorKey] < 0 || x.lines[p] != 1 || j < 0 {
		return "needs_recheck", -1
	}
	if !present {
		if other.lines[p] == 0 {
			return "new", -1
		}
		return "needs_recheck", -1
	}
	g := other.items[j]
	q := findingPosition{g.Path, g.Line}
	if f.Path != g.Path || f.Category != g.Category || other.lines[q] != 1 {
		return "needs_recheck", -1
	}
	if p == q {
		return "same_anchor", j
	}
	if other.lines[p] == 0 && x.lines[q] == 0 {
		return "possible_move", j
	}
	return "needs_recheck", -1
}
