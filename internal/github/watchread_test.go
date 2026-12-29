package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	watchRepoPath = "/repos/team/project"
	watchPRPath   = watchRepoPath + "/pulls/17"
)

// Use the same synthetic inbox grant as the listing tests. All metadata
// changes happen in memory, with no HTTP server or external connection.
type watchReadFixture struct {
	origin, pull             any
	originStatus, pullStatus int
	paths                    []string
	cancel                   context.CancelFunc
}

func (f *watchReadFixture) client(t *testing.T) *Client {
	t.Helper()
	c := watchClient(t, nil)
	c.app.HTTP.Transport = watchTransport(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 20*time.Second || req.Method != http.MethodGet ||
			req.URL.Host != "example.invalid" || req.URL.RawQuery != "" ||
			req.Header.Get("Authorization") != "Bearer synthetic-watch" {
			t.Fatal("unexpected read grant, query or deadline")
		}
		f.paths = append(f.paths, req.URL.Path)
		body, status := f.origin, f.originStatus
		switch req.URL.Path {
		case watchRepoPath:
		case watchPRPath:
			body, status = f.pull, f.pullStatus
			if f.cancel != nil {
				f.cancel()
			}
		default:
			t.Fatal("unexpected endpoint")
		}
		raw, literal := body.(string)
		if !literal {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal("invalid fixture")
			}
			raw = string(b)
		}
		if status == 0 {
			status = http.StatusOK
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw)),
			Header: http.Header{"Location": {"https://other.invalid/redirect"}}}, nil
	})
	return c
}

func TestWatchReadOnlyReturnsAdmissionFields(t *testing.T) {
	for _, role := range []string{"MEMBER", "OWNER", "COLLABORATOR"} {
		row := watchRow(17)
		delete(row, "updated_at")
		row["author_association"] = role
		row["html_url"] = "https://example.invalid/untrusted"
		row["head"].(map[string]any)["repo"].(map[string]any)["clone_url"] = "untrusted"
		row["base"].(map[string]any)["repo"].(map[string]any)["clone_url"] = "untrusted"
		row["base"].(map[string]any)["sha"] = strings.Repeat("B", 40)
		f := watchReadFixture{origin: watchMetadata(), pull: row}
		pr, err := f.client(t).ReadWatchPR(t.Context(), inboxRepo, 17)
		if err != nil || pr == nil || pr.Number != 17 || pr.State != "open" || pr.Draft ||
			pr.AuthorAssociation != role || pr.NeedsApproval(&Repository{ID: 11, FullName: inboxRepo, Private: true}) ||
			pr.Base.Ref != "releases/v1" || pr.Base.SHA != strings.Repeat("b", 40) || pr.Head.SHA != strings.Repeat("a", 40) ||
			!pr.Base.Repo.Private || !pr.Head.Repo.Private {
			t.Fatalf("valid same-origin PR lost its verified identity for %s", role)
		}
		if pr.Title != "" || pr.Body != "" || pr.URL != "" || pr.Head.Ref != "" ||
			pr.Base.Repo.CloneURL != "" || pr.Head.Repo.CloneURL != "" {
			t.Fatal("unrelated content escaped the unattended read")
		}
		if !slices.Equal(f.paths, []string{watchRepoPath, watchPRPath}) {
			t.Fatal("missing fresh identity or PR lookup")
		}
	}
}

func TestWatchReadRefreshesEveryTime(t *testing.T) {
	origin, row := watchMetadata(), watchRow(17)
	f := watchReadFixture{origin: origin, pull: row}
	c := f.client(t)
	before, err := c.ReadWatchPR(t.Context(), inboxRepo, 17)
	if err != nil {
		t.Fatal(err)
	}
	row["head"].(map[string]any)["sha"] = strings.Repeat("C", 64)
	row["base"].(map[string]any)["sha"] = strings.Repeat("D", 64)
	current, err := c.ReadWatchPR(t.Context(), inboxRepo, 17)
	if err != nil || current.Head.SHA != strings.Repeat("c", 64) || current.Base.SHA != strings.Repeat("d", 64) ||
		before.Head.SHA != strings.Repeat("a", 40) {
		t.Fatal("revision was cached or a prior snapshot changed")
	}
	origin["id"] = 22
	if pr, err := c.ReadWatchPR(t.Context(), inboxRepo, 17); pr != nil || !errors.Is(err, errResponse) {
		t.Fatal("old PR metadata survived a repository identity change")
	}
	origin["private"] = false
	if pr, err := c.ReadWatchPR(t.Context(), inboxRepo, 17); pr != nil || !errors.Is(err, errResponse) {
		t.Fatal("public repository accepted")
	}
	if !slices.Equal(f.paths, []string{watchRepoPath, watchPRPath, watchRepoPath, watchPRPath, watchRepoPath, watchPRPath, watchRepoPath}) {
		t.Fatal("expected fresh metadata before each PR read")
	}
}

