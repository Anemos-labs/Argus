package webhook

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const validHead = "abcdeabcdeabcdeabcdeabcdeabcdeabcdeabcde"

func deliver(h *Handler, event, body, delivery string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	r.Header.Set("X-GitHub-Event", event)
	r.Header.Set("X-GitHub-Delivery", delivery)
	r.Header.Set("X-Hub-Signature-256", sign("s", body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAuthenticatedBodyDeduplication(t *testing.T) {
	var calls int
	var logs bytes.Buffer
	h := &Handler{Secret: []byte("s"), Log: slog.New(slog.NewJSONHandler(&logs, nil)),
		Admit: func(j Job) bool {
			if j.ID != "" || j.Installation != 7 || j.RepositoryID != 22 || j.Number != 12 || j.Head != validHead {
				t.Errorf("incorrect job identity: %+v", j)
			}
			calls++
			return true
		},
		Enqueue: func(Job) { t.Fatal("fallback also called") },
	}
	body := fmt.Sprintf(prEvent, "opened", "false")
	if got := deliver(h, "pull_request", body, "secret-header").Code; got != http.StatusAccepted {
		t.Fatalf("first admission: %d", got)
	}
	if got := deliver(h, "pull_request", body, "different-header").Code; got != http.StatusNoContent {
		t.Fatalf("duplicate: %d", got)
	}
	// Reusing an unsigned delivery ID must not poison another valid request.
	if got := deliver(h, "pull_request", fmt.Sprintf(prEvent, "reopened", "false"), "secret-header").Code; got != http.StatusAccepted {
		t.Fatalf("distinct signed event: %d", got)
	}
	if calls != 2 {
		t.Fatalf("admitted %d requests", calls)
	}
	for _, secret := range []string{"secret-header", "different-header", validHead, sign("s", body), "o/r"} {
		if strings.Contains(logs.String(), secret) {
			t.Error("webhook log retained request or header data")
		}
	}
}

func TestRedeliveryDuringAdmission(t *testing.T) {
	for _, accept := range []bool{true, false} {
		t.Run(fmt.Sprintf("accept=%t", accept), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				body := fmt.Sprintf(prEvent, "opened", "false")
				release := make(chan struct{})
				var count atomic.Int32
				h := &Handler{Secret: []byte("s"), Admit: func(Job) bool {
					first := count.Add(1) == 1
					<-release
					return accept || !first
				}}
				responses := make(chan *httptest.ResponseRecorder, maxProcessing)
				for i := range maxProcessing {
					go func() { responses <- deliver(h, "pull_request", body, fmt.Sprint(i)) }()
				}
				synctest.Wait()
				if count.Load() != 1 || len(responses) != 0 {
					t.Fatal("concurrent duplicate skipped or duplicated an unfinished admission")
				}
				if got := deliver(h, "pull_request", body, "extra"); got.Code != 503 || got.Header().Get("Retry-After") == "" {
					t.Fatal("missing overload signal")
				}
				close(release)
				synctest.Wait()
				var accepted, ignored, retry int
				for range maxProcessing {
					r := <-responses
					switch r.Code {
					case http.StatusAccepted:
						accepted++
					case http.StatusNoContent:
						ignored++
					case http.StatusServiceUnavailable:
						if r.Header().Get("Retry-After") != "" {
							retry++
						}
					}
				}
				if accept {
					if accepted != 1 || ignored != maxProcessing-1 {
						t.Fatalf("accepted=%d, ignored=%d", accepted, ignored)
					}
				} else if retry != maxProcessing || deliver(h, "pull_request", body, "retry").Code != 202 || count.Load() != 2 {
					t.Fatal("failed admission prevented later redelivery")
				}
			})
		})
	}
}

func TestReplayWindowBoundaries(t *testing.T) {
	var c replayCache
	now := time.Unix(0, 0)
	for i := 0; i <= replayLimit; i++ {
		var key digest
		binary.BigEndian.PutUint64(key[:], uint64(i))
		a, first, err := c.begin(key, now)
		if err != nil || !first {
			t.Fatal("new receipt rejected")
		}
		c.finish(key, a, true, now)
	}
	if len(c.order) != replayLimit || len(c.accepted) != replayLimit || len(c.pending) != 0 {
		t.Fatal("replay window exceeded its limit")
	}
	last := digest{}
	binary.BigEndian.PutUint64(last[:], replayLimit)
	if _, first, _ := c.begin(last, now.Add(DefaultReplayWindow-time.Nanosecond)); first {
		t.Fatal("newest receipt prematurely expired")
	}
	if _, first, _ := c.begin(digest{}, now); !first {
		t.Fatal("oldest receipt was not evicted")
	}
	if _, first, _ := c.begin(last, now.Add(DefaultReplayWindow)); !first || len(c.accepted) > 0 {
		t.Fatal("receipts failed to expire")
	}
}

