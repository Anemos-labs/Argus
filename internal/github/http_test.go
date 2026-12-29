package github

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppKeyAndEndpoint(t *testing.T) {
	a := testApp(t, "")
	pkcs1 := x509.MarshalPKCS1PrivateKey(a.Key)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(a.Key)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(kind string, der []byte) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
	}
	first, second := encode("RSA PRIVATE KEY", pkcs1), encode("PRIVATE KEY", pkcs8)
	for _, good := range []string{first, second, "\n " + second + "  "} {
		if _, err := NewApp(1, []byte(good), "https://gh.example/api/v3/"); err != nil {
			t.Errorf("valid PEM rejected: %v", err)
		}
	}
	for i, bad := range []string{
		first + second, "garbage" + first, first + "garbage",
		encode("RSA PRIVATE KEY", pkcs8), encode("PRIVATE KEY", pkcs1), encode("PUBLIC KEY", pkcs1),
		"-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----",
	} {
		if _, err := NewApp(1, []byte(bad), ""); err == nil {
			t.Errorf("bad key accepted at index %d", i)
		}
	}
	if _, err := NewApp(0, []byte(first), ""); err == nil {
		t.Error("invalid app ID accepted")
	}
	for _, endpoint := range []string{
		"http://example.invalid/api/v3", "https://user:pass@example.invalid", "https://example.invalid?key",
		"ftp://example.invalid", "http://localhost", "https://example.invalid/#fragment", "https:///",
	} {
		if _, err := NewApp(1, []byte(first), endpoint); err == nil {
			t.Error("unsafe API endpoint accepted")
		}
	}
}

func TestReadRetryAndWriteBehavior(t *testing.T) {
	var reads, posts, writes atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/installations/10/access_tokens":
			issueFixture(w, "test", time.Now())
		case "/repos/team/proj/pulls/8/reviews":
			if r.Method == http.MethodGet {
				if reads.Add(1) == 1 {
					w.WriteHeader(502)
					return
				}
				fmt.Fprint(w, "[]")
				return
			}
			var review Review
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&review) != nil || review.Event != "COMMENT" {
				t.Error("invalid publish request")
			}
			posts.Add(1)
			http.Error(w, "redaction-sentinel", 503)
		case "/repos/team/proj/issues/8/comments":
			if r.Method != http.MethodPost {
				t.Error("unexpected issue comment method")
			}
			writes.Add(1)
			fmt.Fprint(w, `{"id":12}`)
		case "/repos/team/proj/issues/comments/12":
			if r.Method != http.MethodPatch {
				t.Error("unexpected edit method")
			}
			writes.Add(1)
		case "/repos/team/proj/issues/comments/12/reactions":
			if r.Method != http.MethodPost {
				t.Error("unexpected reaction method")
			}
			writes.Add(1)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})
	ctx := t.Context()
	c, err := a.ClientFor(ctx, 10, "team/proj")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReviewBodies(ctx, "team/proj", 8); err != nil || reads.Load() != 2 {
		t.Errorf("transient read not retried: %v", err)
	}
	r := Review{Event: "COMMENT", Body: "summary", CommitID: strings.Repeat("a", 40)}
	err = c.PostReview(ctx, "team/proj", 8, r)
	var status *Error
	if !errors.As(err, &status) || status.Status != 503 || strings.Contains(err.Error(), "sentinel") || posts.Load() != 1 {
		t.Error("ambiguous review write replayed or API response leaked")
	}
	r.Event = "APPROVE"
	if err := c.PostReview(ctx, "team/proj", 8, r); !errors.Is(err, errInput) {
		t.Error("approval accepted")
	}
	comment, err := c.Comment(ctx, "team/proj", 8, "working")
	if err != nil || comment.ID != 12 {
		t.Fatalf("post comment: %v", err)
	}
	if err := c.EditComment(ctx, "team/proj", comment.ID, "done"); err != nil {
		t.Error(err)
	}
	if err := c.React(ctx, "team/proj", comment.ID, "eyes"); err != nil {
		t.Error(err)
	}
	if err := c.EditComment(ctx, "team/proj", 0, "bad"); !errors.Is(err, errInput) {
		t.Error("zero comment ID accepted")
	}
	if err := c.React(ctx, "team/proj", 1, "invalid"); !errors.Is(err, errInput) {
		t.Error("invalid reaction accepted")
	}
	if writes.Load() != 3 {
		t.Errorf("got %d comment operations, want 3", writes.Load())
	}
}

