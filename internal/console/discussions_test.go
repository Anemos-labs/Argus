package console

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

func TestDiscussionChecklistReadOnly(t *testing.T) {
	t.Parallel()
	f := newGitHubConsole(t)
	f.s.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/repos/Atlas/Beacon/pulls/4/comments" {
			fmt.Fprint(w, `[{"id":71,"body":"omitted root","user":{"type":"Bot","login":"argus-test[bot]"},"performed_via_github_app":{"id":37}}]`)
			return
		}
		f.remote.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	f.cfg.API = server.URL
	f.open()
	f.register(71, "Atlas/Beacon", 200)
	f.manual(atlasAPI, 4)
	job := f.next()
	gate := &review.DiscussionGate{DiscussionStatus: github.DiscussionStatus{Total: 1, Open: 1, MissingReasons: 1}}
	job.result <- review.Outcome{Status: "completed", Head: job.job.Head, DiscussionGate: gate, GateConclusion: "action_required"}
	run := f.idle().Runs[0]
	path := "/api/runs/" + run.ID + "/discussions/check"
	empty := struct{}{}
	cookie := f.cookie
	f.cookie = nil
	f.call(path, empty, 401)
	f.cookie = cookie
	f.call(path, map[string]int{"number": 4}, 400)
	f.call("/api/runs/unknown/discussions/check", empty, 409)
	graph := func(id int, change bool) {
		f.remote.mu.Lock()
		defer f.remote.mu.Unlock()
		f.remote.discussionGraph = func(w http.ResponseWriter, r *http.Request) {
			if change {
				f.s.mu.Lock()
				f.s.db.project(run.ProjectID).Enabled = false
				f.s.mu.Unlock()
			}
			fmt.Fprintf(w, `{"data":{"repository":{"id":"R_demo","nameWithOwner":"Atlas/Beacon","pullRequest":{"id":"PR_4","number":4,"reviewThreads":{"totalCount":1,"pageInfo":{"hasNextPage":false,"endCursor":"end"},"nodes":[{"id":"PRRT_1","isResolved":true,"isOutdated":true,"comments":{"totalCount":1,"nodes":[{"fullDatabaseId":"%d","replyTo":null}]}}]}}}}}`, id)
		}
	}
	graph(71, false)
	const want = `{"total":1,"open":0,"missingReasons":1,"pending":[{"root":"71","open":false,"missingReason":true,"outdated":true}]}`
	if got := f.call(path, empty, 200); strings.TrimSpace(string(got)) != want {
		t.Fatalf("unexpected checklist %s", got)
	}
	graph(88, false)
	f.call(path, empty, 502)
	original := f.state().Runs[0]
	if original.GateConclusion != "action_required" || original.DiscussionGate == nil || *original.DiscussionGate != *gate || original.GitHubReport != nil {
		t.Fatal("a fresh read replaced historical evidence")
	}
	graph(71, true)
	f.call(path, empty, 409)
	f.call(path, empty, 409)
}

