package providerlogin

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

const (
	fixturePort = 32001
	fixtureAuth = "https://auth.openai.com/api/accounts/authorize"
)

func field(b byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

func fixtureRedirect(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/auth/callback"
}

func authorization(port int) url.Values {
	return url.Values{
		"client_id":             {"dynamic_agent_client"},
		"response_type":         {"code"},
		"redirect_uri":          {fixtureRedirect(port)},
		"scope":                 {"openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"},
		"resource":              {"https://api.openai.com/v1"},
		"state":                 {field(1)},
		"nonce":                 {field(2)},
		"code_challenge":        {field(3)},
		"code_challenge_method": {"S256"},
		"ext_agent_host_id":     {"urn:uuid:12345678-1234-4abc-8567-123456abcdef"},
		"agent_name_hint":       {"Sleipnir"},
	}
}

func callback(port int) url.Values {
	return url.Values{"state": {field(1)}, "client_id": {"client_fixture"}, "code": {"fixture-only"}}
}

func authAddress(port int) string { return fixtureAuth + "?" + authorization(port).Encode() }

func callbackAddress(port int) string {
	return fixtureRedirect(port) + "?" + callback(port).Encode()
}

func TestPinnedURLs(t *testing.T) {
	for _, port := range []int{-1, 0, 1, 1023, 1024, fixturePort, 65535, 65536} {
		state, err := ValidateAuthorization(authAddress(port), port)
		answerErr := ValidateCallback(callbackAddress(port), port, field(1))
		if port >= 1024 && port <= 65535 {
			if state != field(1) || err != nil || answerErr != nil ||
				ValidateCallback(callbackAddress(port)+"&iss=https%3A%2F%2Fauth.openai.com", port, state) != nil {
				t.Errorf("valid exchange rejected on port %d", port)
			}
		} else if state != "" || err != errAddress || answerErr != errAddress {
			t.Errorf("invalid port accepted or error exposed on port %d", port)
		}
	}
}

func TestRejectAuthorization(t *testing.T) {
	reject := func(raw string) {
		t.Helper()
		if state, err := ValidateAuthorization(raw, fixturePort); state != "" || err != errAddress {
			t.Error("expected rejected authorization with a redacted error")
		}
	}
	for _, base := range []string{
		"http://auth.openai.com/api/accounts/authorize", "https://auth.openai.com:443/api/accounts/authorize",
		"https://auth.openai.com/oauth/authorize", "https://auth.openai.com.invalid/api/accounts/authorize",
		"https://auth.openai.com@elsewhere.invalid/api/accounts/authorize",
		"https://nobody@auth.openai.com/api/accounts/authorize", "https://auth.openai.com/api/accounts/%61uthorize",
		fixtureAuth + "/", fixtureAuth + "#", fixtureAuth + "/..", " " + fixtureAuth,
	} {
		reject(base + "?" + authorization(fixturePort).Encode())
	}
	reject(authAddress(fixturePort + 1))
	for key := range authorization(fixturePort) {
		q := authorization(fixturePort)
		q.Add(key, q.Get(key))
		reject(fixtureAuth + "?" + q.Encode())
		q.Del(key)
		reject(fixtureAuth + "?" + q.Encode())
		q.Set(key, "")
		reject(fixtureAuth + "?" + q.Encode())
	}
	for key, value := range map[string]string{
		"state": field(2), "nonce": "short", "code_challenge": strings.Repeat("x", 43),
		"response_type": "token", "code_challenge_method": "plain", "scope": "openid",
		"resource": "https://elsewhere.invalid", "redirect_uri": "http://localhost:32001/auth/callback",
		"client_id": "previous-client", "login_hint": "person@example.invalid", "agent_name_hint": "other",
		"ext_agent_host_id": "urn:uuid:12345678-1234-0abc-8567-123456abcdef",
	} {
		q := authorization(fixturePort)
		q.Set(key, value)
		reject(fixtureAuth + "?" + q.Encode())
	}
	for _, suffix := range []string{"#", "#data", "&", "&unknown=1", " ", "\n", "%zz", strings.Repeat("x", maxURLBytes)} {
		reject(authAddress(fixturePort) + suffix)
	}
}

func TestRejectCallback(t *testing.T) {
	reject := func(raw string) {
		t.Helper()
		if err := ValidateCallback(raw, fixturePort, field(1)); err != errAddress {
			t.Error("expected rejected callback with a redacted error")
		}
	}
	for _, base := range []string{
		"http://localhost:32001/auth/callback", "http://[::1]:32001/auth/callback", "https://127.0.0.1:32001/auth/callback",
		"http://127.0.0.1:032001/auth/callback", "http://127.0.0.1:32001/%61uth/callback",
		"http://127.0.0.1:32001/auth//callback", "http://other@127.0.0.1:32001/auth/callback",
		"http://127.0.0.1:32001@other.invalid/auth/callback", fixtureRedirect(fixturePort + 1),
	} {
		reject(base + "?" + callback(fixturePort).Encode())
	}
	for key := range callback(fixturePort) {
		q := callback(fixturePort)
		q.Add(key, q.Get(key))
		reject(fixtureRedirect(fixturePort) + "?" + q.Encode())
		q.Del(key)
		reject(fixtureRedirect(fixturePort) + "?" + q.Encode())
	}
	for key, value := range map[string]string{
		"state": field(2), "iss": "https://other.invalid", "code": "bad\ncode", "client_id": "dynamic_agent_client",
		"error": "declined", "access_token": "fixture", "email": "person@example.invalid",
	} {
		q := callback(fixturePort)
		q.Set(key, value)
		reject(fixtureRedirect(fixturePort) + "?" + q.Encode())
	}
	for _, suffix := range []string{"#", "#note", "&", "&%73tate=other", "&iss=", "%zz", ";", "\r", "\x00", strings.Repeat("a", maxURLBytes)} {
		reject(callbackAddress(fixturePort) + suffix)
	}
	for _, state := range []string{"", "bogus", field(2)} {
		if ValidateCallback(callbackAddress(fixturePort), fixturePort, state) == nil {
			t.Error("mismatched state accepted")
		}
	}
}

func TestDeniedCallback(t *testing.T) {
	state := field(1)
	q := url.Values{"state": {state}, "error": {"access_denied"}}
	prefix := fixtureRedirect(fixturePort) + "?"
	bare := prefix + q.Encode()
	q.Set("error_description", "Operator declined the request.")
	q.Set("error_uri", "https://auth.openai.com/help")
	q.Set("iss", "https://auth.openai.com")
	for _, raw := range []string{bare, prefix + q.Encode()} {
		if !DeniedCallback(raw, fixturePort, state) || ValidateCallback(raw, fixturePort, state) == nil {
			t.Fatal("denial must be recognized separately from success")
		}
	}
	for _, raw := range []string{
		callbackAddress(fixturePort), "", prefix + "state=" + state, prefix + "error=denied",
		strings.Replace(bare, "127.0.0.1", "localhost", 1), bare + "#fragment",
		bare + "&state=" + state, bare + "&error=extra", bare + "&iss=https://other.invalid",
		bare + "&error_uri=http://auth.openai.com/a", bare + "&error_uri=https://auth.openai.com.invalid/a",
		bare + "&error_description=%0D%0A", bare + "&error_description=" + strings.Repeat("a", 513),
		bare + "&error_uri=https://auth.openai.com/" + strings.Repeat("a", 1025),
		bare + "&code=fixture", bare + "&client_id=synthetic", bare + "&email=x", bare + "&unknown=true",
		prefix + "state=" + state + "&error=two+words",
	} {
		if DeniedCallback(raw, fixturePort, state) {
			t.Error("unrelated or invalid answer canceled the attempt")
		}
	}
	if DeniedCallback(bare, fixturePort, field(2)) || DeniedCallback(bare, fixturePort+1, state) ||
		DeniedCallback(bare, 80, state) || DeniedCallback(bare, fixturePort, "") {
		t.Fatal("unmatched attempt canceled")
	}
}

func TestBrowserCallbackIgnoresOnlyDocumentedScopeEcho(t *testing.T) {
	const echo = "chatgpt.tokens.use.direct+email+offline_access+openid+profile+resource.invoke"
	prefix := fixtureRedirect(fixturePort) + "?code=fixture%2Bonly&"
	end := "state=" + field(1) + "&client_id=oaiapp_fixture"
	iss := "&iss=https%3A%2F%2Fauth.openai.com"
	for _, extra := range []string{"", iss} {
		for _, scope := range []string{"", "scope=" + echo + "&", "scope=" + strings.ReplaceAll(echo, "+", "%20") + "&", "scope=openid+email&"} {
			raw := prefix + scope + end + extra
			got, err := BrowserCallback(raw, fixturePort, field(1))
			if err != nil || got != prefix+end+extra || ValidateCallback(got, fixturePort, field(1)) != nil {
				t.Fatal("browser return did not reach the strict adapter intact")
			}
			if scope != "" && ValidateCallback(raw, fixturePort, field(1)) == nil {
				t.Fatal("adapter should not receive browser-only metadata")
			}
		}
	}
	base := prefix + "scope=" + echo + "&" + end
	for _, raw := range []string{
		base + "&state=" + field(1), base + "&iss=https://other.invalid", base + "&error=access_denied",
		base + "&scope=email", base + "&unexpected=value", base + "&code=test", base + "&client_id=again",
		prefix + end + "&scope=", prefix + end + "&sc%6fpe=email", prefix + end + "&scope=openid+openid",
		prefix + end + "&scope=unknown", prefix + end + "&scope=openid++email", prefix + end + "&scope=%00",
		prefix + end + "&scope=" + strings.Repeat("x", maxURLBytes), prefix + "scope=email&state=" + field(1),
		strings.Replace(base, field(1), field(2), 1), strings.Replace(base, "oaiapp_fixture", dynamicID, 1),
		strings.Replace(base, "32001", "32002", 1),
	} {
		if got, err := BrowserCallback(raw, fixturePort, field(1)); got != "" || err != errAddress {
			t.Error("invalid authorization response passed to adapter")
		}
	}
}
