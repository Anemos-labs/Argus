package adminauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// Observe the actual binding installed for a downstream API call. Only the
// handler's request copy should carry the private session context.
func bindingHandler(t *testing.T) (*handler, func(*http.Cookie) Binding) {
	t.Helper()
	h := newHandler(t)
	var last Binding
	h.api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = Current(r)
		w.WriteHeader(http.StatusNoContent)
	})
	return h, func(c *http.Cookie) Binding {
		t.Helper()
		last = Binding{}
		r := request("GET", "/api/state", "", c)
		check(t, h, r, http.StatusNoContent)
		if Current(r) != (Binding{}) {
			t.Fatal("middleware changed caller's context")
		}
		liveBinding(t, last)
		return last
	}
}

func liveBinding(t *testing.T, b Binding) <-chan struct{} {
	t.Helper()
	done := b.Done()
	if !b.Active() || done == nil || b.Done() != done {
		t.Fatal("expected one live session signal")
	}
	select {
	case <-done:
		t.Fatal("active session signaled revocation")
	default:
	}
	return done
}

func closedSignal(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case _, ok := <-done:
		if ok {
			t.Fatal("revocation must close the channel")
		}
	default:
		t.Fatal("expected a closed revocation channel")
	}
}

func inactiveBinding(t *testing.T, b Binding) {
	t.Helper()
	if b.Active() {
		t.Fatal("inactive binding accepted")
	}
	closedSignal(t, b.Done())
}

func TestBindingContextAndScope(t *testing.T) {
	h := newHandler(t)
	type marker struct{}
	var b Binding
	var api, static int
	h.api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api++
		b = Current(r)
		if r.Context().Value(marker{}) != true || Current(r.Clone(r.Context())) != b {
			t.Fatal("downstream context lost its parent or session")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h.static = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		static++
		inactiveBinding(t, Current(r))
		w.WriteHeader(http.StatusNoContent)
	})
	inactiveBinding(t, Binding{})
	c := signIn(t, h, nil)
	check(t, h, request("GET", "/app.js", "", c), http.StatusNoContent)
	check(t, h, request("GET", "/api/state", "", nil), http.StatusUnauthorized)
	if api != 0 || static != 1 {
		t.Fatal("login, an asset or an unauthenticated request reached the API")
	}

	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), marker{}, true))
	defer cancel()
	r := request("POST", "/api/step", "{}", c).WithContext(ctx)
	inactiveBinding(t, Current(r))
	check(t, h, r, http.StatusNoContent)
	inactiveBinding(t, Current(r))
	if api != 1 {
		t.Fatal("authenticated request did not reach the API")
	}
	done := liveBinding(t, b)
	cancel()
	if liveBinding(t, b) != done {
		t.Fatal("finishing a request ended the multi-step session")
	}
	if fmt.Sprint(b) != "console session" || fmt.Sprintf("%#v", b) != "console session" ||
		fmt.Sprintf("%+v", b) != "console session" {
		t.Fatal("binding diagnostic contained session details")
	}
	if encoded, err := json.Marshal(b); err != nil || string(encoded) != "{}" {
		t.Fatal("binding exposed private fields in JSON")
	}

	other := b
	other.origin = "http://127.0.0.1:18081"
	inactiveBinding(t, other)
	other = b
	other.handler = newHandler(t)
	inactiveBinding(t, other)
	liveBinding(t, b)
}

func TestBindingReplacementAndLogout(t *testing.T) {
	h, current := bindingHandler(t)
	first, sibling := signIn(t, h, nil), signIn(t, h, nil)
	a, b := current(first), current(sibling)
	aDone, bDone := liveBinding(t, a), liveBinding(t, b)
	if a == b || aDone == bDone || current(first) != a {
		t.Fatal("binding must identify precisely one login across requests")
	}
	check(t, h, request("POST", "/api/login", `{"token":"incorrect"}`, first), http.StatusUnauthorized)
	liveBinding(t, a)

	// A browser may send the same cookie to another loopback port. A login
	// there must not supersede the original origin's session.
	other := request("POST", "/api/login", login, first)
	other.Host = "127.0.0.1:18081"
	other.Header.Set("Origin", "http://"+other.Host)
	check(t, h, other, http.StatusOK)
	liveBinding(t, a)
	replacement := signIn(t, h, first)
	closedSignal(t, aDone)
	inactiveBinding(t, a)
	newBinding := current(replacement)
	if newBinding == a || newBinding.Done() == aDone {
		t.Fatal("replacement reused the previous binding")
	}
	check(t, h, request("POST", "/api/logout", "", sibling), http.StatusOK)
	closedSignal(t, bDone)
	inactiveBinding(t, b)
	liveBinding(t, newBinding)
}

