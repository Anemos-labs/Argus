package keycheck

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// All values are synthetic. Tests never consult the process environment,
// dial the loopback proxy, start a server or send a request to a provider.
const fixtureKey = prefix + "SAMPLE-fixture-only"
const fixtureJSON = `{"data":{"label":"sk-hd-v1-SAMPLE…","usage":0}}`

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type trackedBody struct {
	io.Reader
	read, closed int
}

func (b *trackedBody) Read(buf []byte) (int, error) {
	n, err := b.Reader.Read(buf)
	b.read += n
	return n, err
}

func (b *trackedBody) Close() error {
	b.closed++
	return nil
}

func TestKeySyntax(t *testing.T) {
	for _, key := range []string{prefix + "SAMPLE", fixtureKey, prefix + strings.Repeat("a", 4096-len(prefix))} {
		if !Valid(key) {
			t.Error("valid synthetic input was rejected")
		}
	}
	for _, key := range []string{"", prefix, prefix + "short", "SK-HD-V1-SAMPLE", "other-SAMPLE",
		" " + fixtureKey, fixtureKey + " ", fixtureKey + "\r\n", prefix + "sam\tple", fixtureKey + "é",
		prefix + strings.Repeat("a", 4097-len(prefix))} {
		// Only invalid input can reach this public wrapper during tests.
		if Valid(key) || Verify(t.Context(), key) != ErrRejected {
			t.Error("invalid input did not fail local validation")
		}
	}
	for i := 0; i <= 255; i++ {
		if Valid(fixtureKey+string([]byte{byte(i)})) != (i >= '!' && i <= '~') {
			t.Errorf("incorrect classification for byte %d", i)
		}
	}
}

func TestTransportRequiresExactLoopbackProxy(t *testing.T) {
	for _, config := range []string{"", "http://localhost:18080", "http://127.0.0.1:18081",
		"https://127.0.0.1:18080", proxyURL + "/", " " + proxyURL, proxyURL + "?extra",
		"http://user@127.0.0.1:18080", "http://example.invalid:18080"} {
		if newTransport(config) != nil {
			t.Fatal("unexpected proxy configuration accepted")
		}
	}
	tr := newTransport("http://127.0.0.1:18080")
	if tr == nil || tr.Proxy == nil || tr.DialContext == nil || tr.DialTLSContext != nil ||
		tr.TLSClientConfig == nil || tr.TLSClientConfig.ServerName != "api-staging.heimdallm.com" ||
		tr.TLSClientConfig.InsecureSkipVerify || tr.TLSClientConfig.MinVersion < tls.VersionTLS12 ||
		!tr.DisableCompression || !tr.DisableKeepAlives || tr.ResponseHeaderTimeout <= 0 ||
		tr.MaxResponseHeaderBytes <= 0 || tr.TLSHandshakeTimeout <= 0 {
		t.Fatal("transport is missing a routing, TLS or resource bound")
	}
	for _, target := range []string{"http://" + apiHost + "/api/v1/key", endpoint + "?parameter",
		"https://example.invalid/api/v1/key", endpoint + "/extra"} {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatal("invalid test fixture")
		}
		if p, err := tr.Proxy(req); p != nil || err != ErrUnavailable {
			t.Fatal("alternate endpoint was accepted")
		}
	}
}

func TestBoundedAuthenticatedRead(t *testing.T) {
	calls := 0
	body := &trackedBody{Reader: strings.NewReader(fixtureJSON)}
	rt := fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.URL.String() != "https://api-staging.heimdallm.com/api/v1/key" ||
			req.Body != nil || req.Header.Get("Authorization") != "Bearer "+fixtureKey ||
			req.Header.Get("Accept") != "application/json" || req.Header.Get("Cache-Control") != "no-store" ||
			req.Header.Get("Proxy-Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected method, endpoint or authentication headers")
		}
		if p, err := newTransport(proxyURL).Proxy(req); err != nil || p.String() != proxyURL {
			t.Fatal("request would not use the fixed proxy")
		}
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 8*time.Second {
			t.Fatal("missing request deadline")
		}
		return &http.Response{StatusCode: 200, Body: body, Header: http.Header{
			"Content-Type": {"application/json; charset=utf-8"},
		}}, nil
	})
	if lookup(t.Context(), fixtureKey, rt) != nil || calls != 1 || body.closed != 1 {
		t.Fatal("expected one successful authenticated read and close")
	}
}

