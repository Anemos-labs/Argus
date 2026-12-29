//go:build ignore

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/sleipnir/internal/chatgptauth"
)

// The fake issuer is the entire transport. No server, DNS lookup, network
// or real registration is involved. The pipe peer only knows emitted events.
type exchange struct {
	t        *testing.T
	input    bytes.Buffer
	mode     string
	events   []string
	requests int
	auth     url.Values
}

const (
	fixtureRedirect = "http://127.0.0.1:14231/auth/callback"
	fixtureEmail    = "Operator@example.invalid"
)

func (x *exchange) Read(p []byte) (int, error) { return x.input.Read(p) }

func (x *exchange) Write(line []byte) (int, error) {
	t := x.t
	var e event
	if json.Unmarshal(line, &e) != nil || !bytes.HasSuffix(line, []byte("\n")) {
		t.Fatal("non-protocol output")
	}
	canonical, _ := json.Marshal(e)
	if !bytes.Equal(line, append(canonical, '\n')) || (e.Event != "authorize" && e.URL != "") {
		t.Fatal("unexpected fields or data in event")
	}
	x.events = append(x.events, e.Event)
	entries, err := os.ReadDir(".")
	if err != nil || e.Event != "saved" && len(entries) != 0 {
		t.Fatal("wrote profile before confirmation")
	}
	switch e.Event {
	case "authorize":
		u, err := url.Parse(e.URL)
		if err != nil || !issuerURL(u) || u.Path != "/api/accounts/authorize" || u.Query().Get("redirect_uri") != fixtureRedirect {
			t.Fatal("wrong browser origin, path or managed redirect")
		}
		x.auth = u.Query()
		if x.auth.Get("agent_name_hint") != "Sleipnir" || x.auth.Get("client_id") != "dynamic_agent_client" ||
			x.auth.Get("response_type") != "code" || x.auth.Get("resource") != chatgptauth.Resource ||
			x.auth.Get("code_challenge_method") != "S256" || x.auth.Has("login_hint") ||
			len(x.auth.Get("code_challenge")) != 43 || len(x.auth.Get("state")) != 43 || len(x.auth.Get("nonce")) != 43 {
			t.Fatal("native browser request changed")
		}
		q := url.Values{"state": {x.auth.Get("state")}, "code": {"synthetic-code"}, "client_id": {"synthetic-client"}, "iss": {chatgptauth.Issuer}}
		switch x.mode {
		case "wrong-state":
			q.Set("state", "different")
		case "duplicate-code":
			q.Add("code", "duplicate")
		case "missing-client":
			q.Del("client_id")
		case "callback-issuer":
			q.Set("iss", "https://other.invalid")
		case "callback-closed":
			return len(line), nil
		case "output-failed":
			return 0, io.ErrClosedPipe
		}
		_ = json.NewEncoder(&x.input).Encode(map[string]string{"callback": fixtureRedirect + "?" + q.Encode()})
	case "confirm":
		answer := "   operator@EXAMPLE.invalid  "
		switch x.mode {
		case "different-email":
			answer = "other@example.invalid"
		case "empty-answer":
			answer = " "
		case "confirmation-closed":
			return len(line), nil
		}
		_ = json.NewEncoder(&x.input).Encode(map[string]string{"email": answer})
	case "saved":
		if len(entries) != 1 || entries[0].Name() != "chatgpt.json" || !chatgptauth.Connected("chatgpt.json") {
			t.Fatal("missing native profile")
		}
	default:
		t.Fatal("unexpected login event")
	}
	return len(line), nil
}