func TestHTTPBoundaries(t *testing.T) {
	var redirects atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirects.Add(1)
	}))
	t.Cleanup(target.Close)
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, target.URL+"/redaction-sentinel", 307)
		case "/slow-down":
			w.Header().Set("Retry-After", "60")
			http.Error(w, "redaction-sentinel", 429)
		case "/too-big":
			w.Header().Set("Content-Length", strconv.Itoa(maxResponse+1))
		case "/chunked":
			w.(http.Flusher).Flush()
			_, _ = io.WriteString(w, strings.Repeat(" ", maxResponse+1))
		case "/empty":
			w.WriteHeader(200)
		case "/null":
			fmt.Fprint(w, " null ")
		case "/wrong":
			fmt.Fprint(w, `{"expires_at":"redaction-sentinel"}`)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(400)
		}
	})
	for _, tt := range []struct {
		path   string
		status int
		want   error
	}{
		{"/redirect", 307, nil},
		{"/too-big", 0, errSize},
		{"/chunked", 0, errSize},
		{"/empty", 0, errResponse},
		{"/null", 0, errResponse},
		{"/wrong", 0, errResponse},
		{"/slow-down", 429, nil},
	} {
		var out struct {
			ExpiresAt time.Time `json:"expires_at"`
		}
		err := a.do(t.Context(), authorization{value: "fake"}, http.MethodGet, tt.path, nil, &out)
		if err == nil || strings.Contains(err.Error(), "redaction-sentinel") {
			t.Errorf("%s: invalid response accepted or disclosed", tt.path)
		} else if tt.status > 0 {
			var got *Error
			if !errors.As(err, &got) || got.Status != tt.status {
				t.Errorf("%s: unexpected status: %v", tt.path, err)
			}
		} else if !errors.Is(err, tt.want) {
			t.Errorf("%s: want %v, got %v", tt.path, tt.want, err)
		}
	}
	if redirects.Load() != 0 {
		t.Error("GitHub API client followed a credential-bearing redirect")
	}
}

func TestRetryBackoff(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	h := http.Header{}
	h.Set("Retry-After", now.Add(2*time.Second).Format(http.TimeFormat))
	if got := retryAfter(h, now); got != 2*time.Second {
		t.Errorf("date delay: %v", got)
	}
	h.Set("X-RateLimit-Remaining", "0")
	h.Set("X-RateLimit-Reset", strconv.FormatInt(now.Add(20*time.Second).Unix(), 10))
	if got := retryAfter(h, now); got != 20*time.Second {
		t.Errorf("primary limit delay: %v", got)
	}
	h.Set("X-RateLimit-Reset", "invalid")
	h.Set("Retry-After", "invalid")
	if got := retryAfter(h, now); got != time.Minute {
		t.Errorf("unknown delay: %v", got)
	}
	if d := retryDelay(&Error{Status: 403}, 0); d != 0 {
		t.Error("permission error retried")
	}
	if retryDelay(errTransport, 0) >= retryDelay(errTransport, 1) {
		t.Error("no increasing retry delay")
	}
}

func TestCancelDuringRetry(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{}, 1)
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(429)
		w.(http.Flusher).Flush()
		started <- struct{}{}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.Info(ctx)
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Errorf("retry ignored cancellation: %v", err)
	}
}

func TestCooldownIsPerInstallation(t *testing.T) {
	var requests atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	})
	now := time.Now()
	a.now = func() time.Time { return now }
	call := func(inst int64, repo string) error {
		return a.do(t.Context(), authorization{inst, "fake"}, http.MethodGet, "/repos/"+repo, nil, nil)
	}
	for _, repo := range []string{"team/project1", "team/project2"} {
		var status *Error
		if err := call(7, repo); !errors.As(err, &status) || status.Status != 429 || status.RetryAfter != time.Minute {
			t.Errorf("missing cooldown for installation 7: %v", err)
		}
	}
	if err := call(8, "other/project"); err != nil {
		t.Errorf("unrelated installation blocked: %v", err)
	}
	now = now.Add(time.Minute)
	if err := call(7, "team/project1"); err != nil {
		t.Errorf("expired cooldown did not clear: %v", err)
	}
	if n := requests.Load(); n != 3 {
		t.Errorf("got %d network calls, want 3", n)
	}
}

func TestSecondaryLimitDoesNotTriggerBodyFallback(t *testing.T) {
	var writes atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(422)
		if writes.Add(1) == 1 {
			fmt.Fprint(w, `{"message":"Validation Failed"}`)
			return
		}
		fmt.Fprint(w, `{"message":"Secondary rate limit exceeded - redaction-sentinel"}`)
	})
	for i, delay := range []time.Duration{0, time.Minute} {
		var status *Error
		err := a.do(t.Context(), authorization{9, "fake"}, http.MethodPost, "/reviews", nil, nil)
		if !errors.As(err, &status) || status.Status != 422 || status.RetryAfter != delay || strings.Contains(err.Error(), "sentinel") {
			t.Errorf("incorrect 422 classification at step %d", i)
		}
	}
}

type failingTransport struct{ calls atomic.Int32 }

func (rt *failingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	return nil, errors.New("synthetic transport error containing redaction-sentinel")
}

func TestCredentialRequestsFailPrivately(t *testing.T) {
	a := testApp(t, "https://api.example.invalid/redaction-sentinel")
	rt := &failingTransport{}
	a.HTTP.Transport = rt
	ctx := t.Context()
	if _, err := a.ClientFor(ctx, 0, "org/repo"); err == nil {
		t.Error("zero installation accepted")
	}
	if _, err := a.ClientFor(ctx, 1, "org/Key"); err == nil {
		t.Error("ambiguous repository spelling accepted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.ClientFor(cancelled, 1, "org/repo"); !errors.Is(err, context.Canceled) {
		t.Error("pre-cancelled token exchange not stopped")
	}
	if _, err := a.Info(cancelled); !errors.Is(err, context.Canceled) {
		t.Error("pre-cancelled signed request not stopped")
	}
	if rt.calls.Load() != 0 {
		t.Error("invalid input reached transport")
	}
	if _, err := a.ClientFor(ctx, 1, "org/repo"); !errors.Is(err, errTransport) || strings.Contains(err.Error(), "sentinel") {
		t.Error("sensitive exchange errors were not isolated")
	}
	if rt.calls.Load() != 1 {
		t.Error("ambiguous token issuance replayed")
	}
}
