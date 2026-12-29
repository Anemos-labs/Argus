// Package adminauth protects the Argus control plane. Serve it on a Unix socket
// (for example over an SSH tunnel) or a dedicated loopback listener. Webhooks
// belong on a separate listener and must never be routed through this handler.
package adminauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName   = "argus_session"
	idleTimeout  = time.Hour
	lifetime     = 12 * time.Hour
	maxSessions  = 32
	maxFailures  = 6
	window       = time.Minute
	maxLoginBody = 4 << 10
)

type session struct {
	origin  string
	created time.Time
	last    time.Time
	done    chan struct{}
}

func (s session) expired(now time.Time) bool {
	return now.Sub(s.created) >= lifetime || now.Sub(s.last) >= idleTimeout
}

type digest = [sha256.Size]byte

type sessionContextKey struct{}

// Binding lets an API handler keep a multi-step action inside one authenticated
// session, without keeping or returning the cookie. Active never extends a login.
type Binding struct {
	handler *handler
	id      digest
	origin  string
}

func (b Binding) String() string   { return "console session" }
func (b Binding) GoString() string { return b.String() }
func (b Binding) Active() bool {
	h := b.handler
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[b.id]
	return ok && b.origin == s.origin && !s.expired(h.now())
}

// Done closes on logout, replacement or eviction. Call Active before any
// commit because an idle session can also expire without a new request.
func (b Binding) Done() <-chan struct{} {
	if h := b.handler; h != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		if s, ok := h.sessions[b.id]; ok && b.origin == s.origin && !s.expired(h.now()) {
			return s.done
		}
	}
	done := make(chan struct{})
	close(done)
	return done
}

func Current(r *http.Request) Binding {
	b, _ := r.Context().Value(sessionContextKey{}).(Binding)
	return b
}

type handler struct {
	api, static http.Handler
	secret      digest
	now         func() time.Time

	mu       sync.Mutex
	sessions map[digest]session
	failures []time.Time
}

// New wraps a private API and public static assets. Paths reach the handlers
// unchanged. POST /api/login accepts {"token":"..."} and POST /api/logout
// revokes that session. Use a random secret such as 32 random bytes encoded
// as hex. All API writes must send Origin and X-Argus: 1.
func New(token string, api, static http.Handler) (http.Handler, error) {
	token = strings.TrimRight(token, " \t\r\n")
	if len(token) < 32 || len(token) > 512 || strings.IndexFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	}) != -1 {
		return nil, errors.New("admin token must be 32–512 printable ASCII characters without spaces")
	}
	if api == nil || static == nil {
		return nil, errors.New("admin API and static handlers are required")
	}
	return &handler{
		api: api, static: static, secret: sha256.Sum256([]byte(token)), now: time.Now,
		sessions: make(map[digest]session), failures: make([]time.Time, 0, maxFailures),
	}, nil
}

const policy = "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; " +
	"script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; worker-src 'none'"

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headers := w.Header()
	headers.Set("Content-Security-Policy", policy)
	headers.Set("X-Content-Type-Options", "nosniff")
	headers.Set("X-Frame-Options", "DENY")
	headers.Set("Referrer-Policy", "same-origin")
	headers.Set("Cross-Origin-Opener-Policy", "same-origin")
	headers.Set("Cross-Origin-Resource-Policy", "same-origin")
	headers.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(), payment=(), usb=()")

	origin, ok := localOrigin(r)
	if !ok {
		reject(w, http.StatusForbidden, "local access only")
		return
	}
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	path := r.URL.Path
	if path != "/api" && !strings.HasPrefix(path, "/api/") {
		if !read {
			headers.Set("Allow", "GET, HEAD")
			reject(w, http.StatusMethodNotAllowed, "read only")
			return
		}
		h.static.ServeHTTP(w, r)
		return
	}

	headers.Set("Cache-Control", "no-store")
	if !sameOrigin(r, origin, read) {
		reject(w, http.StatusForbidden, "same-origin requests only")
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		headers.Set("Allow", "GET, HEAD, POST, PUT, PATCH, DELETE")
		reject(w, http.StatusMethodNotAllowed, "unsupported method")
		return
	}
	if path == "/api/login" || path == "/api/logout" {
		if r.Method != http.MethodPost {
			headers.Set("Allow", "POST")
			reject(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		if path == "/api/login" {
			h.login(w, r, origin)
			return
		}
	}
	logout := path == "/api/logout"
	id := cookieID(r)
	if !h.authenticate(id, origin, logout) {
		reject(w, http.StatusUnauthorized, "sign in required")
		return
	}
	if logout {
		setSession(w, r, "")
		return
	}
	binding := Binding{handler: h, id: id, origin: origin}
	h.api.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionContextKey{}, binding)))
}

