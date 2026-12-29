package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDiscoverInstallations(t *testing.T) {
	var tokens atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			t.Error("request missing bearer token")
		}
		page := r.URL.Query().Get("page")
		if !strings.HasSuffix(r.URL.Path, "/access_tokens") && r.URL.Query().Get("per_page") != "100" {
			t.Error("incorrect pagination")
		}
		switch r.URL.Path {
		case "/app/installations":
			if strings.Count(auth, ".") != 2 {
				t.Error("installation list missing app JWT")
			}
			if page == "1" {
				items := make([]installation, 100)
				now := time.Now()
				for i := range items {
					items[i] = installation{ID: int64(i + 1), SuspendedAt: &now}
				}
				items[0] = installation{ID: 1, Account: User{Login: "team-a"}}
				items[1] = installation{ID: 2, TargetType: "Enterprise"}
				_ = json.NewEncoder(w).Encode(items)
			} else {
				fmt.Fprint(w, `[{"id":101,"account":{"login":"team-b"}}]`)
			}
		case "/app/installations/1/access_tokens", "/app/installations/101/access_tokens":
			tokens.Add(1)
			var in struct {
				Permissions  map[string]string
				Repositories []string
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Repositories != nil ||
				!maps.Equal(in.Permissions, map[string]string{"metadata": "read"}) {
				t.Error("discovery token must only request metadata")
			}
			issueFixture(w, "inventory-"+strings.Split(r.URL.Path, "/")[3], time.Now())
		case "/installation/repositories":
			if auth == "Bearer inventory-101" {
				fmt.Fprint(w, `{"total_count":1,"repositories":[{"id":325,"full_name":"team-b/project","default_branch":"main","archived":true}]}`)
				return
			}
			if auth != "Bearer inventory-1" {
				t.Error("inventory used wrong token")
			}
			if page == "1" {
				repos := make([]Repository, 100)
				for i := range repos {
					repos[i] = Repository{ID: int64(i + 1), FullName: fmt.Sprintf("team-a/repo-%03d", i), DefaultBranch: "main"}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"total_count": 101, "repositories": repos})
			} else {
				fmt.Fprint(w, `{"total_count":101,"repositories":[{"id":101,"full_name":"team-a/repo-100","default_branch":"trunk","private":true}]}`)
			}
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})
	repos, err := a.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if tokens.Load() != 2 || len(repos) != 102 || repos[100].Installation != 1 || !repos[100].Private ||
		repos[100].DefaultBranch != "trunk" || repos[101].Installation != 101 || !repos[101].Archived {
		t.Error("incomplete discovery, missed scope or wrong repository metadata")
	}
}

func TestInventoryRejectsPartialOrCrossOwnerResponses(t *testing.T) {
	const good = `{"id":2,"full_name":"org/repo","default_branch":"main"}`
	inputs := []string{
		`{"total_count":1,"repositories":[{"id":2,"full_name":"wrong/repo","default_branch":"main"}]}`,
		`{"total_count":2,"repositories":[` + good + "," + good + `]}`,
		`{"total_count":2,"repositories":[` + good + `]}`,
		`{"total_count":0,"repositories":null}`,
		`{"repositories":[]}`,
		`{"total_count":1,"repositories":[{"id":0,"full_name":"org/repo","default_branch":"main"}]}`,
	}
	var pos atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations":
			fmt.Fprint(w, `[{"id":9,"account":{"login":"org"}}]`)
		case "/app/installations/9/access_tokens":
			issueFixture(w, "inventory", time.Now())
		case "/installation/repositories":
			fmt.Fprint(w, inputs[pos.Add(1)-1])
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})
	for i := range inputs {
		if got, err := a.Discover(t.Context()); err == nil || got != nil {
			t.Errorf("accepted invalid inventory at index %d", i)
		}
	}
}

func TestRepositoryAndBranchIdentity(t *testing.T) {
	sha := strings.Repeat("a", 40)
	var mismatch atomic.Bool
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/8/access_tokens":
			issueFixture(w, "test", time.Now())
		case "/repos/org/repo":
			repo := "org/repo"
			if mismatch.Load() {
				repo = "org/moved"
			}
			_ = json.NewEncoder(w).Encode(Repository{ID: 9, FullName: repo, DefaultBranch: "releases/v1.1", Private: true})
		case "/repos/org/repo/branches/releases/v1.1":
			if !strings.HasSuffix(r.RequestURI, url.PathEscape("releases/v1.1")) {
				t.Error("branch was not escaped as a single component")
			}
			branch := "releases/v1.1"
			if mismatch.Load() {
				branch = "other"
			}
			fmt.Fprintf(w, `{"name":%q,"commit":{"sha":%q}}`, branch, sha)
		case "/repos/org/repo/pulls/8":
			n := 8
			if mismatch.Load() {
				n++
			}
			fmt.Fprintf(w, `{"number":%d,"state":"open","base":{"repo":{"full_name":"org/repo","id":9},"ref":"main","sha":%q},"head":{"sha":%q}}`, n, sha, sha)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})
	ctx := t.Context()
	c, err := a.ClientFor(ctx, 8, "org/repo")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := c.Repository(ctx, "org/repo")
	if err != nil || repo.ID != 9 || repo.Installation != 8 || !repo.Private {
		t.Fatalf("invalid repository identity: %v", err)
	}
	if got, err := c.BranchSHA(ctx, repo.FullName, repo.DefaultBranch); err != nil || got != sha {
		t.Errorf("branch verification: %v", err)
	}
	if got, err := c.PR(ctx, repo.FullName, 8); err != nil || got.Base.Repo.ID != 9 || got.Head.SHA != sha {
		t.Errorf("PR verification: %v", err)
	}
	mismatch.Store(true)
	if _, err := c.Repository(ctx, repo.FullName); !errors.Is(err, errResponse) {
		t.Error("wrong repository accepted")
	}
	if _, err := c.BranchSHA(ctx, repo.FullName, repo.DefaultBranch); !errors.Is(err, errResponse) {
		t.Error("wrong branch accepted")
	}
	if _, err := c.PR(ctx, repo.FullName, 8); !errors.Is(err, errResponse) {
		t.Error("wrong PR accepted")
	}
}

