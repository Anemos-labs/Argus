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
	maintenanceRepoPath = "/repos/team/project"
	maintenanceSHA      = "abcdef0123456789abcdef0123456789abcdef01"
)

type maintenanceFixture struct {
	repo, branch             any
	repoStatus, branchStatus int
	requests                 []string
	cancel                   context.CancelFunc
}

func maintenanceExample(branch string) *maintenanceFixture {
	meta := watchMetadata()
	meta["default_branch"] = branch
	return &maintenanceFixture{repo: meta, branch: map[string]any{
		"name": branch, "commit": map[string]any{"sha": maintenanceSHA, "message": "synthetic-raw"},
	}}
}

// Simulate a cached, single-repository contents grant. The fake transport
// answers in memory and never signs credentials or opens a socket.
func (f *maintenanceFixture) client(t *testing.T) *Client {
	t.Helper()
	rt := watchTransport(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 20*time.Second || req.Method != http.MethodGet ||
			req.URL.Host != "example.invalid" || req.URL.RawQuery != "" || req.URL.Fragment != "" ||
			req.Header.Get("Authorization") != "Bearer synthetic-fetch" {
			t.Fatal("unexpected metadata operation or grant")
		}
		path := req.URL.EscapedPath()
		f.requests = append(f.requests, path)
		body, status := f.repo, f.repoStatus
		switch {
		case path == maintenanceRepoPath:
		case strings.HasPrefix(path, maintenanceRepoPath+"/branches/"):
			body, status = f.branch, f.branchStatus
			if f.cancel != nil {
				f.cancel()
			}
		default:
			t.Fatal("unexpected metadata route")
		}
		if status == 0 {
			status = http.StatusOK
		}
		raw, literal := body.(string)
		if !literal {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal("bad synthetic metadata")
			}
			raw = string(data)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw)),
			Header: http.Header{"Location": {"https://other.invalid/moved"}}}, nil
	})
	s := scope{7, inboxRepo, fetch}
	app := &App{API: "https://example.invalid", HTTP: &http.Client{Transport: rt}, now: time.Now,
		tokens: map[scope]token{s: {value: "synthetic-fetch", expires: time.Now().Add(time.Hour)}}}
	c, err := app.ReadOnlyClientFor(t.Context(), 7, inboxRepo)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMaintenanceHeadFreshExactReads(t *testing.T) {
	const branch = "release/feature#5"
	const branchPath = maintenanceRepoPath + "/branches/release%2Ffeature%235"
	f := maintenanceExample(branch)
	c := f.client(t)
	for _, want := range []string{maintenanceSHA, strings.Repeat("d", 40)} {
		f.branch.(map[string]any)["commit"].(map[string]any)["sha"] = want
		got, err := c.MaintenanceHead(t.Context(), inboxRepo, 11, branch)
		if err != nil || got != want {
			t.Fatal("did not return the fresh default branch revision")
		}
	}
	f.repo.(map[string]any)["default_branch"] = "main"
	if got, err := c.MaintenanceHead(t.Context(), inboxRepo, 11, branch); got != "" || !errors.Is(err, errResponse) {
		t.Fatal("stale default branch was reused")
	}
	if !slices.Equal(f.requests, []string{maintenanceRepoPath, branchPath, maintenanceRepoPath, branchPath, maintenanceRepoPath}) {
		t.Fatal("unexpected request order, count or escaping")
	}
}

func TestMaintenanceHeadRequiresFetchGrant(t *testing.T) {
	f := maintenanceExample("main")
	c := f.client(t)
	for _, grant := range []access{publish, inbox, discover, reaction, checks} {
		other := &Client{app: c.app, scope: scope{7, inboxRepo, grant}}
		if got, err := other.MaintenanceHead(t.Context(), inboxRepo, 11, "main"); got != "" || !errors.Is(err, errScope) {
			t.Fatal("accepted a client outside the fetch-only scope")
		}
	}
	if _, err := c.MaintenanceHead(t.Context(), "other/project", 11, "main"); !errors.Is(err, errScope) {
		t.Fatal("crossed the repository boundary")
	}
	for _, id := range []int64{0, -1} {
		if _, err := c.MaintenanceHead(t.Context(), inboxRepo, id, "main"); !errors.Is(err, errInput) {
			t.Fatal("accepted an unbound repository")
		}
	}
	for _, branch := range []string{"", "HEAD", "bad..name", "../other", "main:branch", "--flag", "ref.lock",
		"main\u202e", "main\u00a0", "main\xff", "main\n", strings.Repeat("x", 1025)} {
		if _, err := c.MaintenanceHead(t.Context(), inboxRepo, 11, branch); !errors.Is(err, errInput) {
			t.Fatal("invalid branch accepted")
		}
	}
	if len(f.requests) != 0 {
		t.Fatal("invalid input made a metadata request")
	}
}

