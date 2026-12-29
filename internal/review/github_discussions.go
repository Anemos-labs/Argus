package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/github"
)

var errDiscussionDelivery = errors.New("GitHub did not confirm every discussion.")

// Index only the current PR's root comments by this App. GitHub may move a
// comment on a later push. Require the current RIGHT coordinate and the key
// computed at the original coordinate. A reply never establishes ownership.
func discussionRoots(ctx context.Context, gh *github.Client, repo string, number int, out Outcome, plan ThreadPlan) (map[int]string, error) {
	comments, err := gh.ReviewComments(ctx, repo, number)
	if err != nil {
		return nil, errDiscussionDelivery
	}
	type coordinate struct {
		path string
		line int
	}
	wanted := make(map[coordinate][]ThreadDraft)
	for _, d := range plan.Threads {
		at := coordinate{d.Path, d.Line}
		wanted[at] = append(wanted[at], d)
	}
	roots := make(map[int]string)
	for _, c := range comments {
		if c.InReplyTo != 0 {
			continue
		}
		first, _, _ := strings.Cut(c.Body, "\n")
		if !strings.HasPrefix(first, "<!-- argus:discussion:v1:") {
			continue
		}
		own, err := gh.OwnsComment(ctx, c)
		if err != nil {
			return nil, errDiscussionDelivery
		}
		if !own {
			continue
		}
		if c.Side != "RIGHT" || c.OriginalLine <= 0 || !objectID.MatchString(c.OriginalCommitID) {
			// A partial root record cannot safely exclude a prior publication.
			return nil, errDiscussionDelivery
		}
		line := c.Line
		if c.OriginalCommitID == out.Head {
			line = c.OriginalLine
		}
		if line <= 0 {
			continue
		}
		for _, draft := range wanted[coordinate{c.Path, line}] {
			original := out.Findings[draft.Index]
			original.Line = c.OriginalLine
			if strings.TrimSpace(first) != "<!-- argus:discussion:v1:"+githubDiscussionKey(repo, number, original)+" -->" {
				continue
			}
			if roots[draft.Index] != "" {
				return nil, errDiscussionDelivery
			}
			roots[draft.Index] = fmt.Sprintf("https://github.com/%s/pull/%d#discussion_r%d", repo, number, c.ID)
		}
	}
	return roots, nil
}

// PublishGitHubThreads submits one COMMENT review and maintains one PR index.
// The index is rendered after readback, so even a lost response cannot turn
// an unconfirmed write into a fabricated discussion link. An explicit retry
// must first reconcile existing roots. It cannot resolve or edit a thread.
func PublishGitHubThreads(ctx context.Context, gh *github.Client, repo string, number int, out Outcome, current func() bool) (GitHubReport, error) {
	receipt := GitHubReport{Mode: "threads", Failed: true}
	plan, err := GitHubThreadPlan(repo, number, out)
	if err != nil || current == nil {
		return receipt, errGitHubReport
	}
	unlock, err := reservePublication(gh, repo, number, plan.Body)
	if err != nil {
		return receipt, err
	}
	defer unlock()
	target, err := reportTarget(ctx, gh, repo, number)
	if err != nil {
		return receipt, err
	}
	roots := make(map[int]string)
	if len(plan.Threads) > 0 {
		roots, err = discussionRoots(ctx, gh, repo, number, out, plan)
		if err != nil {
			return receipt, err
		}
	}
	batch := github.Review{CommitID: out.Head, Event: "COMMENT", Body: plan.ReviewBody}
	for _, d := range plan.Threads {
		if roots[d.Index] == "" {
			batch.Comments = append(batch.Comments, github.ReviewComment{Path: d.Path, Line: d.Line, Side: "RIGHT", Body: d.Body})
		}
	}
	if len(batch.Comments) > 0 {
		if ctx.Err() != nil || !current() {
			return receipt, errGitHubReport
		}
		// A timeout or a dropped response does not tell us whether the
		// review was accepted. Reconcile on every outcome, without replay.
		writeErr := gh.PostReview(ctx, repo, number, batch)
		after, readErr := discussionRoots(ctx, gh, repo, number, out, plan)
		// A successful review can take a moment to reach the list endpoint.
		// Read once more when that response is valid but incomplete.
		if writeErr == nil && readErr == nil && len(after) < plan.Shown {
			select {
			case <-time.After(650 * time.Millisecond):
				refreshed, e := discussionRoots(ctx, gh, repo, number, out, plan)
				if e == nil && len(refreshed) >= len(after) {
					after = refreshed
				}
			case <-ctx.Done():
			}
		}
		if readErr == nil {
			roots = after
		}
		receipt.ThreadFailure = readErr != nil || len(roots) != plan.Shown
	}
	for _, d := range plan.Threads {
		if url := roots[d.Index]; url != "" {
			receipt.Threads = append(receipt.Threads, GitHubThread{Index: d.Index, URL: url})
		}
	}
	receipt.Shown, receipt.Withheld = plan.Shown, plan.Withheld
	if ctx.Err() != nil || !current() {
		return receipt, errGitHubReport
	}
	body := plan.linkedBody(roots)
	url, storeErr := storeReport(ctx, gh, repo, number, body, target)
	if storeErr != nil {
		return receipt, storeErr
	}
	receipt.URL, receipt.Failed = url, false
	if receipt.ThreadFailure {
		return receipt, errDiscussionDelivery
	}
	return receipt, nil
}
