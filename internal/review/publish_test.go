package review

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Keep synthetic GitHub writes entirely in process.
type reviewTransport struct{ http.Handler }

func (rt reviewTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func testPublisher(t *testing.T, handler http.HandlerFunc) (*Runner, *github.Client, *github.PullRequest, *Report) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	app, err := github.NewApp(1, data, "https://api.example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	app.HTTP.Transport = reviewTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/9/access_tokens":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "fixture", "expires_at": time.Now().Add(time.Hour)})
		case "/app":
			_ = json.NewEncoder(w).Encode(github.AppInfo{ID: 1, Slug: "argus"})
		default:
			handler(w, r)
		}
	})}
	gh, err := app.ClientFor(t.Context(), 9, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	rep := sampleReport(t)
	rn := &Runner{App: app, Cfg: Config{Bot: "alias"}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	pr := &github.PullRequest{Number: 3, State: "open"}
	pr.Head.SHA = rep.Commit
	pr.Base.Repo.FullName = "o/r"
	return rn, gh, pr, rep
}

func fixtureComment(id int64, login, body string) github.Comment {
	return github.Comment{ID: id, User: github.User{Login: login, Type: "Bot"}, Body: body}
}

func TestWalkthroughUsesOnlyAuthenticatedApp(t *testing.T) {
	job := webhook.Job{Repo: "o/r", Number: 3}
	var writes []string
	comments := []github.Comment{
		fixtureComment(1, "alias[bot]", WalkthroughMarker),
		fixtureComment(2, "argus[bot]", "unrelated discussion\n"+WalkthroughMarker),
		fixtureComment(3, "argus[bot]", WalkthroughMarker+"\nprevious"),
	}
	rn, gh, _, report := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(comments)
			return
		}
		writes = append(writes, r.Method+" "+r.URL.Path)
		var content github.Comment
		if err := json.NewDecoder(r.Body).Decode(&content); err != nil || !strings.HasPrefix(content.Body, WalkthroughMarker+"\n") {
			t.Error("missing walkthrough marker")
		}
		_ = json.NewEncoder(w).Encode(github.Comment{ID: 4})
	})
	if id := rn.walkthrough(t.Context(), gh, job, report, ""); id != 3 {
		t.Fatalf("edited wrong comment %d", id)
	}
	comments = comments[:2]
	if id := rn.walkthrough(t.Context(), gh, job, nil, "in progress"); id != 4 {
		t.Errorf("did not create new comment: %d", id)
	}
	if got := strings.Join(writes, ","); got != "PATCH /repos/o/r/issues/comments/3,POST /repos/o/r/issues/3/comments" {
		t.Errorf("unexpected writes %q", got)
	}
}

func TestReviewFallbackDedupAndSpoofResistance(t *testing.T) {
	var writes []github.Review
	var spoof string
	var prior = []github.Comment{}
	rn, gh, pr, report := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/o/r/pulls/3/comments":
			_ = json.NewEncoder(w).Encode([]github.Comment{fixtureComment(2, "other[bot]", spoof)})
		case "GET /repos/o/r/pulls/3/reviews":
			_ = json.NewEncoder(w).Encode(prior)
		case "POST /repos/o/r/pulls/3/reviews":
			var rv github.Review
			if err := json.NewDecoder(r.Body).Decode(&rv); err != nil {
				t.Fatal(err)
			}
			writes = append(writes, rv)
			if len(rv.Comments) > 0 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			prior = append(prior, fixtureComment(3, "argus[bot]", rv.Body))
		default:
			t.Fatalf("unexpected GitHub request: %s %s", r.Method, r.URL.Path)
		}
	})
	f := report.Findings[0]
	spoof = fmt.Sprintf(findingMarker, Fingerprint(f))
	forged := fixtureComment(4, "argus[bot]", spoof)
	forged.Via = &github.AppInfo{ID: 909}
	prior = append(prior, fixtureComment(1, "alias[bot]", spoof), forged)
	bad := f
	bad.Anchor = &Cite{File: "../out", Line: 0, Quote: "different"}
	report.Findings = append(report.Findings, f, bad)
	for _, want := range []int{2, 0} {
		got, err := rn.post(t.Context(), gh, pr, report)
		if err != nil || got != want {
			t.Fatalf("published %d, want %d: %v", got, want, err)
		}
	}
	if len(writes) != 2 || len(writes[0].Comments) != 1 || len(writes[1].Comments) != 0 {
		t.Fatalf("expected one inline request and one body-only fallback")
	}
	if writes[1].Event != "COMMENT" || writes[1].CommitID != report.Commit || strings.Contains(writes[1].Body, "../out") || len(Posted([]string{writes[1].Body})) != 2 {
		t.Error("unsafe fallback or lost finding markers")
	}
}

