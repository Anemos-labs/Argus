package github

import (
	"context"
	"fmt"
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
func (c *Client) StartCheck(ctx context.Context, repo, sha string) (int64, error) {
	if !validSHA(sha) {
		return 0, errInput
	}
	var response struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Head string `json:"head_sha"`
		App  *struct {
			ID int64 `json:"id"`
		} `json:"app"`
	}
	in := map[string]string{"name": CheckName, "head_sha": sha, "status": "in_progress"}
	if err := c.request(ctx, repo, checks, http.MethodPost, "/check-runs", in, &response); err != nil {
		return 0, err
	}
	if response.ID <= 0 || (response.App != nil && response.App.ID != c.app.ID) ||
		(response.Name != "" && response.Name != CheckName) ||
		(response.Head != "" && !strings.EqualFold(response.Head, sha)) {
		return 0, errResponse
	}
	return response.ID, nil
}

var (
	plainSummary = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .,;:()'!?%+-]{0,319}$`)
	opaqueValue  = regexp.MustCompile(`[A-Za-z0-9]{24}|[A-Za-z0-9]\.[A-Za-z0-9]`)
)

// FinishCheck takes a short, service-authored status or count. Never supply
// source text, model output, API responses or diagnostic logs. Check summaries
// support Markdown, so fall back to a fixed message for rich or long input.
func (c *Client) FinishCheck(ctx context.Context, repo string, id int64, conclusion, summary string) error {
	if id <= 0 {
		return errInput
	}
	var title string
	switch conclusion {
	case "success":
		title = "Argus review passed"
	case "failure":
		title = "Argus review failed"
	case "cancelled":
		title = "Argus review canceled"
	case "action_required":
		title = "Argus review needs attention"
	default:
		return errInput
	}
	summary = strings.TrimSpace(summary)
	if !plainSummary.MatchString(summary) || opaqueValue.MatchString(summary) {
		summary = title + "."
	}
	in := map[string]any{
		"status":     "completed",
		"conclusion": conclusion,
		"output":     map[string]string{"title": title, "summary": summary},
	}
	return c.request(ctx, repo, checks, http.MethodPatch, fmt.Sprintf("/check-runs/%d", id), in, nil)
}
