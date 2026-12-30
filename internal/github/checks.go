package github

import (
	"context"
	"crypto/rand"
	"net/http"
	"regexp"
	"strings"
)

// CheckName is the stable status name used by GitHub branch protection.
const CheckName = "Argus / review"

// ChecksClientFor obtains a check-only token for an explicitly enabled gate.
// Ordinary review clients cannot start, finish, or request access to checks.
func (a *App) ChecksClientFor(ctx context.Context, installation int64, repo string) (*Client, error) {
	return a.client(ctx, scope{installation, repo, checks})
}

// StartCheck creates one in-progress check attached to the verified head SHA.
func (c *Client) StartCheck(ctx context.Context, repo, sha string) (*CheckRun, error) {
	if !validSHA(sha) {
		return nil, errInput
	}
	// The public identifier is new for each attempt. It contains no job,
	// project, provider or user data, even on a restricted review.
	r := &CheckRun{client: c, repo: repo, head: sha, reference: "argus-" + rand.Text()}
	in := map[string]any{"name": CheckName, "head_sha": sha, "external_id": r.reference,
		"status": "in_progress", "output": checkStages["fetch"]}
	var response checkSnapshot
	if err := c.request(ctx, repo, checks, http.MethodPost, "/check-runs", in, &response); err != nil {
		if waitForCheck(ctx, err) && r.findStarted(ctx) {
			return r, nil
		}
		return nil, err
	}
	if response.ID <= 0 || (response.App != nil && response.App.ID != c.app.ID) ||
		(response.Name != "" && response.Name != CheckName) ||
		(response.Head != "" && !strings.EqualFold(response.Head, sha)) ||
		(response.Status != "" && response.Status != "in_progress") ||
		(response.Reference != "" && response.Reference != r.reference) {
		return nil, errResponse
	}
	r.id = response.ID
	return r, nil
}

var (
	plainSummary = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .,;:()'!?%+-]{0,319}$`)
	opaqueValue  = regexp.MustCompile(`[A-Za-z0-9]{24}|[A-Za-z0-9]\.[A-Za-z0-9]`)
)

// Finish takes a short, service-authored status or count. Never supply
// source text, model output, API responses or diagnostic logs. Check summaries
// support Markdown, so fall back to a fixed message for rich or long input.
func (r *CheckRun) Finish(ctx context.Context, reason CheckReason, summary string) error {
	result, ok := checkResult[reason]
	if r == nil || r.client == nil || r.id <= 0 || !ok {
		return errInput
	}
	summary = strings.TrimSpace(summary)
	if !plainSummary.MatchString(summary) || opaqueValue.MatchString(summary) {
		summary = result.title + "."
	}
	return r.deliver(ctx, result.conclusion, checkOutput{result.title, summary})
}