func TestReviewFailsClosedOnHistoryAndStaleHead(t *testing.T) {
	calls := 0
	rn, gh, pr, rep := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodGet {
			t.Fatalf("unexpected write after incomplete history")
		}
		w.WriteHeader(http.StatusForbidden)
	})
	if _, err := rn.post(t.Context(), gh, pr, rep); err == nil {
		t.Fatal("inaccessible history accepted")
	}
	if id := rn.walkthrough(t.Context(), gh, webhook.Job{Number: 3, Repo: "o/r"}, rep, ""); id != 0 {
		t.Fatal("walkthrough created without history")
	}
	pr.Head.SHA = "ddddddd"
	if _, err := rn.post(t.Context(), gh, pr, rep); err == nil || calls != 2 {
		t.Fatal("stale report reached GitHub")
	}
}

func TestPositionClipsToDiff(t *testing.T) {
	var r Report
	if err := json.Unmarshal([]byte(`{"changes":[{"file":"a.go","lines":[[8,10],[17,19]]}]}`), &r); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ line, size, first, last int }{
		{3, 1, 0, 0}, {7, 2, 8, 8}, {8, 4, 8, 10}, {9, 1, 9, 9}, {11, 6, 0, 0}, {13, 6, 17, 18}, {18, 4, 18, 19},
	} {
		c := Cite{File: "a.go", Line: tc.line, Quote: strings.Repeat("a\n", tc.size)}
		first, last := r.position(c)
		if first != tc.first || last != tc.last {
			t.Errorf("start %d length %d: got %d..%d, want %d..%d", tc.line, tc.size, first, last, tc.first, tc.last)
		}
	}
	if a, b := r.position(Cite{File: "b.go", Line: 9}); a != 0 || b != 0 {
		t.Error("accepted a different file")
	}
}

func TestPostBoundedAndNoWriteRetryOnRateLimit(t *testing.T) {
	attempts := 0
	rn, gh, pr, rep := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode([]github.Comment{})
			return
		}
		attempts++
		var rv github.Review
		if err := json.NewDecoder(r.Body).Decode(&rv); err != nil || len(rv.Comments) != maxPublished {
			t.Fatal("review exceeded publication budget or was retried")
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusUnprocessableEntity)
	})
	for i := range 2 * maxPublished {
		f := rep.Findings[0]
		f.Anchor = &Cite{File: "a", Line: i + 1, Quote: fmt.Sprint(i)}
		rep.Findings = append(rep.Findings, f)
	}
	if got, err := rn.post(t.Context(), gh, pr, rep); err == nil || got != 0 || attempts != 1 {
		t.Fatal("unexpected retry on rate-limited review")
	}
}

func TestWalkthroughLinksOnlyConfirmedDiscussionRoots(t *testing.T) {
	comments := []github.Comment{}
	var writes, reads int
	var unavailable bool
	rn, gh, pr, report := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/o/r/pulls/3/comments":
			reads++
			if unavailable && writes > 0 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(comments)
		case "GET /repos/o/r/pulls/3/reviews":
			_, _ = fmt.Fprint(w, "[]")
		case "POST /repos/o/r/pulls/3/reviews":
			writes++
			var post github.Review
			if json.NewDecoder(r.Body).Decode(&post) != nil || len(post.Comments) != 1 {
				t.Fatal("wrong inline batch")
			}
			at := post.Comments[0]
			root := fixtureComment(731, "argus[bot]", strings.ReplaceAll(at.Body, "\n", "\r\n"))
			root.Path, root.Side, root.Line = at.Path, at.Side, at.Line
			root.OriginalCommitID, root.OriginalLine = post.CommitID, at.Line
			spoof := root
			spoof.ID, spoof.User.Login = 734, "other[bot]"
			comments = []github.Comment{root, spoof}
		default:
			t.Fatalf("unexpected GitHub request %s", r.URL.Path)
		}
	})
	report.Commit = strings.Repeat("a", 40)
	pr.Head.SHA = report.Commit
	const link = "[Discuss](https://github.com/o/r/pull/3#discussion_r731)"
	walk := func() string { return Walkthrough("o/r", 3, report, "") }
	for _, want := range []int{1, 0} {
		got, err := rn.post(t.Context(), gh, pr, report)
		if err != nil || got != want || !strings.Contains(walk(), link) || writes != 1 {
			t.Fatal("lost link or posted twice", err)
		}
	}
	if reads != 3 || strings.Contains(Walkthrough("o/other", 3, report, ""), "#discussion_r") ||
		strings.Contains(Walkthrough("o/r", 4, report, ""), "#discussion_r") {
		t.Fatal("extra read on reuse or discussion escaped its PR")
	}
	copy := *report
	copy.Commit = strings.Repeat("b", 40)
	if strings.Contains(Walkthrough("o/r", 3, &copy, ""), "#discussion_r") {
		t.Fatal("discussion escaped its revision")
	}
	if raw, err := json.Marshal(report); err != nil || strings.Contains(string(raw), "731") {
		t.Fatal("stored a temporary discussion target")
	}
	root := comments[0]
	for _, mutate := range []func(*github.Comment){
		func(c *github.Comment) { c.Path += ".other" },
		func(c *github.Comment) { c.InReplyTo = 1 },
		func(c *github.Comment) { c.Line = 0 },
		func(c *github.Comment) { c.Line++ },
		func(c *github.Comment) { c.OriginalLine++ },
		func(c *github.Comment) { c.Side = "LEFT" },
		func(c *github.Comment) { c.OriginalCommitID = copy.Commit },
		func(c *github.Comment) { c.Body = "Other explanation\n" + c.Body },
	} {
		c := root
		mutate(&c)
		comments = []github.Comment{c}
		if n, err := rn.post(t.Context(), gh, pr, report); err != nil || n != 0 || strings.Contains(walk(), "#discussion_r") {
			t.Fatal("linked a different explanation, reply or coordinate")
		}
	}
	comments = []github.Comment{root, root}
	comments[1].ID++
	if n, err := rn.post(t.Context(), gh, pr, report); err != nil || n != 0 || strings.Contains(walk(), "#discussion_r") {
		t.Fatal("linked an ambiguous root")
	}
	comments, writes, unavailable = []github.Comment{}, 0, true
	if n, err := rn.post(t.Context(), gh, pr, report); err != nil || n != 1 || writes != 1 || strings.Contains(walk(), "#discussion_r") || !strings.Contains(walk(), "#L10") {
		t.Fatal("optional readback failure lost the code link or retried a write")
	}
}

