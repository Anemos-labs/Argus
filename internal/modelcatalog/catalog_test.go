package modelcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// All tests substitute this transport. There is no listening socket, provider
// login or live network request, even when the redirect path is exercised.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(status int, data string) *http.Response {
	w := httptest.NewRecorder()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, data)
	return w.Result()
}

const oneModel = `{"data":[{"id":"sample/alpha","name":"Sample Alpha","endpoint_count":2,
"endpoints":["/api/v1/chat/completions"],"context_length":8192,"supported_parameters":["tools"],
"architecture":{"input_modalities":["text"],"output_modalities":["text"]}}],"total_count":1,"links":{"next":null}}`

func TestOnlyPublicPinnedRequest(t *testing.T) {
	t.Setenv("HEIMDALLM_API_KEY", "synthetic")
	t.Setenv("GITHUB_TOKEN", "synthetic")
	t.Setenv("HEIMDALLM_BASE_URL", "https://invalid.example")
	c := New()
	if c.client.Timeout <= 0 || c.client.Timeout > 5*time.Second || c.client.Jar != nil {
		t.Fatal("expected a bounded client without a cookie jar")
	}
	calls := 0
	c.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://api-staging.heimdallm.com/api/v1/models" || r.Method != http.MethodGet ||
			r.Body != nil || r.URL.User != nil || r.Header.Get("Accept") != "application/json" {
			t.Fatal("unexpected provider request")
		}
		for name := range r.Header {
			if name != "User-Agent" && name != "Accept" {
				t.Fatal("unexpected request header")
			}
		}
		if _, bounded := r.Context().Deadline(); !bounded {
			t.Fatal("no provider deadline")
		}
		return response(http.StatusOK, oneModel), nil
	})
	if calls != 0 {
		t.Fatal("fetched without an explicit request")
	}
	s, err := c.List(t.Context())
	if err != nil || calls != 1 || len(s.Models) != 1 || s.Status != "fresh" || s.Truncated || s.AgeSeconds != 0 {
		t.Fatalf("unexpected snapshot %+v %v", s, err)
	}
}

func TestFreshnessFailedRefreshAndHardExpiry(t *testing.T) {
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.FixedZone("local", -5*3600))
	now := start
	calls := 0
	c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return response(200, oneModel), nil
		case 2:
			return response(503, "discard upstream body"), nil
		case 3:
			return response(200, strings.Replace(oneModel, "sample/alpha", "sample/beta", 1)), nil
		default:
			return nil, errors.New("discard upstream error")
		}
	}), func() time.Time { return now })
	check := func(age int64, status, model string, requests int) Snapshot {
		t.Helper()
		s, err := c.List(t.Context())
		if err != nil || s.Status != status || s.AgeSeconds != age || calls != requests ||
			s.FetchedAt.Location() != time.UTC || !s.FetchedAt.Equal(now.Add(-time.Duration(age)*time.Second)) ||
			len(s.Models) != 1 || s.Models[0].ID != "heimdallm/sample/"+model || s.Models[0].Tools == nil || !*s.Models[0].Tools {
			t.Fatalf("unexpected snapshot after %d requests: %+v %v", calls, s, err)
		}
		return s
	}
	s := check(0, "fresh", "alpha", 1)
	s.Models[0].ID = "modified"
	*s.Models[0].Tools = false
	now = start.Add(299 * time.Second)
	check(299, "fresh", "alpha", 1)
	now = now.Add(time.Second)
	check(300, "stale", "alpha", 2)
	now = now.Add(29 * time.Second)
	check(329, "stale", "alpha", 2)
	now = now.Add(time.Second)
	check(0, "fresh", "beta", 3)
	now = now.Add(time.Hour - time.Second)
	check(3599, "stale", "beta", 4)
	now = now.Add(time.Second)
	if s, err := c.List(t.Context()); !errors.Is(err, ErrUnavailable) || len(s.Models) != 0 || calls != 4 {
		t.Fatalf("served an expired snapshot: %+v %v", s, err)
	}
}

