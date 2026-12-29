package console

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/keycheck"
	"github.com/anemos-labs/argus/internal/providerlogin"
)

const (
	providerTestToken = "synthetic-admin-for-provider-test-only"
	providerTestEmail = "private-marker@example.invalid"
	providerTestKey   = "sk-hd-v1-private-marker-fixture"
	providerPath      = "/api/providers/"
	chatPath          = providerPath + "chatgpt/"
)

func privateMarker(b byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

func providerTestAddress() string {
	q := url.Values{
		"agent_name_hint":   {"Sleipnir"},
		"client_id":         {"dynamic_agent_client"},
		"ext_agent_host_id": {"urn:uuid:12345678-1234-4abc-8567-123456abcdef"},
		"response_type":     {"code"},
		"resource":          {"https://api.openai.com/v1"},
		"scope":             {"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"},
		"redirect_uri":      {"http://127.0.0.1:18080/auth/callback"},
		"state":             {privateMarker(1)}, "nonce": {privateMarker(2)},
		"code_challenge": {privateMarker(3)}, "code_challenge_method": {"S256"},
	}
	return "https://auth.openai.com/api/accounts/authorize?" + q.Encode()
}

func providerTestCallback() string {
	return "/auth/callback?client_id=fixture&state=" + privateMarker(1) + "&code=private-marker"
}

func providerTestBrowserReturn() string {
	return providerTestCallback() + "&scope=chatgpt.tokens.use.direct+email+offline_access+openid+profile+resource.invoke"
}

// There is no issuer, account or subprocess. The test only exchanges synthetic
// challenges with the HTTP controller and writes to a throwaway private store.
func syntheticSignIn(ctx context.Context, port int, p providerlogin.Prompts) error {
	fail := errors.New("private-marker")
	if port != 18080 {
		return fail
	}
	callback, err := p.Authorize(providerTestAddress())
	if err != nil || callback != "http://127.0.0.1:18080"+providerTestCallback() {
		return fail
	}
	email, err := p.Confirm()
	if err != nil || ctx.Err() != nil || email != providerTestEmail {
		return fail
	}
	dir, err := os.MkdirTemp("", "argus-synthetic-profile-*")
	if err != nil {
		return fail
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "chatgpt.json")
	raw := `{"version":1,"host_id":"synthetic","client_id":"fixture","subject":"private-marker","email":"private-marker@example.invalid","saved_at":"2025-01-01T00:00:00Z","access_token":"private-marker","expires_at_ms":1735693200000,"refresh_token":"private-marker","id_token":"private-marker","scopes":["read"]}`
	if os.WriteFile(file, []byte(raw), 0600) != nil {
		return fail
	}
	return p.Install(file)
}

func managedTestConsole(t *testing.T) (*githubConsole, *http.Cookie) {
	c := engineConfig(t)
	c.ManagedProviders = true
	dir := filepath.Join(filepath.Dir(c.State), "providers")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	c.Review.HeimdallmKey = filepath.Join(dir, "heimdallm.key")
	f := engineConsole(t, c, syntheticProbes())
	h, err := f.s.Admin(providerTestToken)
	if err != nil {
		t.Fatal(err)
	}
	f.api = h
	f.s.providers.login = syntheticSignIn
	f.s.providers.verify = func(_ context.Context, key string) error {
		if key != providerTestKey {
			return keycheck.ErrRejected
		}
		return nil
	}
	return f, providerTestSession(t, f)
}

func providerTestSession(t *testing.T, f *githubConsole) *http.Cookie {
	t.Helper()
	req := historyRequest("POST", "/api/login", []byte(`{"token":"`+providerTestToken+`"}`), nil)
	return historyCheck(t, f.api, req, 200).Result().Cookies()[0]
}

func providerCall(t *testing.T, f *githubConsole, cookie *http.Cookie, path string, payload map[string]string, code int) *httptest.ResponseRecorder {
	t.Helper()
	verb := "GET"
	var data []byte
	if payload != nil {
		verb = "POST"
		data, _ = json.Marshal(payload)
	}
	w := historyCheck(t, f.api, historyRequest(verb, path, data, cookie), code)
	for _, secret := range []string{privateMarker(1), privateMarker(2), privateMarker(3), "auth.openai.com", providerTestToken, filepath.Dir(f.cfg.State)} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("private sign-in data in response")
		}
	}
	return w
}

