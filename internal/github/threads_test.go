package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This transport never opens a socket. Only the exact inbox grant and a
// fixed metadata query are allowed, including on later pages.
type threadFixture struct {
	t       *testing.T
	pages   []string
	status  int
	cursors []any
}

func (f *threadFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	response := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if r.Method != http.MethodPost || r.URL.Host != "fixture.invalid" || r.URL.RawQuery != "" ||
		r.Header.Get("Content-Type") != "application/json" {
		f.t.Error("unexpected request outside the GitHub fixture")
		return response(400, "")
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if r.URL.Path == "/app/installations/7/access_tokens" {
		var req struct {
			Permissions  map[string]string
			Repositories []string
		}
		if d.Decode(&req) != nil || !maps.Equal(req.Permissions, map[string]string{"metadata": "read", "pull_requests": "read"}) ||
			!slices.Equal(req.Repositories, []string{"project"}) {
			f.t.Error("thread query requested broader permissions")
			return response(400, "")
		}
		return response(201, fmt.Sprintf(`{"token":"thread-fixture","expires_at":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339)))
	}
	var req struct {
		Query     string
		Variables map[string]any
	}
	if r.URL.Path != "/graphql" || r.Header.Get("Authorization") != "Bearer thread-fixture" ||
		d.Decode(&req) != nil || req.Query != reviewThreadQuery || len(req.Variables) != 4 ||
		req.Variables["owner"] != "team" || req.Variables["name"] != "project" || req.Variables["number"] != float64(7) {
		f.t.Error("unexpected GraphQL request, scope or variables")
		return response(400, "")
	}
	if _, ok := req.Variables["after"]; !ok {
		f.t.Error("missing cursor variable")
	}
	for _, field := range []string{"mutation", "body", "author", "login", "databaseId", "path", "diffHunk", "url"} {
		if strings.Contains(req.Query, field) {
			f.t.Errorf("unexpected query field %q", field)
		}
	}
	for _, field := range []string{"reviewThreads(first: 100, after: $after)", "comments(first: 1)", "fullDatabaseId", "isResolved", "isOutdated", "replyTo"} {
		if !strings.Contains(req.Query, field) {
			f.t.Errorf("missing query field %q", field)
		}
	}
	i := len(f.cursors)
	f.cursors = append(f.cursors, req.Variables["after"])
	if i >= len(f.pages) {
		f.t.Error("unexpected extra page")
		return response(400, "")
	}
	return response(f.status, f.pages[i])
}

func threadClient(t *testing.T) (*Client, *threadFixture) {
	t.Helper()
	f := &threadFixture{t: t, status: 200}
	a := testApp(t, "https://fixture.invalid")
	a.HTTP.Transport = f
	c, err := a.InboxClientFor(t.Context(), 7, "Team/Project")
	if err != nil {
		t.Fatal(err)
	}
	return c, f
}

func threadRow(i int, id string) string {
	return fmt.Sprintf(`{"id":"T_%d","isResolved":true,"isOutdated":false,"comments":{"totalCount":3,"nodes":[{"fullDatabaseId":%s,"replyTo":null}]}}`, i, id)
}

func threadResponse(total int, more bool, cursor string, nodes ...string) string {
	end := "null"
	if cursor != "" {
		end = strconv.Quote(cursor)
	}
	return fmt.Sprintf(`{"data":{"repository":{"id":"R_demo","nameWithOwner":"Team/Project","pullRequest":{"id":"PR_7","number":7,"reviewThreads":{"totalCount":%d,"pageInfo":{"hasNextPage":%t,"endCursor":%s},"nodes":[%s]}}}}}`, total, more, end, strings.Join(nodes, ","))
}

func TestReviewThreadStates(t *testing.T) {
	c, f := threadClient(t)
	f.pages = []string{
		threadResponse(3, true, "cursor-one", threadRow(1, `"4294967299"`)),
		threadResponse(3, false, "cursor-two",
			strings.NewReplacer(`"isResolved":true`, `"isResolved":false`, `"isOutdated":false`, `"isOutdated":true`, `"totalCount":3`, `"totalCount":1`).Replace(threadRow(2, "9007199254740993")),
			threadRow(3, `"9223372036854775807"`)),
	}
	got, err := c.ReviewThreadStates(t.Context(), "TEAM/project", 7)
	want := map[int64]ReviewThreadState{
		4294967299:       {Resolved: true, Replies: 2},
		9007199254740993: {Outdated: true},
		math.MaxInt64:    {Resolved: true, Replies: 2},
	}
	if err != nil || !maps.Equal(got, want) || !slices.Equal(f.cursors, []any{nil, "cursor-one"}) {
		t.Fatalf("thread states, identifiers or cursor order differed: %v", err)
	}
	f.cursors = nil
	f.pages = []string{threadResponse(0, false, "")}
	if got, err := c.ReviewThreadStates(t.Context(), inboxRepo, 7); err != nil || got == nil || len(got) != 0 {
		t.Fatal("a verified empty listing must return a non-nil empty map")
	}
}

func TestReviewThreadScope(t *testing.T) {
	c, f := threadClient(t)
	check := func(ctx context.Context, client *Client, repo string, n int, want error) {
		t.Helper()
		got, err := client.ReviewThreadStates(ctx, repo, n)
		if got != nil || !errors.Is(err, want) || len(f.cursors) != 0 {
			t.Fatal("invalid request reached the API or returned partial state")
		}
	}
	for _, grant := range []access{publish, fetch, checks, reaction, discover} {
		check(t.Context(), &Client{app: c.app, scope: scope{7, inboxRepo, grant}}, inboxRepo, 7, errScope)
	}
	check(t.Context(), c, "other/project", 7, errScope)
	check(t.Context(), c, "team/../project", 7, errScope)
	check(t.Context(), c, inboxRepo, 0, errInput)
	if strconv.IntSize == 64 {
		large := int64(math.MaxInt32) + 1
		check(t.Context(), c, inboxRepo, int(large), errInput)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(ctx, c, inboxRepo, 7, context.Canceled)
}

func TestReviewThreadIncompleteMetadata(t *testing.T) {
	c, f := threadClient(t)
	first := threadResponse(2, true, "first", threadRow(1, "11"))
	second := threadResponse(2, false, "second", threadRow(2, "12"))
	change := func(old, next string) string {
		t.Helper()
		if !strings.Contains(second, old) {
			t.Fatal("missing thread fixture field")
		}
		return strings.Replace(second, old, next, 1)
	}
	for name, bad := range map[string]string{
		"GraphQL error with data": change(`"data":`, `"errors":[{"message":"private-sentinel"}],"data":`),
		"overwritten errors":      change(`"data":`, `"errors":[{}],"errors":[],"data":`),
		"null repository":         `{"data":{"repository":null}}`,
		"bad document":            second + "{}",
		"repo name":               change("Team/Project", "Other/Project"),
		"repo identity":           change("R_demo", "R_other"),
		"pull identity":           change("PR_7", "PR_other"),
		"pull number":             change(`"number":7`, `"number":8`),
		"changed count":           change(`"totalCount":2`, `"totalCount":3`),
		"has next":                change(`"hasNextPage":false`, `"hasNextPage":true`),
		"cursor cycle":            change("second", "first"),
		"thread repeated":         change("T_2", "T_1"),
		"root repeated":           change(`"fullDatabaseId":12`, `"fullDatabaseId":11`),
		"root missing":            change(`"fullDatabaseId":12`, `"fullDatabaseId":null`),
		"root is reply":           change(`"replyTo":null`, `"replyTo":{"id":"review"}`),
		"no root evidence":        change(`,"replyTo":null`, ""),
		"no root comment":         change(`"totalCount":3`, `"totalCount":0`),
		"count overflows":         change(`"totalCount":3`, `"totalCount":2147483648`),
		"unknown resolution":      change(`"isResolved":true`, `"isResolved":null`),
		"missing outdated":        change(`"isOutdated":false,`, ""),
		"duplicate state":         change(`"isResolved":true`, `"isResolved":false,"isResolved":true`),
		"no rows":                 threadResponse(2, false, "second"),
	} {
		t.Run(name, func(t *testing.T) {
			f.cursors = nil
			f.pages = []string{first, bad}
			got, err := c.ReviewThreadStates(t.Context(), inboxRepo, 7)
			if got != nil || !errors.Is(err, errResponse) || strings.Contains(err.Error(), "private-sentinel") || len(f.cursors) != 2 {
				t.Fatal("partial, ambiguous or private metadata escaped a failed second page")
			}
		})
	}
	for _, id := range []string{`""`, `"0001"`, `"1e2"`, "0", "-1", "1.5", "9223372036854775808"} {
		f.cursors = nil
		f.pages = []string{threadResponse(1, false, "last", threadRow(1, id))}
		if got, err := c.ReviewThreadStates(t.Context(), inboxRepo, 7); err == nil || got != nil {
			t.Fatal("invalid REST comment identity accepted")
		}
	}
}

func TestReviewThreadLimitsAndStatus(t *testing.T) {
	c, f := threadClient(t)
	check := func(status int, pages []string, wantCalls int, want error) {
		t.Helper()
		f.status, f.pages, f.cursors = status, pages, nil
		got, err := c.ReviewThreadStates(t.Context(), inboxRepo, 7)
		if got != nil || err == nil || want != nil && !errors.Is(err, want) || len(f.cursors) != wantCalls || strings.Contains(err.Error(), "private-sentinel") {
			t.Fatal("partial result, unbounded query or unsafe HTTP failure")
		}
	}
	check(206, []string{threadResponse(0, false, "")}, 1, errResponse)
	check(502, []string{"private-sentinel"}, 1, nil)
	check(200, []string{threadResponse(1, true, "")}, 1, errResponse)
	check(200, []string{threadResponse(2, true, "", threadRow(1, "11"))}, 1, errResponse)
	check(200, []string{threadResponse(1001, true, "first", threadRow(1, "11"))}, 1, errSize)
	check(200, []string{strings.Repeat(" ", 256<<10) + "{}"}, 1, errSize)
	var pages []string
	for i := 1; i <= maxThreadPages; i++ {
		pages = append(pages, threadResponse(maxThreadPages+1, true, strconv.Itoa(i), threadRow(i, strconv.Itoa(i))))
	}
	check(200, pages, maxThreadPages, errSize)

	// A full final page is complete when GitHub says there is no successor.
	f.cursors, f.pages = nil, nil
	const total = maxThreadPages * threadPageSize
	for page := range maxThreadPages {
		rows := make([]string, threadPageSize)
		for j := range rows {
			id := page*threadPageSize + j + 1
			rows[j] = threadRow(id, strconv.Itoa(id))
		}
		f.pages = append(f.pages, threadResponse(total, page+1 < maxThreadPages, strconv.Itoa(page+1), rows...))
	}
	got, err := c.ReviewThreadStates(t.Context(), inboxRepo, 7)
	if err != nil || len(got) != total || len(f.cursors) != maxThreadPages || got[total].Replies != 2 {
		t.Fatal("a complete listing at the exact page bound was dropped")
	}
}
