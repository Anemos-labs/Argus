package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOptionalChecksAndReactionsUseSeparateTokens(t *testing.T) {
	sha := strings.Repeat("a", 40)
	var tokens, starts, finishes, reactions atomic.Int32
	conclusions := []string{"success", "failure", "cancelled", "neutral", "action_required"}
	reasons := []CheckReason{CheckPassed, CheckFinding, CheckCanceled, CheckIncomplete, CheckDiscussions}
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/app/installations/11/access_tokens":
			var in struct {
				Permissions  map[string]string
				Repositories []string
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !slices.Equal(in.Repositories, []string{"project"}) {
				t.Error("expected a single selected repo")
			}
			want := []string{"pull_requests", "checks", "issues"}[tokens.Add(1)-1]
			if !maps.Equal(in.Permissions, map[string]string{"metadata": "read", want: "write"}) {
				t.Errorf("unexpected grant, expected only %s write", want)
			}
			issueFixture(w, want, time.Now())
		case "/repos/org/project/issues/comments/7/reactions":
			reactions.Add(1)
			if auth != "Bearer issues" || r.Method != http.MethodPost {
				t.Error("invalid reaction grant or method")
			}
		case "/repos/org/project/check-runs":
			starts.Add(1)
			var body struct {
				Name, Status string
				Head         string `json:"head_sha"`
				Reference    string `json:"external_id"`
				Output       checkOutput
			}
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			if r.Method != http.MethodPost || auth != "Bearer checks" || d.Decode(&body) != nil ||
				!strings.HasPrefix(body.Reference, "argus-") || body.Name != CheckName || body.Head != sha || body.Status != "in_progress" || body.Output != checkStages["fetch"] {
				t.Error("incorrect check creation")
			}
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"id":314,"name":"Argus / review","head_sha":%q,"app":{"id":42}}`, sha)
		case "/repos/org/project/check-runs/314":
			index := finishes.Add(1) - 1
			var body struct {
				Status     string
				Conclusion string
				Output     map[string]string
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if r.Method != http.MethodPatch || auth != "Bearer checks" || decoder.Decode(&body) != nil ||
				body.Status != "completed" || body.Conclusion != conclusions[index] || len(body.Output) != 2 ||
				body.Output["title"] == "" || body.Output["summary"] == "" {
				t.Error("incorrect check completion")
			}
			if index == 0 && body.Output["summary"] != "0 blocking findings." {
				t.Error("safe, generic summary lost")
			}
			if index > 0 && body.Output["summary"] != body.Output["title"]+"." {
				t.Error("unsafe or excessive summary posted")
			}
		default:
			w.WriteHeader(400)
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	ctx := t.Context()
	const repo = "org/project"
	c, err := a.ClientFor(ctx, 11, repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.StartCheck(ctx, repo, sha); !errors.Is(err, errScope) {
		t.Error("publishing client could start a check")
	}
	if err := (&CheckRun{client: c, repo: repo, id: 1}).Finish(ctx, CheckPassed, "ok"); !errors.Is(err, errScope) {
		t.Error("publishing client could finish a check")
	}
	if tokens.Load() != 1 {
		t.Error("implicit check grant requested before opt-in")
	}
	check, err := a.ChecksClientFor(ctx, 11, repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := check.FetchToken(ctx); !errors.Is(err, errScope) {
		t.Error("checks client got checkout rights")
	}
	if _, err := check.Comment(ctx, repo, 8, "review"); !errors.Is(err, errScope) {
		t.Error("checks client got publishing rights")
	}
	if _, err := check.StartCheck(ctx, "other/project", sha); !errors.Is(err, errScope) {
		t.Error("cross-repository check permitted")
	}
	if _, err := check.StartCheck(ctx, repo, "short"); !errors.Is(err, errInput) {
		t.Error("check allowed abbreviated SHA")
	}
	if err := (&CheckRun{client: check, repo: repo, id: 1}).Finish(ctx, "unknown", "ok"); !errors.Is(err, errInput) {
		t.Error("unsupported conclusion accepted")
	}
	if err := (&CheckRun{client: check, repo: repo}).Finish(ctx, CheckPassed, "ok"); !errors.Is(err, errInput) {
		t.Error("zero ID accepted")
	}
	for i, summary := range []string{"0 blocking findings.", "![image](https://example.invalid/)", strings.Repeat("a ", 200), "@team\nsecond line", "bad#value"} {
		run, err := check.StartCheck(ctx, repo, sha)
		if err != nil || run == nil || run.id != 314 {
			t.Fatalf("start check: %v", err)
		}
		if err := run.Finish(ctx, reasons[i], summary); err != nil {
			t.Fatalf("finish check: %v", err)
		}
	}
	if err := c.React(ctx, repo, 7, "eyes"); err != nil {
		t.Fatal(err)
	}
	if err := c.React(ctx, repo, 7, "rocket"); err != nil {
		t.Fatal(err)
	}
	if starts.Load() != 5 || finishes.Load() != 5 || reactions.Load() != 2 || tokens.Load() != 3 {
		t.Error("unexpected write or token request count")
	}
}

func TestStartCheckRejectsWrongIdentity(t *testing.T) {
	responses := []string{
		`{"id":0}`,
		`{"id":1,"name":"unrelated"}`,
		`{"id":2,"head_sha":"wrong"}`,
		`{"id":3,"app":{"id":33}}`,
		`{"id":3,"external_id":"other"}`,
		`{"id":3,"status":"completed"}`,
	}
	var posts atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/access_tokens") {
			issueFixture(w, "valid", time.Now())
			return
		}
		fmt.Fprint(w, responses[posts.Add(1)-1])
	})
	c, err := a.ChecksClientFor(t.Context(), 7, "org/repo")
	if err != nil {
		t.Fatal(err)
	}
	for range responses {
		if run, err := c.StartCheck(t.Context(), "org/repo", strings.Repeat("b", 40)); !errors.Is(err, errResponse) || run != nil {
			t.Error("mismatched check response accepted")
		}
	}
}

func TestAppSetupDiagnostics(t *testing.T) {
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":42,"slug":"reviewer","permissions":{"pull_requests":"read"},"events":["issue_comment"]}`)
	})
	info, err := a.Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.MissingPermissions(), []string{"contents:read", "pull_requests:write"}) ||
		!slices.Equal(info.MissingEvents(), []string{"pull_request"}) {
		t.Error("missing requirements did not match actual app grants")
	}
	info.Permissions = map[string]string{"contents": "read", "pull_requests": "write"}
	info.Events = append(info.Events, "pull_request")
	if len(info.MissingPermissions()) != 0 || len(info.MissingEvents()) != 0 {
		t.Error("optional permissions treated as prerequisites")
	}
}

