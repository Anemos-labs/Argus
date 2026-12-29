package providerlogin

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Pin the first-login fields used by the bundled chatgptauth adapter. The
// helper starts with an empty profile, so no login hint or prior registered
// client ID can be part of its request.
const (
	issuer       = "https://auth.openai.com"
	authorizeURL = issuer + "/api/accounts/authorize"
	dynamicID    = "dynamic_agent_client"
	scopes       = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	maxURLBytes  = 8192
)

var (
	errAddress = errors.New("provider login address rejected")
	hostID     = regexp.MustCompile(`^urn:uuid:[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
	clientID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
	code       = regexp.MustCompile(`^[A-Za-z0-9_~.+/=-]+$`)
	denial     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,79}$`)
)

func validPort(port int) bool { return port >= 1024 && port <= 65535 }

func callbackURL(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/auth/callback"
}

// Match the whole literal endpoint before decoding any fields. No URL
// normalization, credentials, fragments, duplicate or escaped field names.
func query(raw, endpoint string, maxFields int) map[string]string {
	if len(raw) > maxURLBytes || strings.ContainsAny(raw, "#;\\") {
		return nil
	}
	for i := range len(raw) {
		if raw[i] < '!' || raw[i] > '~' {
			return nil
		}
	}
	base, suffix, ok := strings.Cut(raw, "?")
	if !ok || base != endpoint {
		return nil
	}
	fields := make(map[string]string, maxFields)
	for item := range strings.SplitSeq(suffix, "&") {
		key, value, ok := strings.Cut(item, "=")
		if !ok || key == "" || strings.Contains(key, "%") || fields[key] != "" || len(fields) >= maxFields {
			return nil
		}
		decoded, err := url.QueryUnescape(value)
		if err != nil || decoded == "" {
			return nil
		}
		fields[key] = decoded
	}
	return fields
}

func randomField(value string) bool {
	if len(value) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(b) == 32
}

// ValidateAuthorization returns the state of a fresh authorization request.
// Errors never include the address, its fields or lower-level diagnostics.
func ValidateAuthorization(raw string, port int) (state string, err error) {
	q := query(raw, authorizeURL, 11)
	if !validPort(port) || len(q) != 11 || q["client_id"] != dynamicID || q["response_type"] != "code" ||
		q["scope"] != scopes || q["resource"] != "https://api.openai.com/v1" || q["redirect_uri"] != callbackURL(port) ||
		q["agent_name_hint"] != "Sleipnir" || !hostID.MatchString(q["ext_agent_host_id"]) ||
		q["code_challenge_method"] != "S256" || !randomField(q["code_challenge"]) ||
		!randomField(q["state"]) || !randomField(q["nonce"]) || q["state"] == q["nonce"] ||
		q["state"] == q["code_challenge"] || q["nonce"] == q["code_challenge"] {
		return "", errAddress
	}
	return q["state"], nil
}

// BrowserCallback accepts OpenAI's optional scope echo on a new registration.
// Only the token response establishes grants. Remove the echo before passing
// the answer through the narrower adapter protocol, keeping all other fields
// byte-for-byte intact.
func BrowserCallback(raw string, port int, state string) (string, error) {
	base := callbackURL(port)
	q := query(raw, base, 5)
	if q == nil {
		return "", errAddress
	}
	if echo, present := q["scope"]; present {
		if len(echo) > len(scopes) {
			return "", errAddress
		}
		allowed := make(map[string]bool)
		for scope := range strings.SplitSeq(scopes, " ") {
			allowed[scope] = true
		}
		for scope := range strings.SplitSeq(echo, " ") {
			if !allowed[scope] {
				return "", errAddress
			}
			delete(allowed, scope)
		}
		parts := make([]string, 0, len(q)-1)
		for item := range strings.SplitSeq(raw[len(base)+1:], "&") {
			if !strings.HasPrefix(item, "scope=") {
				parts = append(parts, item)
			}
		}
		raw = base + "?" + strings.Join(parts, "&")
	}
	if err := ValidateCallback(raw, port, state); err != nil {
		return "", err
	}
	return raw, nil
}

// ValidateCallback binds the adapter's one-time answer to the expected
// loopback endpoint, client registration and authorization challenge.
func ValidateCallback(raw string, port int, state string) error {
	q := query(raw, callbackURL(port), 4)
	if !validPort(port) || !randomField(state) || len(q) < 3 || len(q) == 4 && q["iss"] != issuer ||
		subtle.ConstantTimeCompare([]byte(q["state"]), []byte(state)) != 1 ||
		!clientID.MatchString(q["client_id"]) || q["client_id"] == dynamicID ||
		len(q["code"]) > 4096 || !code.MatchString(q["code"]) {
		return errAddress
	}
	return nil
}

// DeniedCallback recognizes a refusal for this attempt only. It never
// returns the provider's explanation, opens a link, or passes a denial to
// the adapter. Unrelated and malformed callbacks must not end a sign-in.
func DeniedCallback(raw string, port int, state string) bool {
	q := query(raw, callbackURL(port), 5)
	if !validPort(port) || !randomField(state) || !denial.MatchString(q["error"]) ||
		subtle.ConstantTimeCompare([]byte(q["state"]), []byte(state)) != 1 {
		return false
	}
	for key, value := range q {
		switch key {
		case "error", "state":
		case "iss":
			if value != issuer {
				return false
			}
		case "error_description":
			if len(value) > 512 || strings.ContainsAny(value, "\"\\") {
				return false
			}
			for i := range len(value) {
				if value[i] < ' ' || value[i] > '~' {
					return false
				}
			}
		case "error_uri":
			if len(value) > 1024 || !strings.HasPrefix(value, issuer+"/") || strings.ContainsAny(value, " #\\") {
				return false
			}
			if _, err := url.ParseRequestURI(value); err != nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}
