package console

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

type statusConsole struct {
	*githubConsole
	edit      func(*github.PullState)
	batches   int
	failBatch int
}

func newStatusConsole(t *testing.T) *statusConsole {
	t.Helper()
	f := &statusConsole{githubConsole: newGitHubConsole(t)}
	field := regexp.MustCompile(`pr([0-9]+):pullRequest\(number:([0-9]+)\)`)
	f.remote.discussionGraph = func(w http.ResponseWriter, r *http.Request) {
		f.batches++
		var in struct {
			Query     string
			Variables map[string]string
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Variables["owner"] != "Atlas" || in.Variables["name"] != "Beacon" ||
			!strings.HasPrefix(in.Query, "query ArgusPullStates(") || strings.Contains(in.Query, "body") || strings.Contains(in.Query, "author") {
			t.Error("unexpected status query")
			w.WriteHeader(400)
			return
		}
		if f.failBatch == f.batches {
			w.WriteHeader(502)
			return
		}
		fields := map[string]any{"databaseId": 701, "nameWithOwner": "Atlas/Beacon", "isPrivate": true, "isDisabled": false, "isArchived": false}
		matches := field.FindAllStringSubmatch(in.Query, -1)
		if len(matches) == 0 || len(matches) > github.PullStateBatch || strings.Count(in.Query, " title}") != len(matches) {
			t.Error("invalid status batch size", len(matches))
		}
		for _, parts := range matches {
			n, err := strconv.Atoi(parts[2])
			if err != nil || parts[1] != parts[2] {
				t.Error("wrong PR number")
			}
			row := github.PullState{Number: n, State: "OPEN", Base: strings.Repeat("c", 40), Head: strings.Repeat("d", 40), BaseRef: "main"}
			if f.edit != nil {
				f.edit(&row)
			}
			fields["pr"+parts[1]] = row
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repository": fields}})
	}
	return f
}

const atlasPullStatus = atlasAPI + "pull-status"

func statusReview(id string, n int) Run {
	stamp := time.Unix(1700000000, 0).UTC()
	return Run{ID: id, ProjectID: "71-701", Repo: "Atlas/Beacon", Number: n, CreatedAt: stamp, FinishedAt: &stamp,
		Outcome: review.Outcome{Status: "completed", Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), BaseRef: "old"}}
}

func fetchStatus(t *testing.T, f *statusConsole) []pullStatusRow {
	t.Helper()
	raw := f.call(atlasPullStatus, nil, 200)
	var got pullStatusResponse
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&got) != nil || got.Pulls == nil || bytes.Contains(raw, []byte("private-fixture-")) {
		t.Fatal("invalid status rows or unintended GitHub payload")
	}
	return got.Pulls
}

func TestPullStatusScopeAndHistoryBound(t *testing.T) {
	f := newStatusConsole(t)
	f.call(atlasPullStatus, nil, 404)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	cookie := f.cookie
	f.cookie = nil
	f.call(atlasPullStatus, nil, 401)
	f.cookie = cookie
	w := httptest.NewRecorder()
	f.s.Webhook().ServeHTTP(w, httptest.NewRequest("GET", atlasPullStatus, nil))
	if w.Code != 404 {
		t.Fatal("pull status exposed on webhook listener")
	}
	f.call(atlasPullStatus+"?number=4", nil, 400)
	if got := fetchStatus(t, f); len(got) != 0 {
		t.Fatal("read a PR without retained review history")
	}
	f.remote.mu.Lock()
	for _, g := range f.remote.grants {
		if g.inbox {
			t.Error("empty status request contacted the GitHub inbox")
		}
	}
	f.remote.mu.Unlock()

	runs := []Run{statusReview("map", 0), statusReview("other", 72), statusReview("renamed", 73), statusReview("active", 1)}
	runs[1].ProjectID, runs[1].Repo = "72-801", "Hera/Beacon"
	runs[2].Repo = "Atlas/Other"
	runs[3].FinishedAt, runs[3].Status = nil, "running"
	for n := 1; n <= maxHistory; n++ {
		runs = append(runs, statusReview(fmt.Sprintf("run-%d", n), n))
	}
	f.s.mu.Lock()
	f.s.db.Runs = runs
	f.s.mu.Unlock()
	counts := map[int]int{}
	f.remote.mu.Lock()
	f.edit = func(pr *github.PullState) {
		counts[pr.Number]++
		pr.Title = fmt.Sprintf("Fix\tPR label %d", pr.Number)
	}
	f.remote.mu.Unlock()
	for range 2 {
		got := fetchStatus(t, f)
		if len(got) != maxHistory {
			t.Fatalf("got %d statuses after filling the retained history", len(got))
		}
		for i, row := range got {
			if row.Number != i+1 || row.State != "open" || row.Head != strings.Repeat("d", 40) ||
				row.Base != strings.Repeat("c", 40) || row.BaseRef != "main" || row.Title != fmt.Sprintf("Fix PR label %d", i+1) {
				t.Fatal("PR order or current revision was lost")
			}
		}
	}
	if bytes.Contains(f.call("/api/state", nil, 200), []byte("Fix PR label")) {
		t.Error("live PR titles appeared in the saved review data")
	}
	f.remote.mu.Lock()
	defer f.remote.mu.Unlock()
	if len(counts) != maxHistory || f.batches != 8 {
		t.Fatal("unretained or out-of-scope PR request")
	}
	for n := 1; n <= maxHistory; n++ {
		if counts[n] != 1 {
			t.Fatal("repeated PR read inside the status TTL")
		}
	}
}

