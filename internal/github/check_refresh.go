package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (r *CheckRun) ID() int64 { return r.id }

// CurrentCheck binds a status change to the latest completed check from
// this App on the reviewed SHA. Never create another check during a refresh.
func (c *Client) CurrentCheck(ctx context.Context, repo, head string, id int64, started, finished time.Time, previous CheckReason) (*CheckRun, error) {
	if !validSHA(head) || !c.allows(checks) || previous.Conclusion() == "" {
		return nil, errInput
	}
	query := url.Values{"app_id": {strconv.FormatInt(c.app.ID, 10)}, "check_name": {CheckName}, "filter": {"latest"}, "per_page": {"100"}}
	var page struct {
		Count int             `json:"total_count"`
		Runs  []checkSnapshot `json:"check_runs"`
	}
	if err := c.request(ctx, repo, checks, http.MethodGet, "/commits/"+head+"/check-runs?"+query.Encode(), nil, &page); err != nil {
		return nil, err
	}
	if len(page.Runs) == 0 || page.Count != len(page.Runs) {
		return nil, errResponse
	}
	s := page.Runs[0]
	for _, other := range page.Runs[1:] {
		if other.ID > s.ID {
			s = other
		}
	}
	r := &CheckRun{client: c, repo: repo, id: s.ID, head: head, reference: s.Reference}
	if !r.matches(s) || !strings.HasPrefix(s.Reference, "argus-") || !s.delivered(previous.Conclusion(), s.Output) || s.Output.Title != checkResult[previous].title {
		return nil, errResponse
	}
	if id != 0 {
		if s.ID != id {
			return nil, errResponse
		}
	} else {
		// Legacy runs have no saved check ID. Require the completion to
		// match the final seconds of this job in addition to the verdict.
		var at time.Time
		if started.IsZero() || finished.IsZero() || json.Unmarshal(s.Completed, &at) != nil || at.Before(started.Truncate(time.Second)) || at.Before(finished.Add(-20*time.Second)) || at.After(finished.Add(time.Second)) {
			return nil, errResponse
		}
	}
	return r, nil
}
