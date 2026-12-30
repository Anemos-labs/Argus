package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPullStatesIdentityAndFieldErrors(t *testing.T) {
	repo := Repository{ID: 11, Installation: 7, FullName: inboxRepo, DefaultBranch: "main"}
	const metadata = `"databaseId":11,"nameWithOwner":"Team/Project","isPrivate":false,"isDisabled":false,"isArchived":false`
	pr := fmt.Sprintf(`{"number":33,"state":"MERGED","baseRef":"main","head":%q,"base":%q}`, strings.Repeat("a", 40), strings.Repeat("b", 40))
	body := `{"data":{"repository":{` + metadata + `,"pr33":` + pr + `,"pr34":` + strings.Replace(pr, "33", "34", 1) + `}}`
	for _, tc := range []struct {
		name, value     string
		reject, partial bool
	}{
		{"clean", body + `}`, false, false},
		{"field", body + `,"errors":[{"path":["repository","pr34","head"]}]}`, false, true},
		{"null", strings.Split(body, `,"pr34"`)[0] + `,"pr34":null}}}`, false, true},
		{"bad number", strings.Replace(body, `"number":34`, `"number":33`, 1) + `}`, false, true},
		{"unrelated error", body + `,"errors":[{"path":["repository","other"]}]}`, true, false},
		{"rate limit", body + `,"errors":[{"message":"private-fixture"}]}`, true, false},
		{"duplicate", body + `,"errors":[],"Errors":[]}`, true, false},
		{"owner", strings.Replace(body, "Team/Project", "Other/Project", 1) + `}`, true, false},
		{"identity", strings.Replace(body, ":11", ":14", 1) + `}`, true, false},
		{"visibility", strings.Replace(body, ":false", ":true", 1) + `}`, true, false},
		{"disabled", strings.Replace(body, `"isDisabled":false`, `"isDisabled":true`, 1) + `}`, true, false},
		{"archived", strings.Replace(body, `"isArchived":false`, `"isArchived":true`, 1) + `}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/app/installations/7/access_tokens" {
					issueFixture(w, "inbox-test", time.Now())
					return
				}
				var req struct {
					Query     string
					Variables map[string]string
				}
				if r.Method != "POST" || r.URL.Path != "/graphql" || json.NewDecoder(r.Body).Decode(&req) != nil ||
					req.Variables["owner"] != "team" || req.Variables["name"] != "project" ||
					!strings.HasPrefix(req.Query, "query ArgusPullStates(") || strings.Count(req.Query, "pullRequest(") != 2 ||
					!strings.Contains(req.Query, "pr33:pullRequest(number:33){number state head:headRefOid base:baseRefOid baseRef:baseRefName}") {
					t.Error("wrong query")
				}
				_, _ = w.Write([]byte(tc.value))
			})
			c, err := a.InboxClientFor(t.Context(), 7, inboxRepo)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := c.PullStates(t.Context(), repo, []int{34, 33})
			if tc.reject {
				if !errors.Is(err, errResponse) || rows != nil {
					t.Error("accepted ambiguous repository data", rows, err)
				}
			} else if err != nil || len(rows) != 2 || rows[1].Number != 33 || rows[1].State != "merged" ||
				tc.partial && rows[0] != (PullState{}) || !tc.partial && rows[0].Number != 34 {
				t.Error("wrong PR state or failed to isolate missing row", rows, err)
			}
		})
	}
}

func TestPullStateBatchBounds(t *testing.T) {
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app/installations/7/access_tokens" {
			t.Error("unexpected state query")
		}
		issueFixture(w, "inbox-test", time.Now())
	})
	c, err := a.InboxClientFor(t.Context(), 7, inboxRepo)
	if err != nil {
		t.Fatal(err)
	}
	repo := Repository{ID: 11, Installation: 7, FullName: inboxRepo, DefaultBranch: "main"}
	for _, numbers := range [][]int{nil, {0}, {-3}, {4, 4}, {math.MaxInt32 + 1}, make([]int, PullStateBatch+1)} {
		if _, err := c.PullStates(t.Context(), repo, numbers); !errors.Is(err, errInput) {
			t.Error("invalid batch", err)
		}
	}
	repo.Installation++
	if _, err := c.PullStates(t.Context(), repo, []int{33}); !errors.Is(err, errScope) {
		t.Error("wrong installation", err)
	}
}
