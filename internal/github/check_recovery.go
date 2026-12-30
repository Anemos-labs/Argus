package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CheckRun belongs to the client, repository and revision that started it.
// It is never serialized into a review or rebuilt from user input.
type CheckRun struct {
	client    *Client
	repo      string
	id        int64
	head      string
	reference string
}

type checkSnapshot struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Head      string `json:"head_sha"`
	Reference string `json:"external_id"`
	App       *struct {
		ID int64 `json:"id"`
	} `json:"app"`
	Status     string          `json:"status"`
	Conclusion json.RawMessage `json:"conclusion"`
	Completed  json.RawMessage `json:"completed_at"`
	Output     checkOutput     `json:"output"`
}

func (r *CheckRun) matches(s checkSnapshot) bool {
	return s.ID > 0 && s.Name == CheckName && strings.EqualFold(s.Head, r.head) &&
		s.Reference == r.reference && s.App != nil && s.App.ID == r.client.app.ID
}

func (s checkSnapshot) pending() bool {
	// A missing field is not proof that the check is still open.
	return s.Status == "in_progress" && string(s.Conclusion) == "null" && string(s.Completed) == "null"
}

func (s checkSnapshot) delivered(conclusion string, output checkOutput) bool {
	var saved string
	var finished time.Time
	return s.Status == "completed" && json.Unmarshal(s.Completed, &finished) == nil && !finished.IsZero() &&
		json.Unmarshal(s.Conclusion, &saved) == nil && saved == conclusion && s.Output == output
}

// Only the Checks client can reconcile a write. GitHub's generic transport
// must never replay a POST or a PATCH. Respect server cooldowns and use the
// time remaining on the original operation.
func waitForCheck(ctx context.Context, err error) bool {
	delay := retryDelay(err, 0)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errResponse) {
		delay = time.Second
	}
	if delay <= 0 || delay > 5*time.Second || ctx.Err() != nil {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(max(delay, time.Second)):
		return ctx.Err() == nil
	}
}

// A lost creation response must never lead to a second check. Only adopt a
// single in-progress match with this request's random reference, even if the
// same App has several reviews of the same commit.
func (r *CheckRun) findStarted(ctx context.Context) bool {
	var page struct {
		Count int             `json:"total_count"`
		Runs  []checkSnapshot `json:"check_runs"`
	}
	c := r.client
	query := url.Values{
		"app_id":     {strconv.FormatInt(c.app.ID, 10)},
		"check_name": {CheckName},
		"filter":     {"all"},
		"per_page":   {"100"},
	}
	path := "/commits/" + r.head + "/check-runs?" + query.Encode()
	if c.request(ctx, r.repo, checks, http.MethodGet, path, nil, &page) != nil ||
		page.Count != len(page.Runs) || page.Count > 100 {
		return false
	}
	var id int64
	for _, s := range page.Runs {
		if s.Reference != r.reference {
			continue
		}
		if id != 0 || !r.matches(s) || !s.pending() {
			return false
		}
		id = s.ID
	}
	r.id = id
	return id > 0
}

// After an ambiguous response, read this exact check before deciding whether
// a second identical update is safe. Never overwrite a terminal decision.
func (r *CheckRun) deliver(ctx context.Context, conclusion string, output checkOutput) error {
	c := r.client
	path := "/check-runs/" + strconv.FormatInt(r.id, 10)
	in := map[string]any{"status": "completed", "conclusion": conclusion, "output": output}
	for attempt := 0; ; attempt++ {
		// Leave room for a read and one more write inside the final 15 seconds.
		write, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.request(write, r.repo, checks, http.MethodPatch, path, in, nil)
		cancel()
		if err == nil || !waitForCheck(ctx, err) {
			return err
		}
		var s checkSnapshot
		if c.request(ctx, r.repo, checks, http.MethodGet, path, nil, &s) != nil ||
			s.ID != r.id || !r.matches(s) {
			return err
		}
		if s.delivered(conclusion, output) {
			return nil
		}
		if attempt != 0 || !s.pending() {
			return err
		}
	}
}
