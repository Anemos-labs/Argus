package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func apiFixture(t *testing.T, fn http.HandlerFunc) *App {
	t.Helper()
	srv := httptest.NewServer(fn)
	t.Cleanup(srv.Close)
	return testApp(t, srv.URL)
}

func issueFixture(w http.ResponseWriter, value string, now time.Time) {
	_ = json.NewEncoder(w).Encode(map[string]any{"token": value, "expires_at": now.Add(time.Hour)})
}

func TestCredentialScope(t *testing.T) {
	var calls atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Error("invalid token exchange")
		}
		var in struct {
			Repositories []string
			Permissions  map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		index := calls.Add(1)
		perms := map[string]string{"metadata": "read"}
		repo := "reviewer"
		inst := 7
		switch index {
		case 2: // fetch token for git and all read-only clients
			perms["contents"] = "read"
		case 1, 3, 4:
			perms["pull_requests"] = "write"
			if index == 3 {
				repo = "project-b"
			} else if index == 4 {
				inst = 8
			}
		default:
			t.Error("unexpected credential reuse")
		}
		if !maps.Equal(in.Permissions, perms) || !reflect.DeepEqual(in.Repositories, []string{repo}) ||
			r.URL.Path != fmt.Sprintf("/app/installations/%d/access_tokens", inst) {
			t.Errorf("unexpected requested scope on exchange %d", index)
		}
		issueFixture(w, fmt.Sprintf("lease-%d", index), time.Now())
	})

	ctx := t.Context()
	c, err := a.ClientFor(ctx, 7, "Org/Reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ClientFor(ctx, 7, "org/reviewer"); err != nil {
		t.Fatal(err)
	}
	if tok, err := c.FetchToken(ctx); err != nil || tok != "lease-2" {
		t.Fatalf("fetch token reused the publishing scope: %v", err)
	}
	ro, err := a.ReadOnlyClientFor(ctx, 7, "ORG/Reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ClientFor(ctx, 7, "org/project-b"); err != nil {
		t.Fatal(err)
	}
	if _, err = a.ClientFor(ctx, 8, "org/reviewer"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Repository(ctx, "another/reviewer"); err == nil {
		t.Error("repository scope could be switched")
	}
	if _, err := ro.Comment(ctx, "org/reviewer", 1, "body"); err == nil {
		t.Error("read-only client could publish")
	}
	if n := calls.Load(); n != 4 {
		t.Errorf("got %d token exchanges, want 4", n)
	}
	data, err := json.Marshal(a)
	if err != nil || strings.Contains(string(data), "Key") || strings.Contains(string(data), "lease") ||
		strings.Contains(fmt.Sprintf("%+v %#v", a, a), "lease") {
		t.Fatal("app formatting exposed a credential")
	}
}

func TestInvalidGrantsNeverCached(t *testing.T) {
	inputs := []map[string]any{
		{"token": ""},
		{"token": "bad\nvalue"},
		{"expires_at": time.Now().Add(-time.Minute)},
		{"expires_at": "redaction-sentinel-invalid-time"},
		{"repository_selection": "all"},
		{"repositories": []Repository{{FullName: "wrong/repo"}}},
		{"repositories": []Repository{{FullName: "org/repo"}, {FullName: "org/more"}}},
		{"permissions": map[string]string{"administration": "write"}},
		{"permissions": map[string]string{"contents": "write"}},
	}
	var calls atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		response := map[string]any{"token": "valid", "expires_at": time.Now().Add(time.Hour)}
		if n := int(calls.Add(1)); n <= len(inputs) {
			maps.Copy(response, inputs[n-1])
		}
		_ = json.NewEncoder(w).Encode(response)
	})
	for i := range inputs {
		_, err := a.ClientFor(t.Context(), 7, "org/repo")
		if err == nil || strings.Contains(err.Error(), "redaction-sentinel") {
			t.Errorf("invalid response handling at index %d", i)
		}
	}
	if _, err := a.ClientFor(t.Context(), 7, "org/repo"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != int32(len(inputs)+1) {
		t.Error("invalid token reused")
	}
}

func TestConcurrentExchangeAndCancellation(t *testing.T) {
	first := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(first)
			<-release
		}
		issueFixture(w, "valid", time.Now())
	})
	var wg sync.WaitGroup
	load := func() {
		if _, err := a.ClientFor(t.Context(), 42, "org/proj"); err != nil {
			t.Error(err)
		}
	}
	wg.Go(load)
	<-first
	for range 31 {
		wg.Go(load)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := a.ClientFor(ctx, 42, "org/proj"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("a waiting client ignored its deadline")
	}
	// No cross-project lock while the first token exchange waits.
	if _, err := a.ClientFor(t.Context(), 42, "org/other"); err != nil {
		t.Error(err)
	}
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 2 {
		t.Errorf("got %d token exchanges, want 2", n)
	}
}

