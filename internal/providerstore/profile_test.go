package providerstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Generated stand-ins for the v1.22.2 connection fields. No usable login.
const syntheticProfile = `{
  "version": 1,
  "host_id": "synthetic-host",
  "client_id": "synthetic-client",
  "subject": "synthetic-person",
  "email": "synthetic@example.invalid",
  "name": "Generated Fixture",
  "saved_at": "2025-01-01T00:00:00.123Z",
  "access_token": "synthetic-access",
  "expires_at_ms": 1735693200000,
  "refresh_token": "synthetic-refresh",
  "id_token": "synthetic-id",
  "scopes": ["read", "offline"]
}
`

func TestProfileValidationBeforeReplacement(t *testing.T) {
	f := newFixture(t)
	put(t, f.chat, "synthetic-old")
	old := expectFile(t, f.chat, "synthetic-old")
	change := func(from, to string) string {
		t.Helper()
		s := strings.Replace(syntheticProfile, from, to, 1)
		if s == syntheticProfile {
			t.Fatal("bad generated mutation")
		}
		return s
	}
	for i, bad := range []string{
		"", "null", "{}", "[]", "{", `{"version":1}`, syntheticProfile + "{}",
		change(`"version": 1`, `"version": 2`), change(`"version": 1`, `"VERSION": 1`),
		change(`"version": 1`, `"version": 1, "version": 1`),
		change(`"subject":`, `"subject": "other", "subjec\u0074":`),
		change(`"access_token": "synthetic-access",`, ""), change("synthetic-access", " \t"),
		change("synthetic-host", ""), change("synthetic-client", "client with space"),
		change("synthetic-id", `bad\ninput`), change("synthetic-refresh", ""),
		change("2025-01-01T00:00:00.123Z", "invalid-date"), change("1735693200000", "null"),
		change("1735693200000", "-1"), change("1735693200000", "1"), change("1735693200000", "0.3"),
		change(`"name":`, `"other":`), change(`"Generated Fixture"`, `true`),
		change(`"email":`, `"email": null, "unused":`), change(`["read", "offline"]`, "null"),
		change(`"offline"`, `["extra"]`), change(`"offline"`, strings.Repeat(`"oversized",`, 256)+`"last"`),
		change("synthetic-access", "invalid\xff"), syntheticProfile + strings.Repeat(" ", maxProfile),
	} {
		put(t, f.source, bad)
		err := f.store.InstallChatGPT(f.source)
		if err == nil {
			t.Fatalf("accepted malformed profile %d", i)
		}
		denied(t, err)
		if !os.SameFile(old, expectFile(t, f.chat, "synthetic-old")) {
			t.Fatal("malformed input replaced the installed login")
		}
		expectOnly(t, f.chat, true)
	}
}

func TestProfileOriginIsolated(t *testing.T) {
	f := newFixture(t)
	denied(t, f.store.InstallChatGPT(f.source))
	source := filepath.Dir(f.source)
	put(t, f.source, syntheticProfile)
	put(t, f.chat, syntheticProfile)
	denied(t, f.store.InstallChatGPT(f.chat))
	nested := filepath.Join(filepath.Dir(f.key), profileName)
	put(t, nested, syntheticProfile)
	denied(t, f.store.InstallChatGPT(nested))
	for _, wrong := range []string{"", "chatgpt.json", source + "/./chatgpt.json", source + "/other.json"} {
		denied(t, f.store.InstallChatGPT(wrong))
	}
	if err := os.Chmod(source, 0o750); err != nil {
		t.Fatal(err)
	}
	denied(t, f.store.InstallChatGPT(f.source))
	expectFile(t, f.chat, syntheticProfile)
}

func TestOptionalProfileMetadata(t *testing.T) {
	minimal := syntheticProfile
	for _, field := range []string{
		`"email": "synthetic@example.invalid",`, `"name": "Generated Fixture",`, `,` + "\n" + `  "scopes": ["read", "offline"]`,
	} {
		minimal = strings.Replace(minimal, field, "", 1)
	}
	if !validProfile([]byte(minimal)) {
		t.Fatal("optional identity metadata or scopes were required")
	}
}