func TestPullStatusMissingMetadataAndConsent(t *testing.T) {
	f := newStatusConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.s.mu.Lock()
	for n := 1; n <= 10; n++ {
		f.s.db.Runs = append(f.s.db.Runs, statusReview(fmt.Sprint(n), n))
	}
	f.s.mu.Unlock()
	var reads atomic.Int32
	f.remote.mu.Lock()
	f.edit = func(pr *github.PullState) {
		reads.Add(1)
		switch pr.Number {
		case 2:
			pr.State = "MERGED"
		case 3:
			pr.State = "CLOSED"
		case 4:
			pr.State = ""
		case 5:
			pr.State = "UNKNOWN"
		case 6:
			pr.Number++
		case 7:
			pr.Head = "invalid"
		case 8:
			pr.BaseRef = "bad..ref"
		case 9:
			pr.Base = strings.Repeat("e", 64)
		case 10:
			pr.State = "OPEN"
		}
	}
	f.remote.mu.Unlock()
	for range 2 {
		got := fetchStatus(t, f)
		if len(got) != 4 || got[0].Number != 1 || got[0].State != "open" || got[1].Number != 2 || got[1].State != "merged" ||
			got[2].Number != 3 || got[2].State != "closed" || got[3].Number != 10 || got[3].State != "open" || reads.Load() != 10 {
			t.Fatal("incorrect status, missing metadata treated as closed, or uncached miss")
		}
	}
	f.s.mu.Lock()
	if len(f.s.approvals) != 0 || len(f.s.approvedJobs) != 0 || len(f.s.db.Runs) != 10 {
		t.Error("reading statuses changed review admission")
	}
	f.s.mu.Unlock()
	f.remote.mu.Lock()
	f.edit = func(pr *github.PullState) {
		reads.Add(1)
		pr.Head = strings.Repeat("f", 40)
		pr.Base = strings.Repeat("e", 40)
		pr.BaseRef = "release"
	}
	f.remote.mu.Unlock()
	f.remote.mu.Lock()
	f.remote.editPR = func(pr *github.PullRequest) {
		reads.Add(1)
		pr.Head.SHA, pr.Base.SHA = strings.Repeat("f", 40), strings.Repeat("e", 40)
		pr.Base.Ref = "release"
	}
	f.remote.mu.Unlock()
	// The browser still has an observation of the old head. A real preview
	// must independently read the new revision and mint its own permit.
	v := f.preview(atlasAPI, 1)
	if v.Permit == "" || v.Head != strings.Repeat("f", 40) || v.Base != strings.Repeat("e", 40) || v.BaseRef != "release" || reads.Load() != 11 {
		t.Fatal("manual consent reused an old status row")
	}
	// Expire the open row without sleeping. Other statuses stay cached.
	f.s.mu.Lock()
	entry := f.s.pullStatuses.projects["71-701"]
	for key, row := range entry.rows {
		if key.number == 1 {
			row.expires = time.Time{}
			entry.rows[key] = row
		}
	}
	f.s.mu.Unlock()
	if got := fetchStatus(t, f); len(got) != 4 || got[0].Head != v.Head || reads.Load() != 12 {
		t.Fatal("expired open PR did not refresh independently")
	}
	f.s.mu.Lock()
	f.s.db.Runs = append([]Run{statusReview("newer", 2)}, f.s.db.Runs...)
	f.s.mu.Unlock()
	if got := fetchStatus(t, f); len(got) != 4 || got[0].Number != 2 || got[0].State != "open" || reads.Load() != 13 {
		t.Fatal("new attempt inherited a previous attempt's cached status")
	}
}

