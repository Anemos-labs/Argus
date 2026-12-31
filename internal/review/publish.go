package review

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

func (rn *Runner) publicationWarning(action string, err error) {
	if rn.Log != nil {
		rn.Log.Warn(action, "err", err)
	}
}

// walkthrough edits the app's existing comment. If the lookup fails, let
// update retry the lookup later instead of creating a duplicate comment.
func (rn *Runner) walkthrough(ctx context.Context, gh *github.Client, j webhook.Job, rep *Report, state string) int64 {
	cs, err := gh.Comments(ctx, j.Repo, j.Number)
	if err != nil {
		rn.publicationWarning("list walkthroughs", err)
		return 0
	}
	for _, c := range cs {
		first, _, _ := strings.Cut(c.Body, "\n")
		if strings.TrimSpace(first) != WalkthroughMarker {
			continue
		}
		own, err := gh.OwnsComment(ctx, c)
		if err != nil {
			rn.publicationWarning("check walkthrough author", err)
			return 0
		}
		if own {
			if !rn.update(ctx, gh, j, c.ID, rep, state) {
				return 0
			}
			return c.ID
		}
	}
	c, err := gh.Comment(ctx, j.Repo, j.Number, Walkthrough(j.Repo, j.Number, rep, state))
	if err != nil {
		rn.publicationWarning("post walkthrough", err)
		return 0
	}
	return c.ID
}

// update reports whether GitHub accepted the final walkthrough. A missing
// initial comment triggers a fresh lookup before attempting to create one.
func (rn *Runner) update(ctx context.Context, gh *github.Client, j webhook.Job, id int64, rep *Report, state string) bool {
	if id == 0 {
		return rn.walkthrough(ctx, gh, j, rep, state) != 0
	}
	if err := gh.EditComment(ctx, j.Repo, id, Walkthrough(j.Repo, j.Number, rep, state)); err != nil {
		rn.publicationWarning("edit walkthrough", err)
		return false
	}
	return true
}

// unposted checks both possible destinations. Anyone can copy a hidden
// marker into a comment, so match the authenticated app before honoring one.
// Filter the local candidate slice in place and avoid fetching review bodies
// when all candidates already have inline threads.
func unposted(ctx context.Context, gh *github.Client, repo string, number int, items []Finding, index *walkthroughThreads) ([]Finding, error) {
	for i, list := range []func(context.Context, string, int) ([]github.Comment, error){gh.ReviewComments, gh.ReviewBodies} {
		cs, err := list(ctx, repo, number)
		if err != nil {
			return nil, err
		}
		var bodies []string
		for _, c := range cs {
			if !findingRE.MatchString(c.Body) {
				continue
			}
			own, err := gh.OwnsComment(ctx, c)
			if err != nil {
				return nil, err
			}
			if own {
				if i == 0 {
					index.observe(c)
				}
				bodies = append(bodies, c.Body)
			}
		}
		if len(bodies) == 0 {
			continue
		}
		seen := Posted(bodies)
		remaining := items[:0]
		for _, f := range items {
			if !seen[Fingerprint(f)] {
				remaining = append(remaining, f)
			}
		}
		items = remaining
		if len(items) == 0 {
			break
		}
	}
	return items[:min(maxPublished, len(items))], nil
}

// position clips a multi-line quote to a contiguous hunk of changed lines.
// A quote can begin on unchanged context and overlap only one changed line.
func (r *Report) position(at Cite) (first, last int) {
	if !validCite(at) {
		return 0, 0
	}
	end := at.Line + strings.Count(strings.TrimRight(at.Quote, "\n"), "\n")
	if r.Changes == nil { // older reports have only the anchor
		return at.Line, min(end, at.Line+19)
	}
	for _, change := range r.Changes {
		if change.File != at.File {
			continue
		}
		for _, hunk := range change.Lines {
			first = max(hunk[0], at.Line)
			last = min(hunk[1], end, first+19)
			if first <= last && hunk[0] > 0 {
				return first, last
			}
		}
	}
	return 0, 0
}

// fallbackBody keeps every fingerprint and enough evidence for triage. Its
// per-field limits keep even maxPublished entries under 60 KiB.
func fallbackBody(repo, commit string, items []Finding) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n**%d %s without inline positions**\n", len(items), plural(len(items), "finding", "findings"))
	for _, f := range items {
		fmt.Fprintf(&b, "\n---\n\n%s · **%s** · %s\n\n%s\n\n",
			severity(f.Severity), markdown(f.Title, 180), location(repo, commit, f.at()), markdown(f.Claim, 620))
		if strings.TrimSpace(f.Fix) != "" {
			fmt.Fprintf(&b, "**Suggested fix** %s\n\n", markdown(f.Fix, 500))
		}
		fmt.Fprintf(&b, findingMarker+"\n", Fingerprint(f))
	}
	return b.String()
}

// post publishes one COMMENT review for new verified findings. A 422 on
// inline positions gets a single body-only fallback. Never retry ambiguous
// writes, which GitHub might already have applied.
func (rn *Runner) post(ctx context.Context, gh *github.Client, pr *github.PullRequest, rep *Report) (int, error) {
	if pr == nil || rep == nil || pr.State != "open" || !commitRE.MatchString(rep.Commit) || !strings.EqualFold(rep.Commit, pr.Head.SHA) {
		return 0, errors.New("review does not match the open pull request")
	}
	items, _ := rep.actionable()
	if len(items) == 0 {
		return 0, nil
	}
	repo := pr.Base.Repo.FullName
	rep.brief.threads = rep.threadIndex(repo, pr.Number, rn.Cfg.Bot, items)
	fresh, err := unposted(ctx, gh, repo, pr.Number, items, &rep.brief.threads)
	if err != nil || len(fresh) == 0 {
		return 0, err
	}
	rv := github.Review{CommitID: rep.Commit, Event: "COMMENT"}
	var fallback []Finding
	for _, f := range fresh {
		at := f.at()
		first, last := rep.position(at)
		if f.Anchor == nil || first == 0 {
			fallback = append(fallback, f)
			continue
		}
		c := github.ReviewComment{Path: at.File, Line: last, Side: "RIGHT", Body: Comment(repo, rep.Commit, rn.Cfg.Bot, f)}
		if last > first {
			c.StartLine, c.StartSide = first, "RIGHT"
		}
		rv.Comments = append(rv.Comments, c)
	}
	rv.Body = ReviewBody(repo, rep, len(rv.Comments)) + fallbackBody(repo, rep.Commit, fallback)
	err = gh.PostReview(ctx, repo, pr.Number, rv)
	var apiErr *github.Error
	if len(rv.Comments) > 0 && errors.As(err, &apiErr) && apiErr.Status == http.StatusUnprocessableEntity && apiErr.RetryAfter == 0 {
		rv.Comments = nil
		rv.Body = ReviewBody(repo, rep, 0) + fallbackBody(repo, rep.Commit, fresh)
		err = gh.PostReview(ctx, repo, pr.Number, rv)
	}
	if err != nil {
		return 0, err
	}
	rep.brief.threads.refresh(ctx, gh, rv.Comments)
	return len(fresh), nil
}
