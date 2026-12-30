package console

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSampleConsoleIsStandalone(t *testing.T) {
	const host = "127.0.0.1:55991"
	handler := SampleHandler(host)
	for _, tc := range []struct {
		method, path, addr string
		status             int
		contains           string
	}{
		{"GET", "/", host, 200, "data-argus-sample"},
		{"GET", "/index.html", host, 200, "data-argus-sample"},
		{"GET", "/examples.js", host, 200, "exampleGuide"},
		{"HEAD", "/examples.css", host, 200, ""},
		{"GET", "/", "example.org", 404, ""},
		{"POST", "/", host, 404, ""},
		{"GET", "/api/state", host, 404, ""},
		{"POST", "/api/login", host, 404, ""},
		{"GET", "/auth/callback", host, 404, ""},
		{"GET", "/login-handoff.js", host, 404, ""},
		{"GET", "/healthz", host, 404, ""},
	} {
		t.Run(tc.method+" "+tc.addr+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://"+tc.addr+tc.path, nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatalf("unexpected response, status %d", w.Code)
			}
			if !strings.Contains(w.Header().Get("Content-Security-Policy"), "connect-src 'none'") ||
				w.Header().Get("Set-Cookie") != "" || w.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatal("the demo must stay local and session-free")
			}
		})
	}
	w := httptest.NewRecorder()
	consoleFiles().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "data-argus-sample") {
		t.Fatal("regular console started as a sample")
	}
}