func TestWalkthroughFailureCannotReportSuccess(t *testing.T) {
	job := webhook.Job{Repo: "o/r", Number: 3}
	var current = []github.Comment{}
	var writes []string
	status := http.StatusForbidden
	rn, gh, _, report := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(current)
			return
		}
		writes = append(writes, r.Method)
		w.WriteHeader(status)
		if status == http.StatusOK {
			_ = json.NewEncoder(w).Encode(github.Comment{ID: 5})
		}
	})
	if rn.update(t.Context(), gh, job, 0, report, "") {
		t.Fatal("failed creation reported success")
	}
	current = []github.Comment{fixtureComment(3, "argus[bot]", WalkthroughMarker)}
	if rn.update(t.Context(), gh, job, 0, report, "") || rn.update(t.Context(), gh, job, 3, report, "") {
		t.Fatal("failed edit reported success")
	}
	status = http.StatusOK
	if !rn.update(t.Context(), gh, job, 0, report, "") {
		t.Fatal("initial posting failure prevented later update")
	}
	if strings.Join(writes, ",") != "POST,PATCH,PATCH,PATCH" {
		t.Errorf("unexpected writes: %v", writes)
	}
}

func TestEmptyReviewAvoidsHistoryCalls(t *testing.T) {
	rn, gh, pr, report := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("empty review needlessly contacted %s", r.URL.Path)
	})
	report.Findings = nil
	report.Counts.Confirmed = 0
	if n, err := rn.post(t.Context(), gh, pr, report); n != 0 || err != nil {
		t.Fatalf("empty publication: %d %v", n, err)
	}
}

func TestIdentityLookupFailureStopsPublication(t *testing.T) {
	rn, gh, pr, report := testPublisher(t, func(http.ResponseWriter, *http.Request) {
		t.Fatal("unexpected GitHub endpoint")
	})
	rn.Log = nil // a failed lookup must still fail closed without a configured logger
	marker := fmt.Sprintf(findingMarker, Fingerprint(report.Findings[0]))
	rn.App.HTTP.Transport = reviewTransport{http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("wrote after identity lookup failed")
		}
		switch r.URL.Path {
		case "/app":
			w.WriteHeader(http.StatusForbidden)
		case "/repos/o/r/issues/3/comments":
			_ = json.NewEncoder(w).Encode([]github.Comment{fixtureComment(1, "argus[bot]", WalkthroughMarker)})
		default:
			_ = json.NewEncoder(w).Encode([]github.Comment{fixtureComment(1, "argus[bot]", marker)})
		}
	})}
	if _, err := rn.post(t.Context(), gh, pr, report); err == nil {
		t.Fatal("ignored unresolved author of prior review")
	}
	if rn.update(t.Context(), gh, webhook.Job{Repo: "o/r", Number: 3}, 0, report, "") {
		t.Fatal("ignored unresolved author of prior walkthrough")
	}
}