func TestCancellationRoutes(t *testing.T) {
	var stopped []Job
	h := &Handler{Secret: []byte("s"), Cancel: func(j Job) { stopped = append(stopped, j) },
		Admit: func(Job) bool { t.Fatal("cancellation triggered review"); return false },
	}
	for _, action := range []string{"closed", "converted_to_draft", "synchronize"} {
		body := fmt.Sprintf(prEvent, action, "true")
		got := deliver(h, "pull_request", body, "")
		if got.Code != 202 || stopped[len(stopped)-1].Reason != action {
			t.Fatalf("action %q did not stop the review", action)
		}
		if deliver(h, "pull_request", body, "again").Code != 204 {
			t.Fatal("replayed cancellation")
		}
	}
	if len(stopped) != 3 {
		t.Fatalf("unexpected cancellation count %d", len(stopped))
	}
	for _, j := range stopped {
		if j.Number != 12 || j.Installation != 7 || j.RepositoryID != 22 || j.Repo != "o/r" {
			t.Fatalf("wrong cancellation target: %+v", j)
		}
	}
}

func TestDefaultBranchPush(t *testing.T) {
	const pushBody = `{"installation":{"id":7},"repository":{"id":22,"full_name":"o/r","default_branch":"%s"},"ref":"%s","after":"%s","deleted":%t}`
	var jobs []Job
	h := &Handler{Secret: []byte("s"), Push: func(j Job) bool { jobs = append(jobs, j); return true },
		Admit: func(Job) bool { t.Fatal("push routed as PR"); return false },
	}
	for _, branch := range []string{"", "foo//bar", ".hidden", "trailing.", "foo.lock/next", "ends/", "-flag", "..", "a@{b", "control space", "ref~12"} {
		body := fmt.Sprintf(pushBody, branch, "refs/heads/"+branch, validHead, false)
		if got := deliver(h, "push", body, ""); got.Code != http.StatusNoContent {
			t.Errorf("accepted invalid branch %q", branch)
		}
	}
	for _, tc := range []struct {
		ref, after string
		deleted    bool
	}{
		{"refs/tags/main", validHead, false},
		{"refs/heads/Main", validHead, false},
		{"main", validHead, false},
		{"refs/heads/main", validHead, true},
		{"refs/heads/main", "abcdef", false},
		{"refs/heads/main", strings.Repeat("0", 40), false},
		{"refs/heads/main", strings.Repeat("g", 40), false},
	} {
		body := fmt.Sprintf(pushBody, "main", tc.ref, tc.after, tc.deleted)
		if got := deliver(h, "push", body, ""); got.Code != http.StatusNoContent {
			t.Errorf("accepted invalid update %+v", tc)
		}
	}
	body := fmt.Sprintf(pushBody, "release/2.1", "refs/heads/release/2.1", validHead, false)
	if got := deliver(h, "push", body, ""); got.Code != 202 || len(jobs) != 1 {
		t.Fatal("missed valid default-branch update")
	}
	want := Job{Installation: 7, RepositoryID: 22, Repo: "o/r", Reason: "push", Head: validHead}
	if jobs[0] != want {
		t.Fatalf("job %+v want %+v", jobs[0], want)
	}
	if deliver(h, "push", body, "again").Code != 204 || len(jobs) != 1 {
		t.Fatal("replayed default-branch update")
	}
}

