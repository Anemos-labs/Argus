package console

import (
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/adminauth"
	"github.com/anemos-labs/argus/internal/providerlogin"
)

// Only the phase, opaque flow ID and deadline are ever copied to the view.
// The one-time callback and typed email go directly to the private adapter.
type browserSignIn struct {
	phase, id           string
	expires             time.Time
	port                int
	authorizeURL, state string
	callback, email     chan string
}

func newBrowserSignIn(ctx context.Context, port int) *browserSignIn {
	expires, _ := ctx.Deadline()
	return &browserSignIn{phase: "starting", id: rand.Text(), expires: expires.UTC(), port: port,
		callback: make(chan string, 1), email: make(chan string, 1)}
}

func browserPort(r *http.Request) int {
	if r.TLS != nil || !strings.HasPrefix(r.Host, "127.0.0.1:") {
		return 0
	}
	port, err := strconv.Atoi(strings.TrimPrefix(r.Host, "127.0.0.1:"))
	if err != nil || port < 1024 || port > 65535 || r.Host != "127.0.0.1:"+strconv.Itoa(port) {
		return 0
	}
	return port
}

func (s *Service) startChatGPT(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string `json:"revision"`
	}
	if !body(w, r, &in) {
		return
	}
	port := browserPort(r)
	if port == 0 {
		reject(w, 400, "Open Argus on the local 127.0.0.1 address to sign in with ChatGPT.")
		return
	}
	op := s.beginProvider(r, in.Revision, port)
	if op == nil {
		providerConflict(w)
		return
	}
	go s.runChatGPT(op)
	ok(w)
}

// Caller holds s.mu. The provider redirect cannot carry our Strict cookie,
// so it must instead prove state and match the exact loopback origin.
func (s *Service) activeBrowser(op *providerChange) bool {
	return op != nil && s.providers.pending == op && op.browser != nil && !s.closing &&
		!op.canceled && !op.saved && op.ctx.Err() == nil && op.owner.Active()
}

func (s *Service) runChatGPT(op *providerChange) {
	defer s.finishProvider(op)
	b := op.browser
	wait := func(replies <-chan string) (string, error) {
		select {
		case <-op.ctx.Done():
			return "", errProviderChanged
		case reply := <-replies:
			return reply, op.ctx.Err()
		}
	}
	err := s.providers.login(op.ctx, b.port, providerlogin.Prompts{
		Authorize: func(address string) (string, error) {
			state, err := providerlogin.ValidateAuthorization(address, b.port)
			if err != nil {
				return "", errProviderChanged
			}
			s.mu.Lock()
			if !s.activeBrowser(op) || b.phase != "starting" {
				s.mu.Unlock()
				return "", errProviderChanged
			}
			b.phase, b.authorizeURL, b.state = "authorize", address, state
			s.mu.Unlock()
			return wait(b.callback)
		},
		Confirm: func() (string, error) {
			s.mu.Lock()
			if !s.activeBrowser(op) || b.phase != "exchanging" {
				s.mu.Unlock()
				return "", errProviderChanged
			}
			b.phase = "confirm"
			s.mu.Unlock()
			return wait(b.email)
		},
		Install: func(path string) error {
			return s.saveProvider(op, func(store providerStorage) error {
				if b.phase != "saving" {
					return errProviderChanged
				}
				return store.InstallChatGPT(path)
			})
		},
	})
	if err != nil {
		// A late staging cleanup error can follow an atomic replacement.
		// Preserve an accurate local presence check but report failed setup.
		s.mu.Lock()
		op.saved = false
		s.mu.Unlock()
	}
}

func privateNavigation(w http.ResponseWriter) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
}