// Check the actual socket as well as Host. A forwarded TCP connection should
// terminate on loopback. Unix sockets have no IP peer to check. Forwarded and
// X-Forwarded-* headers are deliberately ignored.
func localOrigin(r *http.Request) (string, bool) {
	if local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().IsLoopback() || !local.IP.IsLoopback() {
			return "", false
		}
	}
	host := strings.ToLower(r.Host)
	switch host {
	case "localhost", "127.0.0.1", "[::1]":
	default:
		name, port, err := net.SplitHostPort(host)
		if err != nil || (name != "localhost" && name != "127.0.0.1" && name != "::1") {
			return "", false
		}
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || host != net.JoinHostPort(name, strconv.FormatUint(n, 10)) {
			return "", false
		}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + host, true
}

func sameOrigin(r *http.Request, origin string, read bool) bool {
	// SameSite cookies alone do not distinguish two ports on localhost.
	if sites := r.Header.Values("Sec-Fetch-Site"); len(sites) > 0 && (len(sites) != 1 || sites[0] != "same-origin") {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) > 0 && (len(origins) != 1 || origins[0] != origin) {
		return false
	}
	if read {
		return true
	}
	marker := r.Header.Values("X-Argus")
	return len(origins) == 1 && len(marker) == 1 && marker[0] == "1"
}

func (h *handler) login(w http.ResponseWriter, r *http.Request, origin string) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		reject(w, http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLoginBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			reject(w, http.StatusRequestEntityTooLarge, "login request too large")
			return
		}
		reject(w, http.StatusBadRequest, "unreadable login request")
		return
	}
	token := loginToken(body)
	if token == "" {
		reject(w, http.StatusBadRequest, "expected a login token")
		return
	}

	value, retry := h.issue(sha256.Sum256([]byte(token)), cookieID(r), origin)
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((retry+time.Second-1)/time.Second)))
		reject(w, http.StatusTooManyRequests, "too many sign-in attempts")
		return
	}
	if value == "" {
		reject(w, http.StatusUnauthorized, "invalid token")
		return
	}
	setSession(w, r, value)
}

// Require one exact field. Decoding directly into a struct also accepts
// case-insensitive aliases and silently replaces duplicate credentials.
func loginToken(body []byte) string {
	d := json.NewDecoder(bytes.NewReader(body))
	if start, _ := d.Token(); start != json.Delim('{') {
		return ""
	}
	if key, _ := d.Token(); key != "token" {
		return ""
	}
	var value string
	if d.Decode(&value) != nil {
		return ""
	}
	if end, _ := d.Token(); end != json.Delim('}') {
		return ""
	}
	if _, err := d.Token(); err != io.EOF {
		return ""
	}
	return value
}

// One sliding window for the shared secret, independent of claimed client
// addresses. Check and charge attempts under one lock even for parallel POSTs.
func (h *handler) issue(candidate, previous digest, origin string) (string, time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	first := 0
	for first < len(h.failures) && now.Sub(h.failures[first]) >= window {
		first++
	}
	h.failures = slices.Delete(h.failures, 0, first)
	if len(h.failures) >= maxFailures {
		return "", window - now.Sub(h.failures[0])
	}
	if subtle.ConstantTimeCompare(candidate[:], h.secret[:]) != 1 {
		h.failures = append(h.failures, now)
		return "", 0
	}
	h.failures = h.failures[:0]

	var oldestID digest
	var oldest time.Time
	for id, s := range h.sessions {
		if s.expired(now) || (id == previous && s.origin == origin) {
			close(s.done)
			delete(h.sessions, id)
		} else if oldest.IsZero() || s.created.Before(oldest) {
			oldest, oldestID = s.created, id
		}
	}
	if len(h.sessions) >= maxSessions {
		close(h.sessions[oldestID].done)
		delete(h.sessions, oldestID)
	}
	value := rand.Text()
	h.sessions[sha256.Sum256([]byte(value))] = session{origin: origin, created: now, last: now, done: make(chan struct{})}
	return value, 0
}

func cookieID(r *http.Request) digest {
	cookies := r.CookiesNamed(cookieName)
	if len(cookies) != 1 || cookies[0].Value == "" {
		return digest{}
	}
	return sha256.Sum256([]byte(cookies[0].Value))
}

func (h *handler) authenticate(id digest, origin string, logout bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.sessions[id]
	if !ok || s.origin != origin {
		return false
	}
	now := h.now()
	if s.expired(now) {
		close(s.done)
		delete(h.sessions, id)
		return false
	}
	if logout {
		close(s.done)
		delete(h.sessions, id)
	} else {
		s.last = now
		h.sessions[id] = s
	}
	return true
}

func setSession(w http.ResponseWriter, r *http.Request, value string) {
	cookie := &http.Cookie{
		Name: cookieName, Value: value, Path: "/api/", HttpOnly: true,
		Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode,
	}
	if value == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{\"ok\":true}\n")
}

func reject(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": reason})
}
