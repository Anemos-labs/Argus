//go:build ignore

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	guard "github.com/anemos-labs/sleipnir/internal/argusguard"
	"github.com/anemos-labs/sleipnir/internal/chatgptauth"
)

const (
	proxyURL = "http://127.0.0.1:18080"
	maxLine  = 16 << 10
)

var stopped = errors.New("sign-in stopped")

func main() {
	log.SetOutput(io.Discard)
	if !run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, loginTransport()) {
		os.Exit(1)
	}
}

func loginTransport() *http.Transport {
	proxy, _ := url.Parse(proxyURL)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(proxy)
	return transport
}

// Native discovery chooses the OAuth endpoints. Pin every outbound request
// and the address given to the browser to the native HTTPS issuer.
func issuerURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && "https://"+u.Host == chatgptauth.Issuer &&
		u.User == nil && u.Opaque == "" && u.Fragment == "" && strings.HasPrefix(u.Path, "/")
}

type issuerTransport struct{ next http.RoundTripper }

func (p issuerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !issuerURL(r.URL) || r.Host != r.URL.Host {
		return nil, stopped
	}
	return p.next.RoundTrip(r)
}

// Never let native Login read an existing registration or select a path
// through the real home directory. The parent creates a fresh private cwd.
func stagingPath() string {
	dir, err := os.Getwd()
	if err != nil || !filepath.IsAbs(dir) || dir == "/" || os.Getenv("HOME") != dir {
		return ""
	}
	fi, err := os.Lstat(dir)
	if err != nil || fi.Mode() != os.ModeDir|0o700 {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) {
		return ""
	}
	f, err := os.Open(".")
	if err != nil {
		return ""
	}
	defer f.Close()
	h, err := f.Stat()
	if err != nil || !os.SameFile(fi, h) {
		return ""
	}
	if _, err := f.Readdirnames(1); err != io.EOF {
		return ""
	}
	return filepath.Join(dir, "chatgpt.json")
}

// Accept exactly one bounded newline-delimited object with exactly one
// case-sensitive string field. Token parsing also rejects duplicate keys.
func readField(in *bufio.Reader, key string) (string, error) {
	line, err := in.ReadSlice('\n')
	if err != nil || len(line) > maxLine || !utf8.Valid(line) {
		return "", stopped
	}
	d := json.NewDecoder(bytes.NewReader(line))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return "", stopped
	}
	name, err := d.Token()
	if err != nil || name != key {
		return "", stopped
	}
	var value string
	if d.Decode(&value) != nil || value == "" || d.More() {
		return "", stopped
	}
	last, err := d.Token()
	if err != nil || last != json.Delim('}') {
		return "", stopped
	}
	if _, err := d.Token(); err != io.EOF {
		return "", stopped
	}
	return value, nil
}

func validCallback(raw, redirect string) bool {
	if !strings.HasPrefix(raw, redirect+"?") || strings.ContainsAny(raw, "# \r\n\t") {
		return false
	}
	q, err := url.ParseQuery(raw[len(redirect)+1:])
	if err != nil || q.Get("state") == "" || q.Get("code") == "" || q.Get("client_id") == "" {
		return false
	}
	for key, values := range q {
		if len(values) != 1 {
			return false
		}
		switch key {
		case "state", "code", "client_id":
		case "iss":
			if values[0] != chatgptauth.Issuer {
				return false
			}
		default:
			return false
		}
	}
	return true
}

type event struct {
	Event string `json:"event"`
	URL   string `json:"url,omitempty"`
}

func emit(out io.Writer, e event) bool {
	b, err := json.Marshal(e)
	if err != nil || len(b)+1 > maxLine {
		return false
	}
	n, err := out.Write(append(b, '\n'))
	return err == nil && n == len(b)+1
}

func run(parent context.Context, args []string, stdin io.Reader, stdout io.Writer, transport http.RoundTripper) bool {
	if len(args) != 1 || os.Getenv("HTTPS_PROXY") != proxyURL {
		return false
	}
	port, err := strconv.Atoi(args[0])
	if err != nil || port < 1024 || port > 65535 || args[0] != strconv.Itoa(port) {
		return false
	}
	path := stagingPath()
	if path == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	in := bufio.NewReaderSize(stdin, maxLine)
	redirect := "http://127.0.0.1:" + args[0] + "/auth/callback"
	opts := chatgptauth.Options{
		Path: path,
		HTTP: &http.Client{Transport: issuerTransport{transport}, Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	confirmed := false
	_, err = chatgptauth.Login(ctx, opts, chatgptauth.LoginIO{
		ArgusRedirectPort: port, Out: io.Discard,
		Open: func(raw string) error {
			u, err := url.Parse(raw)
			if err != nil || !issuerURL(u) || len(raw) > maxLine || u.Query().Get("redirect_uri") != redirect ||
				!emit(stdout, event{Event: "authorize", URL: raw}) {
				cancel()
				return stopped
			}
			return nil
		},
		Paste: func() (string, error) {
			if ctx.Err() != nil {
				return "", stopped
			}
			callback, err := readField(in, "callback")
			if err != nil || !validCallback(callback, redirect) {
				cancel()
				return "", stopped
			}
			return callback, nil
		},
		Confirm: func(email, _ string) (bool, error) {
			if ctx.Err() != nil || strings.TrimSpace(email) == "" || !emit(stdout, event{Event: "confirm"}) {
				return false, stopped
			}
			answer := make(chan string, 1)
			go func() {
				value, _ := readField(in, "email")
				answer <- strings.TrimSpace(value)
			}()
			select {
			case <-ctx.Done():
				return false, stopped
			case value := <-answer:
				confirmed = ctx.Err() == nil && value != "" && strings.EqualFold(value, strings.TrimSpace(email))
				return confirmed, nil
			}
		},
	})
	if err != nil || !confirmed || ctx.Err() != nil || guard.Private(os.Lstat(path)) != nil {
		return false
	}
	return emit(stdout, event{Event: "saved"})
}
