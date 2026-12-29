//go:build ignore

package chatgptauth

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Probe the native listener branch without binding even a loopback port.
type argusListener struct {
	closed chan struct{}
	once   sync.Once
}

func (l *argusListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 23001}
}
func (l *argusListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}
func (l *argusListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

type argusDiscovery struct{ calls int }

func (d *argusDiscovery) RoundTrip(req *http.Request) (*http.Response, error) {
	d.calls++
	if req.Method != http.MethodGet || req.URL.String() != Issuer+"/.well-known/openid-configuration" {
		return nil, errors.New("unexpected request")
	}
	const data = `{"issuer":"https://auth.openai.com","authorization_endpoint":"https://auth.openai.com/api/accounts/authorize","token_endpoint":"https://auth.openai.com/oauth/token"}`
	return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestArgusLoginReceiverSelection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		port      int
		noBrowser bool
	}{
		{"native-browser", 0, false}, {"native-paste", 0, true}, {"managed", 14231, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			native := argusListen
			t.Cleanup(func() { argusListen = native })
			listened := false
			argusListen = func(network, address string) (net.Listener, error) {
				if tc.port != 0 || listened || network != "tcp" || address != "127.0.0.1:0" {
					t.Fatal("unexpected listener")
				}
				listened = true
				return &argusListener{closed: make(chan struct{})}, nil
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			want := "http://127.0.0.1:23001/auth/callback"
			if tc.port != 0 {
				want = "http://127.0.0.1:14231/auth/callback"
			}
			discovery := &argusDiscovery{}
			opts := Options{Path: filepath.Join(t.TempDir(), "chatgpt.json"), HTTP: &http.Client{Transport: discovery}}
			var returned string
			var pasted atomic.Bool
			_, err := Login(ctx, opts, LoginIO{
				ArgusRedirectPort: tc.port,
				Open: func(raw string) error {
					u, err := url.Parse(raw)
					if err != nil || u.Query().Get("redirect_uri") != want {
						t.Fatal("wrong receiver selection")
					}
					returned = want + "?state=" + url.QueryEscape(u.Query().Get("state")) + "&error=access_denied"
					if tc.noBrowser {
						return errors.New("no browser")
					}
					if tc.port == 0 {
						cancel()
					}
					return nil
				},
				Paste: func() (string, error) {
					pasted.Store(true)
					return returned, nil
				},
				Confirm: func(string, string) (bool, error) {
					t.Fatal("unexpected confirmation")
					return false, nil
				},
			})
			if err == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) || discovery.calls != 1 || returned == "" ||
				listened != (tc.port == 0) || pasted.Load() != (tc.port != 0 || tc.noBrowser) {
				t.Fatal("native listener or managed callback selection changed")
			}
		})
	}
}