func providerViewFor(t *testing.T, f *githubConsole, c *http.Cookie) providerSetupView {
	t.Helper()
	w := providerCall(t, f, c, "/api/state", nil, 200)
	var view struct {
		System struct{ ProviderSetup providerSetupView }
	}
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || !view.System.ProviderSetup.Managed || view.System.ProviderSetup.Revision == "" {
		t.Fatal("no managed provider state")
	}
	return view.System.ProviderSetup
}

func providerWait(t *testing.T, f *githubConsole, c *http.Cookie, phase string) providerSetupView {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for {
		v := providerViewFor(t, f, c)
		if v.Phase == phase {
			return v
		}
		if time.Now().After(until) {
			t.Fatalf("got %q, waiting for %q", v.Phase, phase)
		}
		time.Sleep(time.Millisecond)
	}
}

func providerRedirect(t *testing.T, f *githubConsole, path, host string) {
	t.Helper()
	req := historyRequest("GET", path, nil, nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if host != "" {
		req.Host = host
	}
	w := historyCheck(t, f.api, req, 303)
	if w.Body.Len() != 0 || w.Header().Get("Location") != "/auth/received" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("unsafe callback response")
	}
}

func TestManagedProviderBrowser(t *testing.T) {
	f, c := managedTestConsole(t)
	other := providerTestSession(t, f)
	initial := providerViewFor(t, f, c)
	if initial.Phase != "idle" || initial.ChatGPT || initial.Heimdallm || initial.Busy {
		t.Fatal("unexpected startup")
	}
	start := map[string]string{"revision": initial.Revision}
	providerCall(t, f, nil, chatPath+"start", start, 401)
	providerCall(t, f, c, chatPath+"start", map[string]string{"revision": "stale"}, 409)
	providerCall(t, f, c, chatPath+"start", start, 200)
	v := providerWait(t, f, c, "authorize")
	if !v.Busy || v.FlowID == "" || v.ExpiresAt == nil || v.Revision == initial.Revision || !v.ExpiresAt.After(time.Now()) {
		t.Fatal("missing sign-in context")
	}
	foreign := providerViewFor(t, f, other)
	if foreign.Phase != "busy" || !foreign.Busy || foreign.FlowID != "" || foreign.ExpiresAt != nil {
		t.Fatal("foreign sign-in exposed")
	}
	save := map[string]string{"revision": v.Revision, "key": providerTestKey}
	providerCall(t, f, other, providerPath+"heimdallm/save", save, 409)
	providerCall(t, f, c, refreshPath, map[string]string{}, 409)
	providerCall(t, f, nil, chatPath+"open", nil, 401)
	providerCall(t, f, other, chatPath+"open", nil, 409)
	providerCall(t, f, c, chatPath+"open?attempt=1", nil, 409)
	historyCheck(t, f.api, historyRequest("HEAD", chatPath+"open", nil, c), 409)
	w := providerCall(t, f, c, chatPath+"open", nil, 303)
	if w.Body.Len() != 0 || w.Header().Get("Location") != providerTestAddress() || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("unsafe redirect")
	}
	confirm := map[string]string{"flowId": v.FlowID, "email": providerTestEmail}
	providerCall(t, f, c, chatPath+"confirm", confirm, 409)
	providerCall(t, f, other, chatPath+"cancel", map[string]string{"flowId": v.FlowID}, 409)
	providerRedirect(t, f, providerTestCallback(), "127.0.0.1:18081")
	providerRedirect(t, f, providerTestCallback()+"&code=second", "")
	providerRedirect(t, f, strings.Replace(providerTestCallback(), privateMarker(1), privateMarker(2), 1), "")
	providerRedirect(t, f, "/auth/callback?error=access_denied&state="+privateMarker(3), "")
	if state := providerViewFor(t, f, c); state.Phase != "authorize" {
		t.Fatal("unrelated callback ended sign-in")
	}
	providerRedirect(t, f, providerTestBrowserReturn(), "")
	providerWait(t, f, c, "confirm")
	providerRedirect(t, f, providerTestCallback(), "")
	w = providerCall(t, f, nil, "/auth/received", nil, 200)
	if !strings.Contains(w.Body.String(), "Return to Argus") || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("receipt")
	}
	providerWait(t, f, c, "confirm")
	providerCall(t, f, c, chatPath+"open", nil, 409)
	providerCall(t, f, other, chatPath+"confirm", confirm, 409)
	providerCall(t, f, c, chatPath+"confirm", map[string]string{"flowId": "old", "email": providerTestEmail}, 409)
	providerCall(t, f, c, chatPath+"confirm", map[string]string{"flowId": v.FlowID, "email": "private-marker"}, 400)
	providerCall(t, f, c, chatPath+"confirm", confirm, 200)
	providerCall(t, f, c, chatPath+"confirm", confirm, 409)
	final := providerWait(t, f, c, "complete")
	if !final.ChatGPT || final.Busy || final.FlowID != "" || final.Revision == v.Revision || !f.s.eval.snapshot().available {
		t.Fatal("confirmed profile unavailable")
	}
	if view := providerViewFor(t, f, other); view.Phase != "idle" || !view.ChatGPT {
		t.Fatal("foreign terminal status")
	}
	providerCall(t, f, c, chatPath+"disconnect", start, 409)
	providerCall(t, f, c, chatPath+"disconnect", map[string]string{"revision": final.Revision}, 200)
	if providerViewFor(t, f, c).ChatGPT || f.s.eval.snapshot().available {
		t.Fatal("local disconnect did not take effect")
	}
	providerRedirect(t, f, providerTestCallback(), "")
}

