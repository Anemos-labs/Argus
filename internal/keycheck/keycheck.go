// Package keycheck verifies an ordinary Heimdallm inference key. No account
// data or provider error reaches the caller.
package keycheck

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	prefix       = "sk-hd-v1-"
	labelSize    = len(prefix) + 6
	apiHost      = "api-staging.heimdallm.com"
	endpoint     = "https://" + apiHost + "/api/v1/key"
	proxyAddress = "127.0.0.1:18080"
	proxyURL     = "http://" + proxyAddress
	timeout      = 8 * time.Second
	maxBody      = 64 << 10
)

var (
	// ErrRejected means the input failed local validation or authentication.
	ErrRejected = errors.New("Heimdallm key rejected")
	// ErrUnavailable means the key could not be verified. Its validity is unknown.
	ErrUnavailable = errors.New("Heimdallm key verification unavailable")
)

// Valid checks syntax only. Six characters after the prefix are needed to
// match the documented display label. Never trim or otherwise modify a key.
func Valid(key string) bool {
	if len(key) < labelSize || len(key) > 4096 || !strings.HasPrefix(key, prefix) {
		return false
	}
	for i := len(prefix); i < len(key); i++ {
		if key[i] < '!' || key[i] > '~' {
			return false
		}
	}
	return true
}

// Verify performs a single authenticated GET through the approved local
// proxy. Success says nothing about credit balance or model availability.
func Verify(ctx context.Context, key string) error {
	if !Valid(key) {
		return ErrRejected
	}
	transport := newTransport(os.Getenv("HTTPS_PROXY"))
	if transport == nil {
		return ErrUnavailable
	}
	return lookup(ctx, key, transport)
}

// Ignore ambient proxy bypass lists. The only possible socket destination
// is the fixed loopback proxy, including when a CONNECT attempt fails.
func newTransport(configured string) *http.Transport {
	if configured != proxyURL {
		return nil
	}
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if req.Method != http.MethodGet || req.URL.String() != endpoint || req.Host != apiHost {
				return nil, ErrUnavailable
			}
			return &url.URL{Scheme: "http", Host: proxyAddress}, nil
		},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != proxyAddress {
				return nil, ErrUnavailable
			}
			return dialer.DialContext(ctx, "tcp4", proxyAddress)
		},
		TLSClientConfig:        &tls.Config{ServerName: apiHost, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    3 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableCompression:     true,
		DisableKeepAlives:      true,
	}
}

func lookup(ctx context.Context, key string, transport http.RoundTripper) error {
	if ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	// A single RoundTrip never follows redirects or acquires a cookie jar.
	resp, err := transport.RoundTrip(req)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil || resp == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrRejected
	case http.StatusOK:
	default:
		return ErrUnavailable
	}
	if resp.Body == nil || resp.ContentLength > maxBody {
		return ErrUnavailable
	}
	if content := resp.Header.Get("Content-Type"); content != "" {
		if media, _, err := mime.ParseMediaType(content); err != nil || media != "application/json" {
			return ErrUnavailable
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody || resp.ContentLength > 0 && int64(len(body)) != resp.ContentLength {
		return ErrUnavailable
	}
	if !validResponse(body, key[:labelSize]) || ctx.Err() != nil {
		return ErrUnavailable
	}
	return nil
}

// GET /key returns the caller's display label and numeric lifetime usage.
// https://staging.heimdallm.com/docs/api/account
// Other metadata, including nullable limits and workspace fields, is ignored.
func validResponse(body []byte, expected string) bool {
	envelope := object(body)
	if raw := envelope["error"]; raw != nil && string(raw) != "null" {
		return false
	}
	data := object(envelope["data"])
	for _, field := range []string{"is_management_key", "is_management"} {
		if raw := data[field]; raw != nil && string(raw) != "false" && string(raw) != "null" {
			return false
		}
	}
	var label string
	var usage *float64
	if json.Unmarshal(data["label"], &label) != nil || json.Unmarshal(data["usage"], &usage) != nil ||
		usage == nil || *usage < 0 {
		return false
	}
	return label == expected || label == expected+"…" || label == expected+"..."
}

// Keep field names case-sensitive and reject duplicate keys or trailing
// documents at either boundary of the authentication response.
func object(raw []byte) map[string]json.RawMessage {
	if !utf8.Valid(raw) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil
		}
		fields[key] = value
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil
	}
	if _, err := d.Token(); err != io.EOF {
		return nil
	}
	return fields
}