func TestSavedDiscussionsPreviewAndSync(t *testing.T) {
	f, path := reportFixture(t)
	cfg := f.state().project(t, "71-702").Policy
	cfg.GitHubReports = true
	f.call(libraryAPI+"settings", cfg, 200)
	if v := f.preview(libraryAPI, 4); !v.GitHubThreads || !v.GitHubReports || !v.Restricted {
		t.Fatal("missing publication notice")
	}
	var v reportPreview
	if json.Unmarshal(f.call(path+"/preview", map[string]string{"mode": "threads"}, 200), &v) != nil || len(v.Threads) != 1 || v.Threads[0].Index != 0 || v.Threads[0].Line != 52 || v.ReviewBody == "" || v.Mode != "threads" {
		t.Fatal("missing review preview")
	}
	roots := []github.Comment{}
	summaries := []github.Comment{}
	author := github.User{Login: "argus-test[bot]", Type: "Bot"}
	f.remote.mu.Lock()
	f.remote.report = func(w http.ResponseWriter, r *http.Request) {
		reply := func(x any) { _ = json.NewEncoder(w).Encode(x) }
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/Atlas/Library/issues/4/comments":
			reply(summaries)
		case "GET /repos/Atlas/Library/pulls/4/comments":
			reply(roots)
		case "POST /repos/Atlas/Library/pulls/4/reviews":
			var rv github.Review
			if len(roots) > 0 || json.NewDecoder(r.Body).Decode(&rv) != nil || rv.Event != "COMMENT" || rv.Body != v.ReviewBody || len(rv.Comments) != 1 ||
				rv.CommitID != v.Head || rv.Comments[0].Body != v.Threads[0].Body || rv.Comments[0].Line != 52 {
				t.Error("unapproved review write")
				w.WriteHeader(400)
				return
			}
			roots = append(roots, github.Comment{ID: 4294967299, Body: rv.Comments[0].Body, OriginalLine: 52, Side: "RIGHT", Path: "src/index.go", OriginalCommitID: rv.CommitID, User: author})
			reply(map[string]int{"id": 900})
		case "POST /repos/Atlas/Library/issues/4/comments", "PATCH /repos/Atlas/Library/issues/comments/88":
			var sent github.Comment
			if json.NewDecoder(r.Body).Decode(&sent) != nil {
				t.Error("invalid summary")
				w.WriteHeader(400)
				return
			}
			if r.Method == "POST" && !strings.Contains(sent.Body, "#discussion_r4294967299") {
				t.Error("missing direct discussion link")
			}
			sent.ID, sent.User = 88, author
			summaries = []github.Comment{sent}
			reply(sent)
		default:
			t.Error("unexpected write")
			w.WriteHeader(404)
		}
	}
	f.remote.mu.Unlock()
	f.call(path, map[string]string{"mode": "threads", "permit": v.Permit}, 200)
	r := f.state().Runs[0]
	if r.GitHubReport == nil || len(r.GitHubReport.Threads) != 1 || r.GitHubReport.Threads[0].URL != "https://github.com/Atlas/Library/pull/4#discussion_r4294967299" || r.GitHubReport.SyncedAt != nil {
		t.Fatal("invalid receipt")
	}
	f.call(path+"/sync", map[string]int{"index": 0}, 400)
	cookie := f.cookie
	f.cookie = nil
	f.call(path+"/sync", struct{}{}, 401)
	f.cookie = cookie
	syncState := func(resolved, outdated bool, comments int, root string, status int) *review.GitHubReport {
		t.Helper()
		f.remote.mu.Lock()
		f.remote.discussionGraph = func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"data":{"repository":{"id":"R_demo","nameWithOwner":"Atlas/Library","pullRequest":{"id":"PR_4","number":4,"reviewThreads":{"totalCount":1,"pageInfo":{"hasNextPage":false,"endCursor":"end"},"nodes":[{"id":"PRRT_1","isResolved":%t,"isOutdated":%t,"comments":{"totalCount":%d,"nodes":[{"fullDatabaseId":"%s","replyTo":null}]}}]}}}}}`, resolved, outdated, comments, root)
		}
		f.remote.mu.Unlock()
		f.call(path+"/sync", struct{}{}, status)
		got := f.state().Runs[0]
		if got.Status != "partial" || got.GateConclusion != "action_required" || got.GitHubReport.SyncedAt == nil || len(got.GitHubReport.Threads) != 1 {
			t.Fatal("state or check corrupted")
		}
		return got.GitHubReport
	}
	const root = "4294967299"
	first := syncState(true, false, 3, root, 200)
	if !first.Threads[0].Resolved || first.Threads[0].Outdated || first.Threads[0].Replies != 2 {
		t.Fatal("resolution did not sync")
	}
	var repeat reportPreview
	if json.Unmarshal(f.call(path+"/preview", map[string]string{"mode": "threads"}, 200), &repeat) != nil {
		t.Fatal("missing repeat preview")
	}
	var delivered review.GitHubReport
	if json.Unmarshal(f.call(path, map[string]string{"mode": "threads", "permit": repeat.Permit}, 200), &delivered) != nil {
		t.Fatal("missing repeat receipt")
	}
	for _, got := range []*review.GitHubReport{&delivered, f.state().Runs[0].GitHubReport} {
		if got == nil || got.SyncedAt == nil || !got.SyncedAt.Equal(*first.SyncedAt) || !slices.Equal(got.Threads, first.Threads) {
			t.Fatal("republishing the same links changed the last sync")
		}
	}
	failed := syncState(false, false, 1, "22", 502)
	if !failed.SyncedAt.Equal(*first.SyncedAt) || failed.Threads[0] != first.Threads[0] {
		t.Fatal("missing thread erased last known state")
	}
	reopened := syncState(false, true, 4, root, 200)
	if reopened.Threads[0].Resolved || !reopened.Threads[0].Outdated || reopened.Threads[0].Replies != 3 {
		t.Fatal("reopened outdated thread was treated as closed")
	}
	var summary reportPreview
	if json.Unmarshal(f.call(path+"/preview", map[string]string{"mode": "summary"}, 200), &summary) != nil {
		t.Fatal("bad summary preview")
	}
	f.call(path, map[string]string{"mode": "summary", "permit": summary.Permit}, 200)
	db, err := load(f.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	saved := db.Runs[0].GitHubReport
	if saved.Mode != "summary" || len(saved.Threads) != 1 || saved.Threads[0] != reopened.Threads[0] || !saved.SyncedAt.Equal(*reopened.SyncedAt) {
		t.Fatal("counts-only edit lost discussions")
	}
}

func TestReuseDiscussionSyncRequiresIdenticalLinks(t *testing.T) {
	stamp := time.Unix(1700000000, 0).UTC()
	a := review.GitHubThread{Index: 4, URL: "https://github.com/Atlas/Library/pull/4#discussion_r11"}
	b := review.GitHubThread{Index: 0, URL: "https://github.com/Atlas/Library/pull/4#discussion_r22"}
	prior := &review.GitHubReport{SyncedAt: &stamp, Threads: []review.GitHubThread{a, b}}
	prior.Threads[0].Resolved = true
	prior.Threads[1].Outdated, prior.Threads[1].Replies = true, 3

	next := &review.GitHubReport{Threads: []review.GitHubThread{b, a}}
	reuseDiscussionSync(next, prior)
	if next.SyncedAt == nil || !next.SyncedAt.Equal(stamp) || next.SyncedAt == prior.SyncedAt ||
		next.Threads[0] != prior.Threads[1] || next.Threads[1] != prior.Threads[0] {
		t.Fatal("reordered links lost their original status or timestamp")
	}

	for _, links := range [][]review.GitHubThread{
		{a}, {a, a}, {a, {Index: b.Index, URL: b.URL + "3"}},
		{{Index: b.Index, URL: a.URL}, {Index: a.Index, URL: b.URL}},
	} {
		receipt := &review.GitHubReport{Threads: slices.Clone(links)}
		reuseDiscussionSync(receipt, prior)
		if receipt.SyncedAt != nil || !slices.Equal(receipt.Threads, links) {
			t.Fatal("changed discussions inherited part or all of an old snapshot")
		}
	}
}
