package console

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/providerlogin"
)

// TestBrowserSignInLoop is a child of tests/ui/providerloop.cjs only. Stdin
// carries a one-use fixture token and synchronization messages. No test-only
// endpoints or alternate issuers are compiled into the production server.
func TestBrowserSignInLoop(t *testing.T) {
	if os.Getenv("ARGUS_UI_PROVIDER_LOOP") != "synthetic-only" {
		t.Skip("requires the isolated browser test runner")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	input := make(chan string)
	go func() {
		defer close(input)
		scanner := bufio.NewScanner(io.LimitReader(os.Stdin, 512))
		for scanner.Scan() {
			select {
			case input <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	read := func() string {
		t.Helper()
		select {
		case line, ok := <-input:
			if ok {
				return line
			}
			t.Fatal("browser test closed its control pipe")
		case <-ctx.Done():
			t.Fatal("browser test exceeded its deadline")
		}
		return ""
	}
	token := read()
	const prefix = "argus-browser-fixture-"
	if !strings.HasPrefix(token, prefix) || len(token) != len(prefix)+64 || strings.Trim(token[len(prefix):], "0123456789abcdef") != "" {
		t.Fatal("expected a temporary fixture token")
	}
	f, _ := managedTestConsole(t)
	admin, err := f.s.Admin(token)
	if err != nil {
		t.Fatal("cannot create local test console")
	}
	listen := func(address string) net.Listener {
		t.Helper()
		l, err := net.Listen("tcp4", address+":0")
		if err != nil {
			t.Fatal("cannot bind an isolated loopback listener")
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	console, issuer := listen("127.0.0.1"), listen("127.0.0.2")
	port := console.Addr().(*net.TCPAddr).Port
	base := "http://" + console.Addr().String()
	issuerURL := "http://" + issuer.Addr().String() + "/authorize"
	expected := strings.Replace(providerTestAddress(), "18080", strconv.Itoa(port), 1)
	advance := []chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}

	// Reuse the entirely synthetic adapter and temporary private profile.
	// Substitute the ephemeral redirect port at its boundary only. The real
	// controller validates both URLs, the browser callback and the account.
	f.s.providers.login = func(session context.Context, actual int, prompts providerlogin.Prompts) error {
		stop := errors.New("synthetic sign-in interrupted")
		wait := func(phase int) bool {
			select {
			case <-ctx.Done():
			case <-session.Done():
			case <-advance[phase]:
				return true
			}
			return false
		}
		return syntheticSignIn(session, 18080, providerlogin.Prompts{
			Authorize: func(raw string) (string, error) {
				if actual != port || raw != providerTestAddress() || !wait(0) {
					return "", stop
				}
				callback, err := prompts.Authorize(expected)
				if err != nil || callback != base+providerTestCallback() || !wait(1) {
					return "", stop
				}
				return "http://127.0.0.1:18080" + providerTestCallback(), nil
			},
			Confirm: prompts.Confirm,
			Install: func(file string) error {
				if !wait(2) {
					return stop
				}
				return prompts.Install(file)
			},
		})
	}
	var opened, returned, disconnected atomic.Bool
	var invalid atomic.Bool
	serve := func(l net.Listener, h http.HandlerFunc) {
		server := &http.Server{Handler: h, ReadHeaderTimeout: 3 * time.Second,
			ReadTimeout: 8 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second,
			ErrorLog: log.New(io.Discard, "", 0)}
		t.Cleanup(func() { _ = server.Close() })
		go func() {
			if err := server.Serve(l); !errors.Is(err, http.ErrServerClosed) {
				invalid.Store(true)
			}
		}()
	}
	deny := func(w http.ResponseWriter) {
		invalid.Store(true)
		w.WriteHeader(http.StatusForbidden)
	}
	// A real top-level document on a separate loopback site initiates the
	// return navigation. No browser ever receives a non-loopback redirect.
	serve(issuer, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Host != issuer.Addr().String() || r.URL.RawQuery != "" ||
			r.Header.Get("Cookie") != "" || r.Referer() != "" {
			deny(w)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		switch r.URL.Path {
		case "/authorize":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><title>Test issuer</title><a href="/grant" rel="noreferrer">Approve synthetic account</a>`)
		case "/grant":
			w.Header().Set("Location", base+providerTestBrowserReturn())
			w.WriteHeader(http.StatusSeeOther)
		case "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		default:
			deny(w)
		}
	})
	serve(console, func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.Host != console.Addr().String() || (path != "/auth/callback" && r.URL.RawQuery != "") {
			deny(w)
			return
		}
		// Limit requests to the static UI and the exact account
		// lifecycle. No GitHub, review, evaluation or other provider route.
		switch path {
		case "/api/login", "/api/logout", chatPath + "start", chatPath + "confirm", chatPath + "disconnect":
			if r.Method != http.MethodPost || r.Header.Get("Origin") != base || r.Header.Get("X-Argus") != "1" {
				deny(w)
				return
			}
		case "/api/state", chatPath + "open", "/auth/chatgpt", "/auth/callback", "/auth/received":
			if r.Method != http.MethodGet {
				deny(w)
				return
			}
		default:
			// The account pages still use direct font and stylesheet URLs.
			name, versioned := strings.CutPrefix(path, bundle().prefix)
			if !versioned {
				name = strings.TrimPrefix(path, "/")
			}
			_, asset := bundle().files[name]
			if r.Method != http.MethodGet || !(asset || path == "/" || path == "/favicon.ico" || path == "/login-handoff.js") {
				deny(w)
				return
			}
		}

		// Preserve the genuine socket context, request and middleware. Inspect
		// all redirects before forwarding. Browser route interceptors alone
		// need not see every hop in an HTTP redirect chain.
		out := httptest.NewRecorder()
		admin.ServeHTTP(out, r)
		hdr := out.Result().Header
		loc := hdr.Get("Location")
		switch path {
		case chatPath + "open", "/auth/callback":
			if out.Code != http.StatusSeeOther || out.Body.Len() != 0 ||
				hdr.Get("Referrer-Policy") != "no-referrer" || hdr.Get("Cache-Control") != "no-store" ||
				hdr.Get("Content-Security-Policy") == "" || hdr.Get("Cross-Origin-Opener-Policy") != "same-origin" {
				deny(w)
				return
			}
			if path == chatPath+"open" {
				if loc != expected || r.Header.Get("Cookie") == "" || r.Referer() != "" || opened.Swap(true) {
					deny(w)
					return
				}
				hdr.Set("Location", issuerURL)
			} else {
				if loc != "/auth/received" || r.Header.Get("Cookie") != "" || r.Referer() != "" || !opened.Load() || returned.Swap(true) {
					deny(w)
					return
				}
			}
		default:
			if loc != "" {
				deny(w)
				return
			}
		}
		if path == chatPath+"disconnect" && out.Code == http.StatusOK {
			disconnected.Store(true)
		}
		for k, v := range hdr {
			w.Header()[k] = v
		}
		w.WriteHeader(out.Code)
		_, _ = w.Write(out.Body.Bytes())
	})
	fmt.Printf("ARGUS_LOOP %d %d\n", port, issuer.Addr().(*net.TCPAddr).Port)
	for i, phase := range []string{"authorize", "confirm", "install"} {
		if read() != phase {
			t.Fatal("unexpected browser phase")
		}
		close(advance[i])
	}
	if read() != "finish" || invalid.Load() || !opened.Load() || !returned.Load() || !disconnected.Load() {
		t.Fatal("incomplete browser handoff or unexpected request")
	}
	if _, err := os.Stat(f.cfg.Review.ChatGPTFile); !errors.Is(err, os.ErrNotExist) || f.s.eval.snapshot().available {
		t.Fatal("local test profile remained connected")
	}
}