func (x *exchange) RoundTrip(r *http.Request) (*http.Response, error) {
	t := x.t
	x.requests++
	reply := func(status int, data any) (*http.Response, error) {
		payload, _ := json.Marshal(data)
		return &http.Response{Request: r, StatusCode: status, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(payload))}, nil
	}
	if !issuerURL(r.URL) || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
		t.Fatal("issuer boundary changed")
	}
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		if x.requests != 1 || r.Method != http.MethodGet {
			t.Fatal("unexpected discovery request")
		}
		authorization, endpoint := chatgptauth.Issuer+"/api/accounts/authorize", chatgptauth.Issuer+"/oauth/token"
		switch x.mode {
		case "bad-origin":
			authorization = "https://other.invalid/authorize"
		case "http-authorize":
			authorization = "http://auth.openai.com/api/accounts/authorize"
		case "http-token":
			endpoint = "http://auth.openai.com/oauth/token"
		case "redirect":
			response, _ := reply(http.StatusFound, nil)
			response.Header.Set("Location", chatgptauth.Issuer+"/redirect")
			return response, nil
		}
		return reply(200, map[string]string{"issuer": chatgptauth.Issuer, "authorization_endpoint": authorization, "token_endpoint": endpoint})
	case "/oauth/token":
		if x.requests != 2 || r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("redirect_uri") != fixtureRedirect ||
			r.PostForm.Get("client_id") != "synthetic-client" || r.PostForm.Get("code") != "synthetic-code" ||
			r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("resource") != chatgptauth.Resource {
			t.Fatal("unexpected token exchange")
		}
		h := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if x.auth.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(h[:]) {
			t.Fatal("native PKCE challenge did not match")
		}
		claims := map[string]any{"iss": chatgptauth.Issuer, "aud": "synthetic-client", "sub": "fixture", "nonce": x.auth.Get("nonce"),
			"exp": time.Now().Add(time.Hour).Unix(), "email": fixtureEmail, "name": "Synthetic"}
		switch x.mode {
		case "wrong-nonce":
			claims["nonce"] = "different"
		case "expired":
			claims["exp"] = 1
		case "wrong-audience":
			claims["aud"] = "different"
		case "wrong-issuer":
			claims["iss"] = "https://other.invalid"
		case "no-subject":
			delete(claims, "sub")
		case "no-email":
			claims["email"] = "  "
		case "issuer-failure":
			return reply(400, map[string]string{"error": "synthetic", "error_description": "untrusted issuer detail"})
		}
		payload, _ := json.Marshal(claims)
		return reply(200, map[string]any{"access_token": "fixture-access", "refresh_token": "fixture-renewal", "expires_in": 3600, "token_type": "Bearer",
			"id_token": "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".fixture"})
	default:
		t.Fatal("unexpected issuer request")
		return nil, stopped
	}
}

func privateHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if os.Chmod(dir, 0o700) != nil {
		t.Fatal("failed to create a private test home")
	}
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("HTTPS_PROXY", proxyURL)
	if stagingPath() == "" {
		t.Fatal("empty staging fixture was rejected")
	}
}

func TestArgusLoginExchange(t *testing.T) {
	for _, tc := range []struct {
		mode, events string
		requests     int
	}{
		{"success", "authorize confirm saved", 2},
		{"bad-origin", "", 1}, {"http-authorize", "", 1}, {"redirect", "", 1},
		{"http-token", "authorize", 1}, {"wrong-state", "authorize", 1}, {"duplicate-code", "authorize", 1},
		{"missing-client", "authorize", 1}, {"callback-issuer", "authorize", 1}, {"callback-closed", "authorize", 1},
		{"output-failed", "authorize", 1}, {"issuer-failure", "authorize", 2}, {"no-subject", "authorize", 2},
		{"wrong-nonce", "authorize", 2}, {"expired", "authorize", 2}, {"wrong-audience", "authorize", 2},
		{"wrong-issuer", "authorize", 2}, {"no-email", "authorize", 2}, {"different-email", "authorize confirm", 2},
		{"empty-answer", "authorize confirm", 2}, {"confirmation-closed", "authorize confirm", 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			privateHome(t)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			x := &exchange{t: t, mode: tc.mode}
			ok := run(ctx, []string{"14231"}, x, x, x)
			if ok != (tc.mode == "success") || x.requests != tc.requests || strings.Join(x.events, " ") != tc.events || ctx.Err() != nil {
				t.Fatalf("wrong protocol outcome (events=%d requests=%d success=%t)", len(x.events), x.requests, ok)
			}
			files, err := os.ReadDir(".")
			if err != nil || !ok && len(files) != 0 {
				t.Fatal("failed login left staged state")
			}
		})
	}
}

func TestArgusLoginInputBoundaries(t *testing.T) {
	privateHome(t)
	reject := func(args ...string) {
		t.Helper()
		x := &exchange{t: t}
		if run(t.Context(), args, x, x, x) || x.requests != 0 || len(x.events) != 0 {
			t.Fatal("invalid setup reached issuer or emitted an event")
		}
	}
	for _, port := range []string{"", "+14231", " 14231", "014231", "1023", "65536", "x", "14231\n"} {
		reject(port)
	}
	reject()
	reject("14231", "issuer")
	t.Setenv("HTTPS_PROXY", "http://other.invalid")
	reject("14231")
	t.Setenv("HTTPS_PROXY", proxyURL)
	dir := os.Getenv("HOME")
	t.Setenv("HOME", t.TempDir())
	reject("14231")
	t.Setenv("HOME", dir)
	if os.Chmod(dir, 0o750) != nil {
		t.Fatal("failed to create permission fixture")
	}
	reject("14231")
	if os.Chmod(dir, 0o700) != nil || os.WriteFile("chatgpt.json", []byte("synthetic"), 0o600) != nil {
		t.Fatal("failed to create staging fixture")
	}
	reject("14231")
}

