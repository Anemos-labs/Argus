package console

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

// The lookup is read-only and works even when this report posted no threads.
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
	decision := &review.CheckDecision{Mode: "all", Reason: github.CheckDiscussions}
	evidence := &review.ConcernEvidence{Required: 3, Different: 1, Opposite: 2, Kind: "policy"}
	job.result <- review.Outcome{Status: "completed", Head: job.job.Head, DiscussionGate: gate,
		GateConclusion: "action_required", CheckDecision: decision, Unresolved: 1,
		Unconfirmed: []review.ConcernLocation{{Path: "quota.py", Line: 2, Severity: "medium", Confirms: 1, Evidence: evidence}}}
	run := f.idle().Runs[0]
	disk, err := load(f.s.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	saved := disk.run(run.ID)
	if saved == nil || saved.CheckDecision == nil || *saved.CheckDecision != *decision ||
		len(saved.Unconfirmed) != 1 || saved.Unconfirmed[0].Evidence == nil || *saved.Unconfirmed[0].Evidence != *evidence {
		t.Fatal("lost check decision or agreement counts on reload")
	}
	path := "/api/runs/" + run.ID + "/discussions/check"
	empty := struct{}{}
	const origin = "http://localhost:3700"
	guest := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader("{}"))
	guest.Header.Set("Content-Type", "application/json")
	guest.Header.Set("Origin", origin)
	guest.Header.Set("X-Argus", "1")
	reply := httptest.NewRecorder()
	f.api.ServeHTTP(reply, guest)
	if reply.Code != http.StatusUnauthorized {
		t.Fatal("expected a signed-in administrator")
	}
	f.call(path, map[string]int{"number": 4}, 400)
	f.call(path+"?number=4", empty, 400)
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
	update := func(state string) {
		f.s.mu.Lock()
		f.s.db.run(run.ID).Status = state
		f.s.mu.Unlock()
	}
	update("partial")
	if got := f.call(path, empty, 200); strings.TrimSpace(string(got)) != want {
		t.Fatal("missing partial review checklist")
	}
	update("failed")
	f.call(path, empty, 409)
	update("completed")
	graph(88, false)
	f.call(path, empty, 502)
	original := f.state().Runs[0]
	if original.CheckDecision == nil || *original.CheckDecision != *decision || original.GateConclusion != "action_required" || original.DiscussionGate == nil || *original.DiscussionGate != *gate || original.GitHubReport != nil {
		t.Fatal("a fresh read replaced historical evidence")
	}
	graph(71, true)
	f.call(path, empty, 409)
	f.call(path, empty, 409)
}
