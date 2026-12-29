package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Each stage has a fixed resource ceiling, even for callers that never finish
// sending the initial request or the TLS hello.
const (
	maxHeader = 8 << 10
	maxHello  = 64 << 10
	handshake = 12 * time.Second
	maxAge    = 30 * time.Minute
	denied    = "HTTP/1.1 403 Forbidden\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"
	connected = "HTTP/1.1 200 Connection Established\r\n\r\n"
)

type broker struct {
	pins destinations
	dial func(context.Context, string, string) (net.Conn, error)
}

// Preserve any TLS bytes that arrived in the same read as the CONNECT request.
func (b broker) authority(c net.Conn) (string, io.Reader, bool) {
	r := bufio.NewReader(io.LimitReader(c, maxHeader))
	req, err := http.ReadRequest(r)
	if err != nil || req.Method != http.MethodConnect || req.Proto != "HTTP/1.1" ||
		req.ContentLength != 0 || len(req.TransferEncoding) > 0 || req.Body != http.NoBody ||
		req.Header.Get("Upgrade") != "" || req.Header.Get("Proxy-Authorization") != "" {
		return "", nil, false
	}
	name, ok := strings.CutSuffix(req.RequestURI, ":443")
	if !ok || req.Host != req.RequestURI || len(b.pins[name]) == 0 {
		return "", nil, false
	}
	return name, io.MultiReader(io.LimitReader(r, int64(r.Buffered())), c), true
}

// Use Go's standard ClientHello parser and stop before a handshake can complete.
// The real TLS session remains end-to-end between client and upstream. Suppress
// the parser's local alert, then replay the original bytes without modification.
type helloConn struct {
	net.Conn
	reader io.Reader
}

func (c helloConn) Read(p []byte) (int, error)  { return c.reader.Read(p) }
func (c helloConn) Write(p []byte) (int, error) { return len(p), nil }

func checkHello(c net.Conn, input io.Reader, name string) (io.Reader, bool) {
	var saved bytes.Buffer
	parsed := errors.New("client hello parsed")
	ok := false
	peek := helloConn{Conn: c, reader: io.TeeReader(io.LimitReader(input, maxHello), &saved)}
	srv := tls.Server(peek, &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			ok = h.ServerName == name
			return nil, parsed
		},
	})
	if !errors.Is(srv.Handshake(), parsed) || !ok {
		return nil, false
	}
	return io.MultiReader(&saved, input), true
}

func (b broker) serve(c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(handshake))
	name, input, ok := b.authority(c)
	if !ok {
		_, _ = io.WriteString(c, denied)
		return
	}
	if _, err := io.WriteString(c, connected); err != nil {
		return
	}
	data, ok := checkHello(c, input, name)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), handshake)
	defer cancel()
	for _, ip := range b.pins[name] {
		if !public(ip) || ctx.Err() != nil {
			return
		}
		upstream, err := b.dial(ctx, "tcp4", netip.AddrPortFrom(ip, 443).String())
		if err != nil {
			continue
		}
		defer upstream.Close()
		relay(c, data, upstream)
		return
	}
}

func bridge(c net.Conn) {
	upstream, err := net.DialTimeout("unix", socket, handshake)
	if err != nil {
		return
	}
	defer upstream.Close()
	relay(c, c, upstream)
}

// Close both directions at the first EOF or error so stalled peers cannot tie
// up a goroutine after the other end disconnected.
func relay(client net.Conn, data io.Reader, upstream net.Conn) {
	deadline := time.Now().Add(maxAge)
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)
	done := make(chan struct{}, 2)
	copyStream := func(dst net.Conn, src io.Reader) {
		_, _ = io.Copy(dst, src)
		done <- struct{}{}
	}
	go copyStream(upstream, data)
	go copyStream(client, upstream)
	<-done
	_ = client.Close()
	_ = upstream.Close()
	<-done
}