func TestManagedProviderAbort(t *testing.T) {
	for _, stop := range []string{"cancel", "logout", "deny", "mismatch", "timeout", "shutdown", "invalid redirect"} {
		t.Run(stop, func(t *testing.T) {
			f, c := managedTestConsole(t)
			if err := os.WriteFile(f.cfg.Review.ChatGPTFile, []byte("synthetic original"), 0600); err != nil {
				t.Fatal(err)
			}
			if stop == "invalid redirect" {
				f.s.providers.login = func(_ context.Context, _ int, p providerlogin.Prompts) error {
					_, err := p.Authorize("https://example.invalid/private-marker")
					return err
				}
			}
			rev := providerViewFor(t, f, c).Revision
			providerCall(t, f, c, chatPath+"start", map[string]string{"revision": rev}, 200)
			if stop == "invalid redirect" {
				providerWait(t, f, c, "failed")
				return
			}
			v := providerWait(t, f, c, "authorize")
			f.s.mu.Lock()
			op := f.s.providers.pending
			f.s.mu.Unlock()
			result := "failed"
			switch stop {
			case "cancel":
				providerCall(t, f, c, chatPath+"cancel", map[string]string{"flowId": "stale"}, 409)
				providerCall(t, f, c, chatPath+"cancel", map[string]string{"flowId": v.FlowID}, 200)
				result = "idle"
			case "logout":
				providerCall(t, f, c, "/api/logout", map[string]string{}, 200)
				c = providerTestSession(t, f)
				result = "idle"
			case "deny":
				providerRedirect(t, f, "/auth/callback?error=access_denied&state="+privateMarker(1), "")
			case "mismatch":
				providerRedirect(t, f, providerTestCallback(), "")
				providerWait(t, f, c, "confirm")
				providerCall(t, f, c, chatPath+"confirm", map[string]string{"flowId": v.FlowID, "email": "different@example.invalid"}, 200)
			case "timeout":
				op.cancel()
			case "shutdown":
				f.s.Close()
			}
			select {
			case <-op.done:
			case <-time.After(3 * time.Second):
				t.Fatal("sign-in did not stop")
			}
			if stop != "shutdown" {
				providerWait(t, f, c, result)
			}
			data, err := os.ReadFile(f.cfg.Review.ChatGPTFile)
			if err != nil || string(data) != "synthetic original" {
				t.Fatal("existing profile changed")
			}
		})
	}
}