func TestRenewalForLongReviews(t *testing.T) {
	var calls, requests atomic.Int32
	var nowSeconds atomic.Int64
	nowSeconds.Store(time.Now().Unix())
	now := func() time.Time { return time.Unix(nowSeconds.Load(), 0) }
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			issueFixture(w, fmt.Sprintf("lease-%d", calls.Add(1)), now())
			return
		}
		n := requests.Add(1)
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer lease-%d", n) {
			t.Error("request used stale token")
		}
		if n == 2 || n > 3 {
			http.Error(w, "expired", http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, "[]")
	})
	a.now = now
	c, err := a.ClientFor(t.Context(), 42, "org/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReviewComments(t.Context(), "org/repo", 5); err != nil {
		t.Fatal(err)
	}
	nowSeconds.Add(56 * 60)
	if _, err := c.ReviewComments(t.Context(), "org/repo", 5); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || requests.Load() != 3 {
		t.Fatalf("missed expiry or explicit revocation refresh")
	}
	nowSeconds.Add(56 * 60)
	var status *Error
	if _, err := c.ReviewComments(t.Context(), "org/repo", 5); !errors.As(err, &status) || status.Status != 401 || requests.Load() != 5 {
		t.Fatal("permanent 401 was not bounded")
	}
}

func TestCanceledExchangeReleasesWaiters(t *testing.T) {
	first := make(chan struct{})
	var count atomic.Int32
	a := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			_, _ = io.Copy(io.Discard, r.Body)
			close(first)
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
			return
		}
		issueFixture(w, "ok", time.Now())
	})
	ctx, cancel := context.WithCancel(t.Context())
	leader := make(chan error, 1)
	go func() {
		_, err := a.ClientFor(ctx, 11, "team/project")
		leader <- err
	}()
	<-first
	cancel()
	if _, err := a.ClientFor(t.Context(), 11, "team/project"); err != nil {
		t.Fatal(err)
	}
	if err := <-leader; !errors.Is(err, context.Canceled) {
		t.Errorf("leader cancellation: %v", err)
	}
}

func TestForgetRepositoryOnlyDropsMatchingGrants(t *testing.T) {
	a := testApp(t, "https://api.example.invalid")
	rt := &failingTransport{}
	a.HTTP.Transport = rt
	unrelated := []scope{
		{7, "", discover},
		{7, "org/library", fetch},
		{8, "org/project", publish},
		{7, "other/project", checks},
	}
	target := []scope{
		{7, "org/project", publish},
		{7, "org/project", fetch},
		{7, "org/project", reaction},
		{7, "org/project", checks},
		{7, "org/project", inbox},
	}
	for _, s := range append(unrelated, target...) {
		a.tokens[s] = token{value: "fixture", expires: time.Now().Add(time.Hour)}
	}
	a.ForgetRepository(7, "")
	a.ForgetRepository(0, "org/project")
	if len(a.tokens) != len(unrelated)+len(target) {
		t.Fatal("invalid removal changed the cache")
	}
	a.ForgetRepository(7, "Org/Project")
	a.ForgetRepository(7, "org/project")
	if len(a.tokens) != len(unrelated) || rt.calls.Load() != 0 {
		t.Fatal("unexpected number of grants or a network call on local removal")
	}
	for _, s := range unrelated {
		if _, ok := a.tokens[s]; !ok {
			t.Error("removed an unrelated credential")
		}
	}
}

// delayedExchange deliberately ignores cancellation to model a valid GitHub
// response already on its way back when the operator removes a repository.
type delayedExchange struct {
	started chan context.Context
	release chan struct{}
	calls   atomic.Int32
}

func (d *delayedExchange) RoundTrip(r *http.Request) (*http.Response, error) {
	value := "fresh"
	if d.calls.Add(1) == 1 {
		d.started <- r.Context()
		<-d.release
		value = "old"
	}
	body, _ := json.Marshal(map[string]any{"token": value, "expires_at": time.Now().Add(time.Hour)})
	return &http.Response{Request: r, Header: make(http.Header), StatusCode: 201, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
}

type exchangeWaiter struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (w *exchangeWaiter) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

func exchangeSignal[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the credential exchange")
		var zero T
		return zero
	}
}

func TestForgetRepositoryDetachesPendingExchange(t *testing.T) {
	rt := &delayedExchange{started: make(chan context.Context, 1), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(rt.release) })
	t.Cleanup(release)
	a := testApp(t, "https://api.example.invalid")
	a.HTTP = &http.Client{Transport: rt}
	s := scope{7, "org/project", publish}
	start := func(ctx context.Context) <-chan error {
		done := make(chan error, 1)
		go func() {
			value, err := a.credential(ctx, s)
			if value != "" {
				err = errors.New("detached exchange returned a token")
			}
			done <- err
		}()
		return done
	}
	leader := start(t.Context())
	inFlight := exchangeSignal(t, rt.started)
	w := &exchangeWaiter{Context: t.Context(), waiting: make(chan struct{})}
	waiter := start(w)
	exchangeSignal(t, w.waiting) // worker has joined the blocked exchange
	a.ForgetRepository(7, "org/project")
	if inFlight.Err() == nil {
		t.Error("pending exchange context not canceled")
	}
	if err := exchangeSignal(t, waiter); !errors.Is(err, errForgotten) {
		t.Errorf("unexpected waiting client result: %v", err)
	}
	// New registration may proceed before the original transport returns.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if value, err := a.credential(ctx, s); err != nil || value != "fresh" {
		t.Fatalf("registration still attached to old request: %v", err)
	}
	release()
	if err := exchangeSignal(t, leader); !errors.Is(err, errForgotten) {
		t.Errorf("unexpected original client result: %v", err)
	}
	if value, err := a.credential(t.Context(), s); err != nil || value != "fresh" || rt.calls.Load() != 2 {
		t.Error("late response replaced or evicted the fresh credential")
	}
}
