package adminauth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	secret = "this-is-a-public-fixture-just-for-testing"
	login  = `{"token":"` + secret + `"}`
	host   = "127.0.0.1:18080"
	origin = "http://" + host
)

func newHandler(t *testing.T) *handler {
	t.Helper()
	h, err := New(secret+"\r\n", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "API "+r.URL.RequestURI())
	}), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "asset "+r.URL.Path)
	}))
	if err != nil {
		t.Fatal(err)
	}
	return h.(*handler)
}

func request(method, path, body string, session *http.Cookie) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	if session != nil {
		r.AddCookie(session)
	}
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if method != "GET" && method != "HEAD" {
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Argus", "1")
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	return r
}

func check(t *testing.T, h http.Handler, r *http.Request, status int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s got %d, expected %d", r.Method, r.URL, w.Code, status)
	}
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("secret in response")
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS enabled")
	}
	if strings.HasPrefix(r.URL.Path, "/api") && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}
	if status >= 400 {
		var body struct{ Error string }
		if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Error == "" || len(w.Result().Cookies()) > 0 {
			t.Fatal("expected JSON error without cookies")
		}
	}
	return w
}

func signIn(t *testing.T, h http.Handler, previous *http.Cookie) *http.Cookie {
	t.Helper()
	w := check(t, h, request("POST", "/api/login", login, previous), 200)
	cs := w.Result().Cookies()
	if len(cs) != 1 || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode ||
		cs[0].Path != "/api/" || cs[0].Domain != "" || cs[0].Value == secret || len(cs[0].Value) < 22 {
		t.Fatal("missing session cookie or unexpected attributes")
	}
	return cs[0]
}

func TestConfiguration(t *testing.T) {
	fallback := http.NotFoundHandler()
	for _, bad := range []string{"", " ", strings.Repeat("x", 31), strings.Repeat("x", 513), secret + " x", secret + "\x00", secret + "ø"} {
		if _, err := New(bad, fallback, fallback); err == nil || strings.Contains(err.Error(), secret) {
			t.Error("expected safe error for invalid token")
		}
	}
	if _, err := New(secret, nil, fallback); err == nil {
		t.Error("accepted missing API handler")
	}
	if _, err := New(secret, fallback, nil); err == nil {
		t.Error("accepted missing static handler")
	}
}

func TestSessionLifecycle(t *testing.T) {
	h := newHandler(t)
	for _, path := range []string{"/api", "/api/", "/api/state", "/api%2fstate", "/api/state?token=" + secret} {
		check(t, h, request("GET", path, "", nil), 401)
	}
	for _, path := range []string{"/api/login", "/api/logout"} {
		check(t, h, request("GET", path, "", nil), 405)
	}
	check(t, h, request("POST", "/api/logout", "", nil), 401)
	c := signIn(t, h, nil)
	for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "PATCH"} {
		w := check(t, h, request(method, "/api/state?mode=dev", "", c), 200)
		if w.Body.String() != "API /api/state?mode=dev" {
			t.Error("unexpected downstream request")
		}
	}
	for _, method := range []string{"OPTIONS", "CONNECT", "TRACE"} {
		check(t, h, request(method, "/api/state", "", c), 405)
	}
	r := request("GET", "/api/state", "", c)
	r.AddCookie(c)
	check(t, h, r, 401)
	replacement := signIn(t, h, c)
	check(t, h, request("GET", "/api/state", "", c), 401)
	check(t, h, request("GET", "/api/state", "", replacement), 200)
	check(t, newHandler(t), request("GET", "/api/state", "", replacement), 401)
	w := check(t, h, request("POST", "/api/logout", "", replacement), 200)
	cs := w.Result().Cookies()
	if len(cs) != 1 || cs[0].MaxAge >= 0 || cs[0].Value != "" || cs[0].Path != replacement.Path {
		t.Error("cookie was not cleared")
	}
	check(t, h, request("GET", "/api/state", "", replacement), 401)
}

func TestStaticAssets(t *testing.T) {
	h := newHandler(t)
	for _, path := range []string{"/", "/app.css", "/graph.js", "/fonts/latin.woff2", "/eye.svg"} {
		w := check(t, h, request("GET", path, "", nil), 200)
		csp := w.Header().Get("Content-Security-Policy")
		if w.Body.String() != "asset "+path || strings.Contains(csp, "unsafe-") ||
			!strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") ||
			!strings.Contains(csp, "font-src 'self'") || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			w.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Error("unexpected asset or browser policy")
		}
	}
	check(t, h, request("POST", "/", "", nil), 405)
}