func TestManagedProviderHeimdallm(t *testing.T) {
	f, c := managedTestConsole(t)
	const path = providerPath + "heimdallm/save"
	rev := func() string { return providerViewFor(t, f, c).Revision }
	in := map[string]string{"revision": rev(), "key": "invalid"}
	providerCall(t, f, c, path, in, 400)
	in["key"] = providerTestKey + "-rejected"
	providerCall(t, f, c, path, in, 422)
	if providerViewFor(t, f, c).Heimdallm {
		t.Fatal("rejected key installed")
	}
	in["key"] = providerTestKey
	providerCall(t, f, c, path, in, 409)
	in["revision"] = rev()
	providerCall(t, f, c, path, in, 200)
	if !providerViewFor(t, f, c).Heimdallm || !f.s.heimdallm || f.s.engine || f.s.eval.snapshot().available {
		t.Fatal("provider readiness mixed up")
	}
	in["revision"] = rev()
	f.s.providers.verify = func(context.Context, string) error { return keycheck.ErrUnavailable }
	in["key"] = providerTestKey + "-replacement"
	providerCall(t, f, c, path, in, 503)
	data, err := os.ReadFile(f.cfg.Review.HeimdallmKey)
	if err != nil || string(data) != providerTestKey {
		t.Fatal("verification failure replaced key")
	}
	f.s.checks.isolation = func(context.Context) error { return errors.New("private-marker") }
	providerCall(t, f, c, refreshPath, map[string]string{}, 503)
	if !providerViewFor(t, f, c).Heimdallm || f.s.heimdallm {
		t.Fatal("file and worker readiness conflated")
	}
	providerCall(t, f, c, providerPath+"unknown/disconnect", map[string]string{"revision": rev()}, 404)
	providerCall(t, f, c, providerPath+"heimdallm/disconnect", map[string]string{"revision": rev()}, 200)
	if providerViewFor(t, f, c).Heimdallm || f.s.heimdallm {
		t.Fatal("disconnect unavailable with failed probes")
	}
}

func TestManagedProviderSessionRevokedDuringCheck(t *testing.T) {
	f, c := managedTestConsole(t)
	checking := make(chan struct{})
	release := make(chan struct{})
	f.s.providers.verify = func(context.Context, string) error {
		close(checking)
		<-release
		return nil
	}
	data, _ := json.Marshal(map[string]string{"revision": providerViewFor(t, f, c).Revision, "key": providerTestKey})
	request := historyRequest("POST", providerPath+"heimdallm/save", data, c)
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.api.ServeHTTP(response, request)
	}()
	select {
	case <-checking:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("check not started")
	}
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if !providerViewFor(t, f, c).Busy {
		t.Fatal("active key check did not lock setup")
	}
	providerCall(t, f, c, "/api/logout", map[string]string{}, 200)
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("check did not finish")
	}
	if response.Code != 503 || strings.Contains(response.Body.String(), "private-marker") {
		t.Fatal("revoked check response")
	}
	if _, err := os.Lstat(f.cfg.Review.HeimdallmKey); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("saved after logout")
	}
}

func TestManagedProviderGuards(t *testing.T) {
	f, c := managedTestConsole(t)
	start := map[string]string{"revision": providerViewFor(t, f, c).Revision}
	original := f.s.providers.login
	f.s.providers.login = func(context.Context, int, providerlogin.Prompts) error { panic("unexpected login") }
	for _, host := range []string{"localhost:18080", "127.0.0.1:900", "[::1]:18080", "127.0.0.1"} {
		r := historyRequest("POST", "/api/login", []byte(`{"token":"`+providerTestToken+`"}`), nil)
		r.Host = host
		r.Header.Set("Origin", "http://"+host)
		cookie := historyCheck(t, f.api, r, 200).Result().Cookies()[0]
		payload, _ := json.Marshal(start)
		r = historyRequest("POST", chatPath+"start", payload, cookie)
		r.Host = host
		r.Header.Set("Origin", "http://"+host)
		historyCheck(t, f.api, r, 400)
	}
	f.s.eval.active = &evaluation{}
	providerCall(t, f, c, chatPath+"start", start, 409)
	f.s.eval.active = nil
	f.s.cfg.Live = false
	providerCall(t, f, c, chatPath+"start", start, 409)
	f.s.cfg.Live = true
	f.s.cfg.Review.FileOnly = false
	providerCall(t, f, c, chatPath+"start", start, 409)
	f.s.cfg.Review.FileOnly = true
	f.s.providers.login = original
	f.s.approvals["unused"] = permit{}
	f.s.eval.previews.remember(evaluationApproval{})
	providerCall(t, f, c, chatPath+"start", start, 200)
	providerWait(t, f, c, "authorize")
	f.s.mu.Lock()
	f.s.eval.mu.Lock()
	locked := f.s.eval.changing && len(f.s.eval.previews.open) == 0 && len(f.s.approvals) == 0 && !f.s.providerReady(nil)
	f.s.eval.mu.Unlock()
	f.s.mu.Unlock()
	if !locked {
		t.Fatal("provider change retained approvals")
	}
}