func TestRejectBadTargets(t *testing.T) {
	h := &Handler{Secret: []byte("s"), Admit: func(Job) bool { t.Fatal("admitted malformed target"); return false }}
	body := fmt.Sprintf(prEvent, "opened", "false")
	for _, tc := range [][2]string{
		{`"id":7`, `"id":-1`}, {`"id":22`, `"id":0`}, {`"id":22,`, ""},
		{`"number":12`, `"number":-1`}, {`"number":12`, `"number":0`},
		{validHead, "invalid"}, {validHead, strings.Repeat("0", 40)},
		{"o/r", "a/.."}, {"o/r", "o/r/other"}, {"o/r", "o/%2F"}, {"o/r", "o/r?query"},
		{"o/r", "-o/r"}, {"o/r", "o/."}, {"o/r", "o/../r"}, {"o/r", "o/r#fragment"},
	} {
		if deliver(h, "pull_request", strings.Replace(body, tc[0], tc[1], 1), "").Code != http.StatusNoContent {
			t.Errorf("bad target not ignored: %v", tc)
		}
	}
	for _, repo := range []string{"org/.github", "alpha-Beta/repo.v1", "user_org/minimal", "a/b"} {
		if !ValidRepo(repo) {
			t.Errorf("rejected valid target %s", repo)
		}
	}
}

func TestCommandExamplesIgnored(t *testing.T) {
	for _, body := range []string{
		"    @argus review", "> @argus review", "@argus\nreview", "@argus review-more",
		"~~~txt\n@argus review\n~~~", "````\n```\n@argus review\n````", "<!--\n@argus review\n-->",
	} {
		if Commands("argus", body) {
			t.Errorf("mistook example for command %q", body)
		}
	}
	if !Commands("argus", "```\nexample\n```\r\n  @Argus[bot]\treview now\r\n") {
		t.Fatal("missed valid command after example")
	}
}

func TestTransportBoundaries(t *testing.T) {
	h := &Handler{Secret: []byte("s")}
	body := fmt.Sprintf(prEvent, "opened", "false")
	for _, tc := range []struct {
		configure func(*http.Request)
		status    int
	}{
		{func(r *http.Request) { r.Method = "GET" }, http.StatusMethodNotAllowed},
		{func(r *http.Request) { r.ContentLength = maxBody + 1 }, http.StatusRequestEntityTooLarge},
		{func(r *http.Request) {
			r.ContentLength = -1
			r.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", maxBody+1)))
		}, http.StatusRequestEntityTooLarge},
		{func(r *http.Request) { r.Header.Add("X-GitHub-Event", "push") }, http.StatusBadRequest},
		{func(r *http.Request) { r.Header.Add("X-Hub-Signature-256", sign("s", body)) }, http.StatusUnauthorized},
		{func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader(body + " ")) }, http.StatusUnauthorized},
		{func(r *http.Request) {}, http.StatusServiceUnavailable},
	} {
		r := httptest.NewRequestWithContext(context.Background(), "POST", "/webhook", strings.NewReader(body))
		r.Header.Set("X-GitHub-Event", "pull_request")
		r.Header.Set("X-Hub-Signature-256", sign("s", body))
		tc.configure(r)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("got %d, want %d", w.Code, tc.status)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("pull_request", fmt.Sprintf(prEvent, "opened", "false"))
	f.Add("issue_comment", commandEvent)
	f.Add("issue_comment", "{}")
	f.Add("push", "")
	f.Fuzz(func(t *testing.T, event, body string) {
		j, action, _ := parse(event, []byte(body), "argus")
		if action != review {
			return
		}
		if j.Installation <= 0 || j.RepositoryID <= 0 || !ValidRepo(j.Repo) || j.Number <= 0 || j.ID != "" || j.Approval != nil ||
			(j.CommentID <= 0 && !validCommit(j.Head)) {
			t.Fatal("invalid PR admitted")
		}
	})
}

// BenchmarkRedelivery measures the end-to-end authenticated duplicate path,
// including the signature, body read and HTTP response on each attempt.
func BenchmarkRedelivery(b *testing.B) {
	for _, size := range []int{0, 256 << 10} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			payload := strings.Replace(fmt.Sprintf(prEvent, "opened", "false"), `"number":12`,
				`"number":12,"body":"`+strings.Repeat("x", size)+`"`, 1)
			h := &Handler{Secret: []byte("s"), Admit: func(Job) bool { return true }}
			req := httptest.NewRequest("POST", "/webhook", strings.NewReader(payload))
			req.Header.Set("X-GitHub-Event", "pull_request")
			req.Header.Set("X-Hub-Signature-256", sign("s", payload))
			h.ServeHTTP(httptest.NewRecorder(), req)
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for b.Loop() {
				req.Body = io.NopCloser(strings.NewReader(payload))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != http.StatusNoContent {
					b.Fatal("duplicate admitted")
				}
			}
		})
	}
}