func TestArgusLoginProtocol(t *testing.T) {
	for _, s := range []string{
		"{\"email\":\"a\"}", "{\"email\":\"b\",\"email\":\"a\"}\n", "{\"EMAIL\":\"a\"}\n",
		"{\"email\":\"a\",\"name\":\"b\"}\n", "{\"email\":\"a\"} {}\n", "{\"email\":4}\n",
		"{\"email\":\"" + strings.Repeat("x", maxLine) + "\"}\n", "{\"email\":\"\xff\"}\n",
	} {
		if _, err := readField(bufio.NewReaderSize(strings.NewReader(s), maxLine), "email"); err == nil {
			t.Fatal("accepted malformed frame")
		}
	}
	q := "?state=a&code=b&client_id=c"
	if !validCallback(fixtureRedirect+q, fixtureRedirect) {
		t.Fatal("missing optional issuer blocked callback")
	}
	for _, u := range []string{
		"https://127.0.0.1:14231/auth/callback" + q, "http://localhost:14231/auth/callback" + q,
		"http://127.0.0.1:14232/auth/callback" + q, fixtureRedirect + "/" + q, fixtureRedirect + q + "#fragment",
		fixtureRedirect + q + "&extra=x", fixtureRedirect + q + "&state=a", fixtureRedirect + q + "&iss=http://auth.openai.com",
	} {
		if validCallback(u, fixtureRedirect) {
			t.Fatal("accepted a different callback origin, route or field set")
		}
	}
}

func TestArgusLoginPipes(t *testing.T) {
	for _, stop := range []string{"callback", "confirmation", "saved"} {
		t.Run(stop, func(t *testing.T) {
			privateHome(t)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			input, server := io.Pipe()
			client, output := io.Pipe()
			x := &exchange{t: t}
			peer := make(chan bool, 1)
			go func() {
				done := false
				defer func() {
					cancel()
					_ = server.Close()
					_ = client.Close()
					peer <- done
				}()
				in, out := json.NewDecoder(client), json.NewEncoder(server)
				var first, second, last event
				if in.Decode(&first) != nil || first.Event != "authorize" {
					return
				}
				if stop == "callback" {
					done = true
					return
				}
				u, err := url.Parse(first.URL)
				if err != nil {
					return
				}
				x.auth = u.Query()
				q := url.Values{"code": {"synthetic-code"}, "state": {x.auth.Get("state")}, "client_id": {"synthetic-client"}}
				if out.Encode(map[string]string{"callback": fixtureRedirect + "?" + q.Encode()}) != nil ||
					in.Decode(&second) != nil || second.Event != "confirm" || second.URL != "" {
					return
				}
				if stop == "confirmation" {
					done = true
					return
				}
				done = out.Encode(map[string]string{"email": fixtureEmail}) == nil &&
					in.Decode(&last) == nil && last.Event == "saved" && last.URL == ""
			}()
			ok := run(ctx, []string{"14231"}, input, output, x)
			_ = input.Close()
			_ = output.Close()
			if !<-peer || ok != (stop == "saved") || ctx.Err() == context.DeadlineExceeded {
				t.Fatal("unexpected sign-in result on pipe closure")
			}
			entries, err := os.ReadDir(".")
			if err != nil || ok && len(entries) != 1 || !ok && len(entries) != 0 {
				t.Fatal("unexpected profile on pipe closure")
			}
		})
	}
}

func TestArgusLoginFixedProxy(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	t.Setenv("HTTPS_PROXY", "http://other.invalid")
	req, err := http.NewRequest(http.MethodGet, chatgptauth.Issuer, nil)
	if err != nil {
		t.Fatal("invalid synthetic URL")
	}
	proxy, err := loginTransport().Proxy(req)
	if err != nil || proxy == nil || proxy.String() != proxyURL {
		t.Fatal("ambient environment changed the fixed proxy")
	}
	var dst bytes.Buffer
	if emit(&dst, event{Event: "authorize", URL: strings.Repeat("&", maxLine/2)}) || dst.Len() != 0 {
		t.Fatal("oversized encoded event was written")
	}
}