func TestPullStatusCoalescesAndRechecksProject(t *testing.T) {
	f := newStatusConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.s.mu.Lock()
	f.s.db.Runs = []Run{statusReview("first", 8)}
	f.s.mu.Unlock()
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://localhost:3700"+atlasPullStatus, nil)
		r.Header.Set("Origin", "http://localhost:3700")
		r.Header.Set("X-Argus", "1")
		r.AddCookie(f.cookie)
		f.api.ServeHTTP(w, r)
		return w
	}
	for _, disable := range []bool{false, true} {
		started, release := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		defer unblock()
		var reads atomic.Int32
		f.remote.mu.Lock()
		f.edit = func(pr *github.PullState) {
			if reads.Add(1) == 1 {
				close(started)
			}
			<-release
		}
		f.remote.mu.Unlock()
		f.s.mu.Lock()
		f.s.db.Runs[0].ID = fmt.Sprintf("fetch-%t", disable)
		f.s.mu.Unlock()
		results := make(chan *httptest.ResponseRecorder, 2)
		go func() { results <- request() }()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("status read never started")
		}
		go func() { results <- request() }()
		want := 200
		if disable {
			want = 409
			f.s.mu.Lock()
			p := f.s.db.project("71-701")
			p.Enabled, p.PolicyRevision = false, "disabled"
			f.s.mu.Unlock()
		}
		unblock()
		for range 2 {
			got := <-results
			if got.Code != want || got.Header().Get("Cache-Control") != "no-store" || bytes.Contains(got.Body.Bytes(), []byte(`"head"`)) == disable {
				t.Fatalf("unexpected status after concurrent project edit: %d", got.Code)
			}
		}
		if reads.Load() != 1 {
			t.Fatal("concurrent viewers duplicated a PR read")
		}
	}
	f.call(atlasPullStatus, nil, 409)
}

func TestPullStatusUnavailableRepository(t *testing.T) {
	f := newStatusConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.s.mu.Lock()
	f.s.db.Runs = []Run{statusReview("first", 3)}
	f.s.mu.Unlock()
	f.remote.mu.Lock()
	f.remote.repos[0].Private = false
	f.edit = func(*github.PullState) { t.Error("read PR before confirming repository identity") }
	f.remote.mu.Unlock()
	f.call(atlasPullStatus, nil, 502)
	f.remote.mu.Lock()
	f.remote.repos[0].Private = true
	f.remote.mu.Unlock()
	f.call(atlasPullStatus, nil, 502)
}

func TestPullStatusPrunedDuringRead(t *testing.T) {
	f := newStatusConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.s.mu.Lock()
	f.s.db.Runs = []Run{statusReview("leaving", 4)}
	f.s.mu.Unlock()
	f.remote.mu.Lock()
	f.edit = func(pr *github.PullState) {
		// A new review replaces this PR in the retained window before the
		// request returns. Do not follow it with an unsolicited GitHub read.
		if pr.Number != 4 {
			t.Error("read a PR outside the requested snapshot")
		}
		f.s.mu.Lock()
		f.s.db.Runs = []Run{statusReview("arriving", 5)}
		f.s.mu.Unlock()
	}
	f.remote.mu.Unlock()
	if rows := fetchStatus(t, f); len(rows) != 0 {
		t.Fatal("returned a PR that was pruned during a read")
	}
	f.remote.mu.Lock()
	f.edit = nil
	f.remote.mu.Unlock()
	if rows := fetchStatus(t, f); len(rows) != 1 || rows[0].Number != 5 {
		t.Fatal("new retained PR unavailable on next request")
	}
}

func TestPullStatusPartialRefreshRetainsConfirmedRows(t *testing.T) {
	f := newStatusConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.s.mu.Lock()
	for n := 1; n <= 53; n++ {
		f.s.db.Runs = append(f.s.db.Runs, statusReview(fmt.Sprint(n), n))
	}
	f.s.mu.Unlock()
	f.remote.mu.Lock()
	f.failBatch = 2
	f.edit = func(pr *github.PullState) { pr.State = "MERGED" }
	f.remote.mu.Unlock()
	for range 2 {
		rows := fetchStatus(t, f)
		if len(rows) != github.PullStateBatch || rows[0].State != "merged" {
			t.Fatal("lost verified rows or invented missing statuses", rows)
		}
	}
	f.s.mu.Lock()
	entry := f.s.pullStatuses.projects["71-701"]
	for key, row := range entry.rows {
		if row.row.Number == 0 {
			row.expires = time.Time{}
			entry.rows[key] = row
		}
	}
	f.s.mu.Unlock()
	rows := fetchStatus(t, f)
	f.remote.mu.Lock()
	defer f.remote.mu.Unlock()
	if f.batches != 4 || len(rows) != 53 || rows[52].State != "merged" {
		t.Fatalf("missing batches were not refreshed independently: %d batches, %d rows", f.batches, len(rows))
	}
}