func TestBindingEviction(t *testing.T) {
	h, current := bindingHandler(t)
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	first := signIn(t, h, nil)
	a := current(first)
	done := liveBinding(t, a)
	var next Binding
	for i := 1; i < maxSessions; i++ {
		now = now.Add(time.Second)
		c := signIn(t, h, nil)
		if i == 1 {
			next = current(c)
		}
	}
	if current(first) != a {
		t.Fatal("session evicted before reaching capacity")
	}
	now = now.Add(time.Second)
	newest := signIn(t, h, nil)
	closedSignal(t, done)
	inactiveBinding(t, a)
	liveBinding(t, next)
	liveBinding(t, current(newest))
}

func TestBindingExpiryWithoutRenewal(t *testing.T) {
	for _, tc := range []struct {
		name string
		age  time.Duration
	}{{"idle", idleTimeout}, {"absolute", lifetime}} {
		t.Run(tc.name, func(t *testing.T) {
			h, current := bindingHandler(t)
			start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
			now := start
			h.now = func() time.Time { return now }
			c := signIn(t, h, nil)
			b := current(c)
			done := liveBinding(t, b)
			if tc.age == lifetime {
				for elapsed := idleTimeout / 2; elapsed < lifetime; elapsed += idleTimeout / 2 {
					now = start.Add(elapsed)
					if current(c) != b {
						t.Fatal("ordinary activity rotated the session binding")
					}
				}
			}
			now = start.Add(tc.age - time.Nanosecond)
			liveBinding(t, b)
			// Checking a background operation must never extend either limit.
			now = start.Add(tc.age)
			inactiveBinding(t, b)
			if tc.age == lifetime {
				signIn(t, h, nil) // New login reaps expired sessions.
			} else {
				check(t, h, request("GET", "/api/state", "", c), http.StatusUnauthorized)
			}
			closedSignal(t, done)
		})
	}
}

func TestBindingRevocationDuringRequest(t *testing.T) {
	h := newHandler(t)
	c := signIn(t, h, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered := make(chan Binding, 1)
	result := make(chan int, 1)
	h.api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := Current(r)
		done := b.Done()
		entered <- b
		select {
		case <-done:
			if b.Active() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case <-r.Context().Done():
			w.WriteHeader(http.StatusRequestTimeout)
		}
	})
	go func() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request("POST", "/api/step", "{}", c).WithContext(ctx))
		result <- w.Code
	}()
	var b Binding
	select {
	case b = <-entered:
		liveBinding(t, b)
	case <-result:
		t.Fatal("session never entered downstream handler")
	case <-ctx.Done():
		t.Fatal("downstream handler timed out before logout")
	}

	// Active and Done can be sampled while multiple browser tabs sign out.
	// Only the first logout revokes the session and closes its signal.
	const tabs = 8
	start := make(chan struct{})
	status := make(chan int, tabs)
	var wg sync.WaitGroup
	for range tabs {
		wg.Go(func() {
			<-start
			w := httptest.NewRecorder()
			h.ServeHTTP(w, request("POST", "/api/logout", "", c))
			status <- w.Code
		})
		wg.Go(func() {
			<-start
			for range 32 {
				if !b.Active() {
					select {
					case <-b.Done():
					default:
						t.Error("inactive binding returned an open signal")
					}
				}
			}
		})
	}
	close(start)
	wg.Wait()
	close(status)
	var succeeded int
	for code := range status {
		switch code {
		case http.StatusOK:
			succeeded++
		case http.StatusUnauthorized:
		default:
			t.Fatalf("unexpected logout status %d", code)
		}
	}
	if succeeded != 1 {
		t.Fatalf("expected one effective logout, got %d", succeeded)
	}
	select {
	case code := <-result:
		if code != http.StatusUnauthorized {
			t.Fatalf("in-flight handler did not observe revocation, status %d", code)
		}
	case <-ctx.Done():
		t.Fatal("logout failed to notify the pending handler")
	}
	inactiveBinding(t, b)
}