func TestCommentsAcrossPagesAndOwnership(t *testing.T) {
	var infoCalls atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/9/access_tokens":
			issueFixture(w, "test", time.Now())
		case "/app":
			infoCalls.Add(1)
			if strings.Count(r.Header.Get("Authorization"), ".") != 2 {
				t.Error("app identity requires an app JWT")
			}
			fmt.Fprint(w, `{"id":42,"slug":"this-app","html_url":"https://invalid.invalid/"}`)
		case "/repos/team/proj/issues/3/comments", "/repos/team/proj/pulls/3/comments", "/repos/team/proj/pulls/3/reviews":
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if page == 5 {
				fmt.Fprint(w, `[{"id":401,"user":{"type":"Bot","login":"this-app[bot]"},"body":"marker"}]`)
				return
			}
			items := make([]Comment, 100)
			for i := range items {
				items[i] = Comment{ID: int64(100*(page-1) + i + 1), User: User{Type: "Bot", Login: "another[bot]"}}
			}
			_ = json.NewEncoder(w).Encode(items)
		default:
			w.WriteHeader(400)
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	})
	ctx := t.Context()
	c, err := a.ClientFor(ctx, 9, "team/proj")
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []func(context.Context, string, int) ([]Comment, error){c.Comments, c.ReviewComments, c.ReviewBodies} {
		items, err := fn(ctx, "team/proj", 3)
		if err != nil || len(items) != 401 {
			t.Fatalf("got %d comments: %v", len(items), err)
		}
		for _, item := range items {
			own, err := c.OwnsComment(ctx, item)
			if err != nil || own != (item.ID == 401) {
				t.Fatal("unexpected app identity")
			}
		}
	}
	for _, test := range []struct {
		user User
		via  *AppInfo
		own  bool
	}{
		{User{Type: "Bot", Login: "this-app[bot]"}, &AppInfo{ID: 43}, false},
		{User{Type: "Bot", Login: "this-app[bot]"}, &AppInfo{ID: 42}, true},
		{User{Type: "User", Login: "this-app[bot]"}, &AppInfo{ID: 42}, false},
		{User{Type: "User", Login: "this-app[bot]"}, nil, false},
		{User{Type: "Bot", Login: "this-app"}, nil, false},
	} {
		if own, err := c.OwnsComment(ctx, Comment{User: test.user, Via: test.via}); err != nil || own != test.own {
			t.Error("spoofed bot identity")
		}
	}
	if n := infoCalls.Load(); n != 1 {
		t.Errorf("got %d login requests, want 1", n)
	}
}

func TestReferenceValidation(t *testing.T) {
	for _, bad := range []string{"", "one", "../repo", "org/..", "org/.", "org/path/repo", "bad/repo?x", "org/%2f", "org/👁", "org/a\nb", "org/hash#"} {
		if ValidRepo(bad) {
			t.Errorf("accepted repository %q", bad)
		}
	}
	for _, good := range []string{"org/.github", "one/two", "owner_emu/repo_1.2"} {
		if !ValidRepo(good) {
			t.Errorf("rejected repository %q", good)
		}
	}
	for _, bad := range []string{"", "HEAD", "@", ".muted", "ref/../hidden", "branch.lock", "heads/.lock", "refs/*", "bad?query", "x:y", "--help", "a\\b", "main/", "main\n", "x@{1}", "a//b"} {
		if validBranch(bad) {
			t.Errorf("accepted branch %q", bad)
		}
	}
	for _, bad := range []string{"abcdef1", strings.Repeat("0", 40), strings.Repeat("a", 41), strings.Repeat("g", 40)} {
		if validSHA(bad) {
			t.Errorf("accepted object ID %q", bad)
		}
	}
}

func TestPaginationRejectsUnboundedList(t *testing.T) {
	items, err := pages(t.Context(), func(ctx context.Context, page int) ([]int, error) {
		return make([]int, 100), nil
	})
	if items != nil || !errors.Is(err, errSize) {
		t.Error("truncated list returned as complete")
	}
}

func TestAuthenticatedIdentityFailsClosed(t *testing.T) {
	var lookups atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/access_tokens") {
			issueFixture(w, "valid", time.Now())
			return
		}
		switch lookups.Add(1) {
		case 1:
			fmt.Fprint(w, `{"id":111,"slug":"argus"}`)
		case 2:
			fmt.Fprint(w, `{"id":42,"slug":"invalid/name"}`)
		case 3:
			w.WriteHeader(403)
		default:
			fmt.Fprint(w, `{"id":42,"slug":"argus"}`)
		}
	})
	c, err := a.ClientFor(t.Context(), 8, "org/repo")
	if err != nil {
		t.Fatal(err)
	}
	candidate := Comment{User: User{Type: "Bot", Login: "argus[bot]"}}
	for range 3 {
		if own, err := c.OwnsComment(t.Context(), candidate); own || err == nil {
			t.Error("trusted a marker while authenticated identity was unavailable")
		}
	}
	if own, err := c.OwnsComment(t.Context(), candidate); !own || err != nil {
		t.Error("transient identity failure cached")
	}
}
