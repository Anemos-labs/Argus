package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPinsFailClosed(t *testing.T) {
	for _, invalid := range []string{
		"", "public.example", "0.1.2.3", "10.255.1.2", "100.64.0.1", "100.127.255.255",
		"127.0.0.2", "169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.9",
		"192.0.2.44", "192.31.196.0", "192.52.193.0", "192.88.99.1", "192.168.1.1",
		"192.175.48.1", "198.18.0.5", "198.19.255.255", "198.51.100.1", "203.0.113.2",
		"224.1.2.3", "240.8.8.8", "255.255.255.255", "8.8.8.8,10.1.2.3", "8.8.8.8,",
		"::1", "[::1]", "2001:db8::1", "::ffff:127.0.0.1", "8.8.8.8:443", " 8.8.8.8",
		strings.Repeat("8.8.8.8,", 16) + "8.8.8.8",
	} {
		pins, err := loadPins(func(key string) string {
			if key == "ARGUS_OPENAI_IPV4" {
				return invalid
			}
			return "8.8.8.8"
		}, false)
		if err == nil || pins != nil {
			t.Errorf("accepted invalid pins %q", invalid)
		}
	}
	pins, err := loadPins(func(string) string { return "8.8.8.8,1.1.1.1,8.8.8.8" }, false)
	if err != nil || len(pins) != 4 {
		t.Fatal("failed to load bounded pins", err)
	}
	for _, name := range []string{"github.com", "api.github.com", "api.openai.com", "auth.openai.com"} {
		if len(pins[name]) != 2 {
			t.Errorf("pins not deduplicated for %q", name)
		}
	}
}

func runBroker(t *testing.T, b broker) (net.Conn, <-chan struct{}) {
	t.Helper()
	c, peer := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer peer.Close()
		b.serve(peer)
	}()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	t.Cleanup(func() {
		c.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("test connection did not close")
		}
	})
	return c, done
}

func denyBroker(t *testing.T) broker {
	t.Helper()
	pins, err := loadPins(func(string) string { return "8.8.8.8" }, false)
	if err != nil {
		t.Fatal(err)
	}
	return broker{pins, func(context.Context, string, string) (net.Conn, error) {
		t.Error("untrusted connection triggered upstream dial")
		return nil, errors.New("unexpected dial")
	}}
}

func TestAuthorityRejectsUnsafeRequests(t *testing.T) {
	for _, line := range []string{
		"CONNECT api-staging.heimdallm.com:443 HTTP/1.1", "GET https://github.com/ HTTP/1.1", "CONNECT example.com:443 HTTP/1.1", "CONNECT github.com:80 HTTP/1.1",
		"CONNECT github.com:443 HTTP/1.0", "CONNECT github.com HTTP/1.1", "CONNECT github.com:0443 HTTP/1.1",
		"CONNECT github.com.local:443 HTTP/1.1", "CONNECT api.github.com.:443 HTTP/1.1",
		"CONNECT 127.0.0.1:443 HTTP/1.1", "CONNECT github.com@localhost:443 HTTP/1.1",
		"CONNECT github.com:443/ HTTP/1.1", "CONNECT github.com:443 HTTP/1.1\r\nTransfer-Encoding: chunked",
		"CONNECT github.com:443 HTTP/1.1\r\nContent-Length: 2",
		"CONNECT github.com:443 HTTP/1.1\r\nProxy-Authorization: Basic unused",
		"CONNECT github.com:443 HTTP/1.1\r\nUpgrade: websocket",
		"CONNECT github.com:443 HTTP/1.1\r\nX-Long: " + strings.Repeat("x", maxHeader),
	} {
		c, _ := runBroker(t, denyBroker(t))
		go func() { _, _ = io.WriteString(c, line+"\r\nHost: github.com:443\r\n\r\n") }()
		out, err := io.ReadAll(c)
		if err != nil || string(out) != denied {
			t.Fatalf("rejection failed for %.80q: %q %v", line, out, err)
		}
	}
}

func TestSNIRejectsMismatchesAndPlaintext(t *testing.T) {
	for _, name := range []string{"example.com", "api.github.com", "", "plaintext"} {
		c, done := runBroker(t, denyBroker(t))
		if _, err := io.WriteString(c, "CONNECT github.com:443 HTTP/1.1\r\nHost: github.com:443\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, len(connected))
		if _, err := io.ReadFull(c, reply); err != nil || string(reply) != connected {
			t.Fatal("expected CONNECT acceptance", err)
		}
		if name == "plaintext" {
			_, _ = io.WriteString(c, "plain text request")
		} else {
			client := tls.Client(c, &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12})
			if err := client.Handshake(); err == nil {
				t.Fatal("unexpected TLS handshake")
			}
		}
		c.Close()
		<-done
	}
}