func TestLocalHostAndSocket(t *testing.T) {
	h := newHandler(t)
	for _, addr := range []string{"localhost", "LOCALHOST:8080", "127.0.0.1", "127.0.0.1:65535", "[::1]", "[::1]:1"} {
		r := request("GET", "/", "", nil)
		r.Host = addr
		check(t, h, r, 200)
	}
	for _, addr := range []string{"", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:080", "127.0.0.1:",
		"localhost:bad", "[localhost]:1234", "127.1", "127.0.0.1.invalid", "localhost.", "localhost@invalid",
		"0.0.0.0", "192.0.2.11:18080", "[::]", "[::ffff:127.0.0.1]:8080", "::1"} {
		r := request("GET", "/", "", nil)
		r.Host = addr
		r.Header.Set("X-Forwarded-Host", host)
		check(t, h, r, 403)
	}
	for _, tc := range []struct {
		local, remote string
		want          int
	}{
		{"127.0.0.1", "127.0.0.1:10000", 200},
		{"::1", "[::1]:10000", 200},
		{"127.0.0.1", "192.0.2.11:10000", 403},
		{"192.0.2.11", "127.0.0.1:10000", 403},
		{"127.0.0.1", "bad", 403},
	} {
		r := request("GET", "/", "", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		local := &net.TCPAddr{IP: net.ParseIP(tc.local), Port: 18080}
		check(t, h, r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local)), tc.want)
	}
}

func TestBrowserOrigin(t *testing.T) {
	h := newHandler(t)
	c := signIn(t, h, nil)
	for _, method := range []string{"POST", "PATCH", "PUT", "DELETE"} {
		for _, path := range []string{"/api/login", "/api/logout", "/api/state"} {
			for _, bad := range []string{"", "null", origin + "/", "https://" + host, "http://127.0.0.1:18081", "http://localhost:18080", "http://app.invalid"} {
				r := request(method, path, login, c)
				r.Header.Del("Origin")
				if bad != "" {
					r.Header.Set("Origin", bad)
				}
				check(t, h, r, 403)
			}
			for _, header := range []string{"Origin", "Sec-Fetch-Site", "X-Argus"} {
				r := request(method, path, login, c)
				r.Header.Add(header, r.Header.Get(header))
				check(t, h, r, 403)
			}
			r := request(method, path, login, c)
			r.Header.Del("X-Argus")
			check(t, h, r, 403)
			r.Header.Set("X-Argus", "0")
			check(t, h, r, 403)
		}
	}
	for _, method := range []string{"GET", "POST"} {
		r := request(method, "/api/state", "", c)
		r.Header.Del("Sec-Fetch-Site")
		check(t, h, r, 200)
		r.Header.Set("Sec-Fetch-Site", "same-site")
		check(t, h, r, 403)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		check(t, h, r, 403)
		r.Header.Del("Sec-Fetch-Site")
		r.Header.Set("Origin", "http://localhost:18080")
		check(t, h, r, 403)
	}
	r := request("GET", "/api/state", "", c)
	r.Host = "127.0.0.1:18081"
	check(t, h, r, 401)
	r.Host = host
	r.TLS = &tls.ConnectionState{}
	check(t, h, r, 401)
	r.TLS = nil
	check(t, h, r, 200)
}

func TestLoginLimits(t *testing.T) {
	h := newHandler(t)
	for _, invalid := range []string{
		"", "null", "{}", login + "{}", login + "x", `{"token":123}`, `{"token":"x","extra":1}`,
		`{"token":"x","token":"y"}`, `{"TOKEN":"x"}`, `{"token":"x",}`, `{"token":null}`,
	} {
		check(t, h, request("POST", "/api/login", invalid, nil), 400)
	}
	r := request("POST", "/api/login", login+strings.Repeat(" ", maxLoginBody), nil)
	r.ContentLength = -1
	check(t, h, r, 413)
	r = request("POST", "/api/login", login, nil)
	r.Header.Add("Content-Type", "application/json")
	check(t, h, r, 415)
	r.Header.Set("Content-Type", "text/plain")
	check(t, h, r, 415)
	r = request("POST", "/api/login", login, nil)
	reader, writer := io.Pipe()
	_ = writer.CloseWithError(io.ErrUnexpectedEOF)
	r.Body = reader
	check(t, h, r, 400)
}