func TestMaintenanceHeadRejectsChangedOriginBeforeBranch(t *testing.T) {
	for key, value := range map[string]any{"id": 12, "full_name": "other/project", "private": false, "visibility": "internal",
		"default_branch": "Main", "fork": true, "disabled": true, "archived": true} {
		t.Run(key, func(t *testing.T) {
			for _, v := range []any{value, nil} {
				f := maintenanceExample("main")
				f.repo.(map[string]any)[key] = v
				f.expectInvalid(t, 1)
			}
			if key == "private" || key == "fork" || key == "id" || key == "full_name" || key == "default_branch" {
				f := maintenanceExample("main")
				delete(f.repo.(map[string]any), key)
				f.expectInvalid(t, 1)
			}
		})
	}
	data, err := json.Marshal(watchMetadata())
	if err != nil {
		t.Fatal(err)
	}
	f := maintenanceExample("main")
	f.repo = strings.Replace(string(data), `"private":true`, `"private":false,"pr\u0069vate":true`, 1)
	f.expectInvalid(t, 1)
}

func (f *maintenanceFixture) expectInvalid(t *testing.T, count int) {
	t.Helper()
	got, err := f.client(t).MaintenanceHead(t.Context(), inboxRepo, 11, "main")
	if err == nil || got != "" || len(f.requests) != count || strings.Contains(err.Error(), "synthetic-raw") {
		t.Fatal("accepted ambiguous metadata, exposed provider data or made extra requests")
	}
}

func TestMaintenanceHeadStrictBranchResponse(t *testing.T) {
	for _, sha := range []any{nil, 0, "", "1234567", strings.Repeat("a", 39), strings.Repeat("a", 41),
		strings.Repeat("a", 64), strings.Repeat("0", 40), strings.Repeat("g", 40), strings.ToUpper(maintenanceSHA)} {
		f := maintenanceExample("main")
		f.branch.(map[string]any)["commit"].(map[string]any)["sha"] = sha
		f.expectInvalid(t, 2)
	}
	data, err := json.Marshal(maintenanceExample("main").branch)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	for _, body := range []string{
		"", "null", "{}", "[]", raw + "{}", raw + "\xff", raw[:len(raw)-1], `{"name":"main","commit":null}`,
		strings.Replace(raw, `"name":"main"`, `"name":"Main"`, 1),
		strings.Replace(raw, `"name":"main"`, `"name":"other","name":"main"`, 1),
		strings.Replace(raw, `"sha":`, `"sha":"other","sh\u0061":`, 1),
		strings.Replace(raw, `"sha":`, `"SHA":`, 1),
		strings.Replace(raw, `"commit":`, `"commit":{},"commit":`, 1),
	} {
		f := maintenanceExample("main")
		f.branch = body
		f.expectInvalid(t, 2)
	}
}

func TestMaintenanceHeadRejectsRedirectsAndPartialData(t *testing.T) {
	for _, status := range []int{201, 204, 206, 301, 302, 303, 307, 308, 404} {
		f := maintenanceExample("main")
		f.repoStatus = status
		f.expectInvalid(t, 1)
		f = maintenanceExample("main")
		f.branchStatus = status
		f.expectInvalid(t, 2)
	}
}

func TestMaintenanceHeadCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := maintenanceExample("main")
	f.cancel = cancel
	c := f.client(t)
	for range 2 {
		if got, err := c.MaintenanceHead(ctx, inboxRepo, 11, "main"); got != "" || !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled metadata read succeeded")
		}
	}
	if len(f.requests) != 2 {
		t.Fatal("continued after cancellation")
	}
}