func TestColdFailureBackoffAndRecovery(t *testing.T) {
	now := time.Now()
	calls := 0
	c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(429, "rate limited"), nil
		}
		return response(200, `{"data":[]}`), nil
	}), func() time.Time { return now })
	for range 5 {
		if _, err := c.List(t.Context()); !errors.Is(err, ErrUnavailable) || calls != 1 {
			t.Fatal("cold failure retried before the cooldown")
		}
	}
	now = now.Add(30 * time.Second)
	s, err := c.List(t.Context())
	b, _ := json.Marshal(s)
	if err != nil || calls != 2 || !strings.Contains(string(b), `"models":[]`) {
		t.Fatal("failed to recover with an empty public list")
	}
}

func TestFailedDecodeKeepsOriginalFetchTime(t *testing.T) {
	now := time.Now()
	requests := 0
	c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return response(http.StatusOK, oneModel), nil
		}
		return response(http.StatusOK, `{"data":[{}]}`), nil
	}), func() time.Time { return now })
	first, err := c.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(freshFor)
	got, err := c.List(t.Context())
	if err != nil || requests != 2 || got.Status != "stale" || got.AgeSeconds != 300 ||
		got.FetchedAt != first.FetchedAt || len(got.Models) != 1 || got.Models[0].ID != first.Models[0].ID {
		t.Fatalf("failed decode changed the previous snapshot: %+v, %v", got, err)
	}
}

func TestConcurrentRefreshAndWaiterCancellation(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var count atomic.Int64
	c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
		if count.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
			return response(200, oneModel), nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}), time.Now)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			s, err := c.List(t.Context())
			if err != nil || len(s.Models) != 1 {
				t.Errorf("concurrent read failed: %v", err)
				return
			}
			s.Models[0].Title = "edited"
			*s.Models[0].Tools = false
		})
	}
	<-entered
	wait, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := c.List(wait); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled waiter got %v", err)
	}
	close(release)
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("concurrent requests duplicated an upstream fetch")
	}
}

func TestCallerCancellationAllowsAnotherAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	attempts := 0
	c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
		attempts++
		if attempts == 1 {
			cancel()
			return nil, ctx.Err()
		}
		return response(200, oneModel), nil
	}), time.Now)
	for range 2 {
		if _, err := c.List(ctx); !errors.Is(err, context.Canceled) || attempts != 1 {
			t.Fatal("cancelled caller triggered a second fetch")
		}
	}
	if _, err := c.List(t.Context()); err != nil || attempts != 2 {
		t.Fatal("cancellation poisoned the shared cache")
	}
}

func TestNoRedirectsOrErrorReflection(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308, 400, 401, 403, 404, 429, 500, 502} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			calls := 0
			c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				resp := response(status, "sensitive upstream body")
				resp.Header.Set("Location", "https://redirect.invalid/private")
				return resp, nil
			}), time.Now)
			if _, err := c.List(t.Context()); err != ErrUnavailable || calls != 1 {
				t.Fatal("followed a redirect or exposed a provider failure")
			}
		})
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestResponseBounds(t *testing.T) {
	for _, mode := range []string{"declared-large", "unbounded", "html", "invalid-json", "transport"} {
		t.Run(mode, func(t *testing.T) {
			c := newCatalog(roundTrip(func(r *http.Request) (*http.Response, error) {
				resp := response(200, oneModel)
				switch mode {
				case "declared-large":
					resp.ContentLength = maxBytes + 1
				case "unbounded":
					resp.ContentLength = -1
					resp.Body = io.NopCloser(zeroReader{})
				case "html":
					resp.Header.Set("Content-Type", "text/html")
				case "invalid-json":
					resp = response(200, "discard this payload")
				case "transport":
					return nil, errors.New("discard these details")
				}
				return resp, nil
			}), time.Now)
			if s, err := c.List(t.Context()); err != ErrUnavailable || len(s.Models) != 0 {
				t.Fatal("failed to reject invalid response safely")
			}
		})
	}
}