func TestThrottleIsAtomicAndExpires(t *testing.T) {
	h := newHandler(t)
	now := time.Now()
	h.now = func() time.Time { return now }
	c := signIn(t, h, nil)
	const concurrent = 64
	statuses := make(chan int, concurrent)
	var group sync.WaitGroup
	for i := range concurrent {
		group.Go(func() {
			r := request("POST", "/api/login", `{"token":"incorrect"}`, nil)
			r.Header.Set("X-Forwarded-For", "192.0.2."+strconv.Itoa(i))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			statuses <- w.Code
		})
	}
	group.Wait()
	close(statuses)
	counts := make(map[int]int)
	for code := range statuses {
		counts[code]++
	}
	if counts[401] != maxFailures || counts[429] != concurrent-maxFailures {
		t.Fatalf("unexpected throttle results %v", counts)
	}
	check(t, h, request("GET", "/api/state", "", c), 200)
	now = now.Add(window - time.Millisecond)
	w := check(t, h, request("POST", "/api/login", login, nil), 429)
	if w.Header().Get("Retry-After") != "1" {
		t.Error("wrong retry delay")
	}
	now = now.Add(time.Millisecond)
	signIn(t, h, nil)
}

func TestSessionBoundsAndExpiry(t *testing.T) {
	h := newHandler(t)
	now := time.Now()
	h.now = func() time.Time { return now }
	first := signIn(t, h, nil)
	var c *http.Cookie
	for range maxSessions {
		now = now.Add(time.Second)
		c = signIn(t, h, nil)
	}
	if len(h.sessions) != maxSessions {
		t.Fatal("session store not bounded")
	}
	check(t, h, request("GET", "/api/state", "", first), 401)
	check(t, h, request("GET", "/api/state", "", c), 200)
	now = now.Add(idleTimeout)
	check(t, h, request("GET", "/api/state", "", c), 401)
	c = signIn(t, h, nil)
	if len(h.sessions) != 1 {
		t.Error("expired sessions were not reclaimed")
	}
	for elapsed := time.Duration(0); elapsed < lifetime; elapsed += idleTimeout / 2 {
		check(t, h, request("GET", "/api/state", "", c), 200)
		now = now.Add(idleTimeout / 2)
	}
	check(t, h, request("GET", "/api/state", "", c), 401)
}

// Exercise cookie path matching and transport checks through real net/http.
func TestTransport(t *testing.T) {
	for _, network := range []string{"http", "https", "unix"} {
		t.Run(network, func(t *testing.T) {
			server := httptest.NewUnstartedServer(newHandler(t))
			base := origin
			var client *http.Client
			switch network {
			case "unix":
				_ = server.Listener.Close()
				socket := filepath.Join(t.TempDir(), "admin.sock")
				listener, err := net.Listen("unix", socket)
				if err != nil {
					t.Skipf("Unix socket unavailable: %v", err)
				}
				server.Listener = listener
				server.Start()
				client = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "unix", socket)
				}}}
				defer client.CloseIdleConnections()
			case "http":
				server.Start()
				base, client = server.URL, server.Client()
			case "https":
				server.StartTLS()
				base, client = server.URL, server.Client()
			}
			defer server.Close()
			client.Timeout = 5 * time.Second
			client.Jar, _ = cookiejar.New(nil)
			for _, step := range []struct {
				method, path, body string
				status             int
			}{
				{"GET", "/api/state", "", 401},
				{"POST", "/api/login", login, 200},
				{"GET", "/api/state", "", 200},
				{"POST", "/api/logout", "", 200},
				{"GET", "/api/state", "", 401},
			} {
				r, err := http.NewRequest(step.method, base+step.path, strings.NewReader(step.body))
				if err != nil {
					t.Fatal(err)
				}
				if step.method == "POST" {
					r.Header.Set("Origin", base)
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set("X-Argus", "1")
				}
				res, err := client.Do(r)
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				if res.StatusCode != step.status {
					t.Fatalf("%s got %d, expected %d", step.path, res.StatusCode, step.status)
				}
				for _, cookie := range res.Cookies() {
					if cookie.Secure != (network == "https") {
						t.Fatal("Secure attribute does not match transport")
					}
				}
			}
		})
	}
}