func TestResponseShape(t *testing.T) {
	for _, valid := range []string{
		fixtureJSON,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":1.5,"name":"ignored","limit":null,"expires_at":null}}`,
		`{"error":null,"data":{"label":"sk-hd-v1-SAMPLE...","usage":2e-4,"budgets":[{"remaining":0}],"future":true}}`,
	} {
		if !validResponse([]byte(valid), fixtureKey[:labelSize]) {
			t.Error("documented response or harmless optional metadata rejected")
		}
	}
	for _, invalid := range []string{
		"", "null", "{}", "[]", "not JSON", fixtureJSON + "\xff", fixtureJSON + "{}", fixtureJSON + " extra",
		`{"data":null}`, `{"data":[]}`, `{"data":`, `{"data":{}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":0},"error":"private message"}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":0},"data":{}}`,
		`{"data":{"label":"wrong","\u006cabel":"sk-hd-v1-SAMPLE","usage":0}}`,
		`{"data":{"usage":1}}`, `{"data":{"label":"sk-hd-v1-SAMPLE"}}`,
		`{"data":{"Label":"sk-hd-v1-SAMPLE","usage":0}}`,
		`{"data":{"label":"sk-hd-v1-OTHERX","usage":0}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE-fixture-only","usage":0}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":null}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":"0"}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":-1}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":0,"is_management_key":true}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":0,"is_management":true}}`,
		`{"data":{"label":"sk-hd-v1-SAMPLE","usage":0,"is_management_key":"true"}}`,
	} {
		if validResponse([]byte(invalid), fixtureKey[:labelSize]) {
			t.Error("unverified response was accepted")
		}
	}
}

func TestStatusAndRedirectsNeverReadPrivateErrors(t *testing.T) {
	for _, status := range []int{201, 204, 301, 302, 303, 307, 308, 400, 401, 402, 403, 404, 407, 408, 429, 500, 502, 503} {
		body := &trackedBody{Reader: strings.NewReader("private status body")}
		calls := 0
		rt := fakeTransport(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: status, Body: body, Header: http.Header{
				"Location": {"https://example.invalid/another"},
			}}, nil
		})
		want := ErrUnavailable
		if status == 401 || status == 403 {
			want = ErrRejected
		}
		if got := lookup(t.Context(), fixtureKey, rt); got != want || calls != 1 || body.read != 0 || body.closed != 1 {
			t.Errorf("unexpected status handling for %d", status)
		}
	}
}

func TestBoundedBodyAndPrivateFailures(t *testing.T) {
	max := fixtureJSON + strings.Repeat(" ", maxBody-len(fixtureJSON))
	private := errors.New("private transport detail " + fixtureKey)
	for _, tc := range []struct {
		reader    io.Reader
		size      int64
		media     string
		err, want error
		limit     int
	}{
		{strings.NewReader(max), maxBody, "application/json", nil, nil, maxBody},
		{strings.NewReader(max + " "), -1, "", nil, ErrUnavailable, maxBody + 1},
		{strings.NewReader(max + " more"), maxBody + 5, "", nil, ErrUnavailable, 0},
		{strings.NewReader(fixtureJSON), int64(len(fixtureJSON) + 1), "", nil, ErrUnavailable, len(fixtureJSON)},
		{strings.NewReader(fixtureJSON), -1, "text/html", nil, ErrUnavailable, 0},
		{strings.NewReader("invalid"), -1, "", nil, ErrUnavailable, 7},
		{io.MultiReader(strings.NewReader(fixtureJSON), iotest.ErrReader(private)), -1, "", nil, ErrUnavailable, len(fixtureJSON)},
		{strings.NewReader(fixtureJSON), -1, "", private, ErrUnavailable, 0},
	} {
		body := &trackedBody{Reader: tc.reader}
		rt := fakeTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: body, ContentLength: tc.size,
				Header: http.Header{"Content-Type": {tc.media}}}, tc.err
		})
		if got := lookup(t.Context(), fixtureKey, rt); got != tc.want || body.read > tc.limit || body.closed != 1 {
			t.Fatal("unexpected response bounds or error propagation")
		}
	}
	for _, response := range []*http.Response{nil, {StatusCode: 200}} {
		rt := fakeTransport(func(*http.Request) (*http.Response, error) { return response, nil })
		if lookup(t.Context(), fixtureKey, rt) != ErrUnavailable {
			t.Fatal("missing response accepted")
		}
	}
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	calls := 0
	rt := fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		parent, _ := ctx.Deadline()
		deadline, ok := req.Context().Deadline()
		if !ok || deadline.After(parent) {
			t.Fatal("caller deadline lost")
		}
		cancel()
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fixtureJSON))}, nil
	})
	if lookup(ctx, fixtureKey, rt) != ErrUnavailable || lookup(ctx, fixtureKey, rt) != ErrUnavailable || calls != 1 {
		t.Fatal("cancelled verification succeeded or retried")
	}
}