// A new no-opener tab can arrive with a cross-site fetch classification.
// Give it a static local document first. This route neither inspects the
// current session nor discloses whether there is a pending sign-in.
func loginHandoff(w http.ResponseWriter, r *http.Request) {
	privateNavigation(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer"><title>ChatGPT sign-in · Argus</title>
<link rel="stylesheet" href="/styles.css"><script src="/login-handoff.js" defer></script></head>
<body><main class="loading"><img src="/icon.svg" alt="Argus" width="44" height="44">
<h1>ChatGPT sign-in</h1><p id="status" role="status">Checking the request from Argus…</p>
<a id="continue" class="button primary" href="/api/providers/chatgpt/open" referrerpolicy="no-referrer" hidden>Continue to ChatGPT</a>
<noscript>Enable JavaScript in this tab to continue from Argus.</noscript></main></body></html>`)
}

func (s *Service) openChatGPT(w http.ResponseWriter, r *http.Request) {
	privateNavigation(w)
	s.mu.Lock()
	op := s.providers.pending
	address := ""
	if r.Method == http.MethodGet && r.URL.RawPath == "" && r.URL.RawQuery == "" && !r.URL.ForceQuery &&
		s.activeBrowser(op) && op.owner == adminauth.Current(r) && op.browser.port == browserPort(r) &&
		op.browser.phase == "authorize" {
		address = op.browser.authorizeURL
	}
	s.mu.Unlock()
	if address == "" {
		providerConflict(w)
		return
	}
	// http.Redirect also writes the URL into an HTML body. Only send the
	// validated destination in the browser navigation header.
	w.Header().Set("Location", address)
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Service) loginCallback(w http.ResponseWriter, r *http.Request) {
	privateNavigation(w)
	s.mu.Lock()
	op := s.providers.pending
	if r.Method == http.MethodGet && r.URL.RawPath == "" && r.URL.Path == "/auth/callback" &&
		len(r.URL.RawQuery) <= 8192 && s.activeBrowser(op) && op.browser.port == browserPort(r) &&
		op.browser.phase == "authorize" {
		b := op.browser
		raw := "http://" + r.Host + "/auth/callback?" + r.URL.RawQuery
		callback, err := providerlogin.BrowserCallback(raw, b.port, b.state)
		switch {
		case err == nil:
			b.phase, b.authorizeURL, b.state = "exchanging", "", ""
			b.callback <- callback
		case providerlogin.DeniedCallback(raw, b.port, b.state):
			b.authorizeURL, b.state = "", ""
			op.cancel()
		}
	}
	s.mu.Unlock()
	// Same reply for stale, canceled, invalid and successful callbacks.
	w.Header().Set("Location", "/auth/received")
	w.WriteHeader(http.StatusSeeOther)
}

func (s *Service) loginReceipt(w http.ResponseWriter, r *http.Request) {
	privateNavigation(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer"><title>ChatGPT sign-in · Argus</title><link rel="stylesheet" href="/styles.css"></head><body><main class="loading"><img src="/icon.svg" alt="Argus" width="44" height="44"><h1>Return to Argus</h1><p>Close this tab and check your sign-in in Settings.</p></main></body></html>`)
}

func (s *Service) confirmChatGPT(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID    string `json:"flowId"`
		Email string `json:"email"`
	}
	if !body(w, r, &in) {
		return
	}
	if !providerlogin.ValidEmail(in.Email) {
		reject(w, 400, "Enter the email of the intended account.")
		return
	}
	s.mu.Lock()
	op := s.providers.pending
	if !s.activeBrowser(op) || op.owner != adminauth.Current(r) || op.browser.id != in.ID || op.browser.phase != "confirm" {
		s.mu.Unlock()
		providerConflict(w)
		return
	}
	op.browser.phase = "saving"
	op.browser.email <- in.Email
	s.mu.Unlock()
	ok(w)
}

func (s *Service) cancelChatGPT(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"flowId"`
	}
	if !body(w, r, &in) {
		return
	}
	s.mu.Lock()
	op := s.providers.pending
	if !s.activeBrowser(op) || op.owner != adminauth.Current(r) || op.browser.id != in.ID || op.browser.phase == "saving" {
		s.mu.Unlock()
		providerConflict(w)
		return
	}
	op.canceled = true
	op.browser.authorizeURL, op.browser.state = "", ""
	op.cancel()
	s.mu.Unlock()
	ok(w)
}