// Only fixed display text may leave the service between start and finish.
// In particular an update may never write a status, conclusion or comment.
func TestProgressUpdatesOnlyExistingCheckOutput(t *testing.T) {
	const repo = "org/project"
	var mu sync.Mutex
	var titles []string
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /app/installations/11/access_tokens":
			issueFixture(w, "checks", time.Now())
		case "PATCH /repos/org/project/check-runs/314":
			var body struct{ Output checkOutput }
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			if d.Decode(&body) != nil || body.Output.Title == "" || body.Output.Summary == "" || r.Header.Get("Authorization") != "Bearer checks" {
				t.Error("invalid progress update")
			}
			mu.Lock()
			titles = append(titles, body.Output.Title)
			mu.Unlock()
		default:
			t.Error("unexpected request")
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	ctx := t.Context()
	c, err := a.ChecksClientFor(ctx, 11, repo)
	if err != nil {
		t.Fatal(err)
	}
	ordinary := Client{app: a, scope: scope{11, repo, publish}}
	if !errors.Is((&CheckRun{client: &ordinary, repo: repo, id: 314}).Update(ctx, "review"), errScope) ||
		!errors.Is((&CheckRun{client: c, repo: "org/other", id: 314}).Update(ctx, "review"), errScope) ||
		!errors.Is((&CheckRun{client: c, repo: repo, id: -1}).Update(ctx, "review"), errInput) {
		t.Error("invalid check update permitted")
	}
	run := &CheckRun{client: c, repo: repo, id: 314}
	for _, stage := range []string{"unknown", "review\nprivate.go", "publish", "finalize", "success", ""} {
		if !errors.Is(run.Update(ctx, stage), errInput) {
			t.Error("accepted unknown stage")
		}
	}
	for _, stage := range []string{"map", "inventory", "search", "review", "synthesis"} {
		if err := run.Update(ctx, stage); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(titles, []string{"Mapping dependencies", "Checking the change list", "Selecting related code", "Reviewing changes", "Checking reviewer responses"}) {
		t.Fatalf("unrecognized progress titles %v", titles)
	}
}