func TestBufferedTLSDataPreserved(t *testing.T) {
	b := denyBroker(t)
	for _, target := range allowed {
		c, peer := net.Pipe()
		_ = peer.SetDeadline(time.Now().Add(time.Second))
		go func() {
			defer c.Close()
			fmt.Fprintf(c, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n%s", target.host, target.host, strings.Repeat("z", 10240))
		}()
		name, rest, ok := b.authority(peer)
		if !ok || name != target.host {
			t.Fatal("trusted authority rejected", target.host)
		}
		data, err := io.ReadAll(rest)
		peer.Close()
		if err != nil || !bytes.Equal(data, bytes.Repeat([]byte("z"), 10240)) {
			t.Fatal("CONNECT read-ahead dropped bytes")
		}
	}
}

// An in-process TLS origin exercises certificate validation and request/response
// bytes without contacting an external service. The dialer never leaves loopback.
func TestTLSPassthrough(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "received "+r.URL.Path)
	}))
	defer origin.Close()
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	name := origin.Certificate().DNSNames[0]
	pins := destinations{name: {netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp4" {
			t.Errorf("unexpected network: %s", network)
		}
		switch addr {
		case "1.1.1.1:443":
			return nil, errors.New("try next pinned address")
		case "8.8.8.8:443":
			return (&net.Dialer{}).DialContext(ctx, network, origin.Listener.Addr().String())
		default:
			t.Errorf("unapproved target %q", addr)
			return nil, errors.New("unexpected destination")
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() { _ = serve(l, broker{pins, dial}.serve) }()
	proxy := &url.URL{Scheme: "http", Host: l.Addr().String()}
	client := &http.Client{Transport: &http.Transport{
		Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
	}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	for _, path := range []string{"/fixture", "/second"} {
		res, err := client.Get("https://" + name + path)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(payload) != "received "+path || len(res.TLS.VerifiedChains) == 0 {
			t.Fatal("invalid TLS relay", err)
		}
	}
}

func TestUnixListenerPreservesNonSockets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := listen(path); err == nil {
		l.Close()
		t.Fatal("unexpected overwrite")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
		t.Fatal("file changed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	l, err := listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if duplicate, err := listen(path); err == nil {
		duplicate.Close()
		t.Fatal("detached an active proxy")
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0600 || fi.Mode()&os.ModeSocket == 0 {
		t.Fatal("proxy socket is not private")
	}
}

func TestExplicitHeimdallmMode(t *testing.T) {
	const host = "api-staging.heimdallm.com"
	for _, enable := range []bool{false, true} {
		called := false
		var output strings.Builder
		err := resolve(enable, func(ctx context.Context, network, name string) ([]netip.Addr, error) {
			if network != "ip4" || !strings.HasSuffix(name, ".") {
				t.Fatal("resolver must request absolute IPv4 names")
			}
			if name == host+"." {
				called = true
			}
			return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
		}, &output)
		if err != nil || called != enable || strings.Contains(output.String(), "ARGUS_HEIMDALLM_IPV4=") != enable {
			t.Fatalf("unexpected opt-in resolver result %v %v", enable, err)
		}
		pins, err := loadPins(func(string) string { return "8.8.8.8" }, enable)
		if err != nil || (len(pins[host]) > 0) != enable {
			t.Fatal("unexpected provider availability")
		}
	}
	for _, bad := range []string{"", "10.1.2.3", "127.0.0.1", "169.254.169.254", "::1", "provider.invalid"} {
		_, err := loadPins(func(name string) string {
			if name == "ARGUS_HEIMDALLM_IPV4" {
				return bad
			}
			return "8.8.8.8"
		}, true)
		if err == nil {
			t.Fatal("accepted an invalid provider pin")
		}
	}
}

func TestPinResolutionIsAtomic(t *testing.T) {
	for _, failure := range []error{errors.New("lookup failure"), nil} {
		var output bytes.Buffer
		err := resolve(false, func(ctx context.Context, network, name string) ([]netip.Addr, error) {
			if name == "auth.openai.com." {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, failure
			}
			return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
		}, &output)
		if err == nil || output.Len() != 0 {
			t.Fatal("published partial pin configuration")
		}
	}
}
