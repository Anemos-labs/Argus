package console

import (
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

// Match only complete retained reports in the current project. No discussion
// contents, feedback, author identities or model responses enter the index.
// A saved report alone never proves that a PR merged or a thread was resolved.
func priorReviews(runs []Run, p Project, number int, branch string, restricted bool, before time.Time) []review.PriorReview {
	if !p.DiscussionContext || !p.MergedDiscussions || number < 1 || branch == "" {
		return nil
	}
	var result []review.PriorReview
	for i := range runs {
		r := &runs[i]
		if r.Number == number || r.ProjectID != p.ID || r.Repo != p.Repo || r.BaseRef != branch || r.Restricted != restricted ||
			len(r.Findings) == 0 || r.UnsavedFindings != 0 || comparisonBlock(r) != "" || r.FinishedAt.After(before) {
			continue
		}
		if r.Posted == 0 && (r.GitHubReport == nil || len(r.GitHubReport.Threads) == 0) {
			continue
		}
		item := review.PriorReview{Number: r.Number, Head: r.Head, Base: r.Base, BaseRef: r.BaseRef, Restricted: r.Restricted}
		for _, f := range r.Findings {
			item.Anchors = append(item.Anchors, review.PriorAnchor{
				Path: f.Path, Line: f.Line, Category: f.Category, Title: f.Title, Key: f.AnchorKey,
			})
		}
		result = append(result, item)
	}
	return result
}