func TestWatchReadRejectsAmbiguousOrUntrustedRevision(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"number":        func(m map[string]any) { m["number"] = 18 },
		"state":         func(m map[string]any) { m["state"] = "closed" },
		"missing state": func(m map[string]any) { delete(m, "state") },
		"draft":         func(m map[string]any) { m["draft"] = true },
		"missing draft": func(m map[string]any) { delete(m, "draft") },
		"null draft":    func(m map[string]any) { m["draft"] = nil },
		"string draft":  func(m map[string]any) { m["draft"] = "false" },
		"branch":        func(m map[string]any) { m["base"].(map[string]any)["ref"] = "../invalid" },
		"bidi":          func(m map[string]any) { m["base"].(map[string]any)["ref"] = "main\u202e" },
		"head":          func(m map[string]any) { m["head"].(map[string]any)["sha"] = strings.Repeat("0", 40) },
		"base":          func(m map[string]any) { m["base"].(map[string]any)["sha"] = "short" },
		"mixed lengths": func(m map[string]any) { m["base"].(map[string]any)["sha"] = strings.Repeat("d", 64) },
		"association":   func(m map[string]any) { m["author_association"] = "CONTRIBUTOR" },
		"unknown user":  func(m map[string]any) { m["user"] = nil },
		"bot":           func(m map[string]any) { m["user"].(map[string]any)["type"] = "Bot" },
		"login":         func(m map[string]any) { m["user"].(map[string]any)["login"] = "test[bot]" },
		"ghost":         func(m map[string]any) { m["user"].(map[string]any)["login"] = "GHOST" },
		"user id":       func(m map[string]any) { m["user"].(map[string]any)["id"] = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			row := watchRow(17)
			mutate(row)
			checkBadWatchRead(t, row)
		})
	}
	for _, side := range []string{"base", "head"} {
		for field, value := range map[string]any{"private": false, "visibility": "public", "fork": true,
			"archived": true, "disabled": true, "id": 22, "full_name": "team/other"} {
			t.Run(side+" "+field, func(t *testing.T) {
				row := watchRow(17)
				repo := row[side].(map[string]any)["repo"].(map[string]any)
				repo[field] = value
				checkBadWatchRead(t, row)
				repo[field] = nil
				checkBadWatchRead(t, row)
				if field == "private" || field == "fork" || field == "id" || field == "full_name" {
					delete(repo, field)
					checkBadWatchRead(t, row)
				}
			})
		}
	}
}

func checkBadWatchRead(t *testing.T, row any) {
	t.Helper()
	f := watchReadFixture{origin: watchMetadata(), pull: row}
	if pr, err := f.client(t).ReadWatchPR(t.Context(), inboxRepo, 17); pr != nil || !errors.Is(err, errResponse) {
		t.Fatal("ineligible PR returned metadata")
	}
}

func TestWatchReadRequiresCompleteSingleDocument(t *testing.T) {
	payload, err := json.Marshal(watchRow(17))
	if err != nil {
		t.Fatal(err)
	}
	raw := string(payload)
	for _, bad := range []string{
		"", "null", "[]", raw + "{}", raw + "\xff", raw[:len(raw)-1],
		strings.Replace(raw, `"draft":false`, `"draft":true,"draft":false`, 1),
		strings.Replace(raw, `"state":"open"`, `"STATE":"open"`, 1),
		strings.Replace(raw, `"private":true`, `"private":false,"pr\u0069vate":true`, 1),
		strings.Replace(raw, `"type":"User"`, `"type":"Bot","type":"User"`, 1),
	} {
		checkBadWatchRead(t, bad)
	}
	for _, status := range []int{201, 204, 206, 301, 302, 307, 308, 404} {
		f := watchReadFixture{origin: watchMetadata(), pull: raw, pullStatus: status}
		if pr, err := f.client(t).ReadWatchPR(t.Context(), inboxRepo, 17); pr != nil || err == nil || len(f.paths) != 2 {
			t.Fatalf("accepted or followed PR status %d", status)
		}
		f = watchReadFixture{origin: watchMetadata(), pull: raw, originStatus: status}
		if pr, err := f.client(t).ReadWatchPR(t.Context(), inboxRepo, 17); pr != nil || err == nil || len(f.paths) != 1 {
			t.Fatalf("accepted or followed origin status %d", status)
		}
	}
}

func TestWatchReadScopeAndCancellation(t *testing.T) {
	f := watchReadFixture{origin: watchMetadata(), pull: watchRow(17)}
	c := f.client(t)
	for _, n := range []int64{-1, 0, 1 << 31} {
		if _, err := c.ReadWatchPR(t.Context(), inboxRepo, int(n)); !errors.Is(err, errInput) {
			t.Fatal("out-of-range PR number")
		}
	}
	for _, grant := range []access{publish, fetch, discover, reaction, checks} {
		other := &Client{app: c.app, scope: scope{7, inboxRepo, grant}}
		if _, err := other.ReadWatchPR(t.Context(), inboxRepo, 17); !errors.Is(err, errScope) {
			t.Fatal("read without the scoped inbox grant")
		}
	}
	if _, err := c.ReadWatchPR(t.Context(), "other/project", 17); !errors.Is(err, errScope) || len(f.paths) != 0 {
		t.Fatal("queried another repository")
	}
	ctx, cancel := context.WithCancel(t.Context())
	f.cancel = cancel
	defer cancel()
	for range 2 {
		if pr, err := c.ReadWatchPR(ctx, inboxRepo, 17); pr != nil || !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled lookup returned a revision")
		}
	}
	if len(f.paths) != 2 {
		t.Fatal("lookup continued after cancellation")
	}
}
