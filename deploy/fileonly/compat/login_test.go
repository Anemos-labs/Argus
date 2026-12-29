package main

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Syntax-only fixture. Tests of the actual native code run in the pinned
// temporary module as part of the confined image build.
func fixtureLogin(t *testing.T, source string) (string, string) {
	t.Helper()
	root := t.TempDir()
	auth := filepath.Join(root, "internal", "chatgptauth")
	if os.MkdirAll(auth, 0o700) != nil || os.Mkdir(filepath.Join(root, "cmd"), 0o700) != nil {
		t.Fatal("cannot prepare login fixture")
	}
	path := filepath.Join(auth, "login.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, path
}

func TestLoginOverlayIsolation(t *testing.T) {
	changes := loginChanges()
	source := "package chatgptauth\n" + changes[0].from + "\n}\nfunc Login() {\n" +
		changes[1].from + "\n" + changes[2].from + "\n" + changes[3].from + "\n}\n}\n"
	dir, original := fixtureLogin(t, source)
	if err := installLogin(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(original); err != nil || string(got) != source {
		t.Fatal("ordinary native login source was modified")
	}
	var manifest struct{ Replace map[string]string }
	data, err := os.ReadFile(filepath.Join(dir, "argus-login.json"))
	if err != nil || json.Unmarshal(data, &manifest) != nil || len(manifest.Replace) != 4 {
		t.Fatal("unexpected overlay manifest")
	}
	for name, required := range map[string][]string{
		"internal/chatgptauth/login.go":            {"ArgusRedirectPort", "if port == 0", "if ln != nil"},
		"internal/chatgptauth/argus_login_test.go": {"TestArgusLoginReceiverSelection"},
		"cmd/argus-login/main.go":                  {"chatgptauth.Login(", "Paste:", "Confirm:", "io.Discard"},
		"cmd/argus-login/main_test.go":             {"TestArgusLoginExchange", "TestArgusLoginInputBoundaries", "TestArgusLoginProtocol"},
	} {
		relative := manifest.Replace[name]
		if !filepath.IsLocal(relative) || filepath.Dir(relative) != "_argus-login" {
			t.Fatal("login overlay references a file outside its stage")
		}
		body, err := os.ReadFile(filepath.Join(dir, relative))
		if err != nil || bytes.Contains(body, []byte("//go:build ignore")) {
			t.Fatal("missing or excluded overlay source")
		}
		if _, err := parser.ParseFile(token.NewFileSet(), name, body, parser.AllErrors); err != nil {
			t.Fatal(err)
		}
		for _, snippet := range required {
			if !bytes.Contains(body, []byte(snippet)) {
				t.Fatalf("missing login adapter contract in %s", name)
			}
		}
	}
	if !strings.Contains(notice, "argus-login") || !strings.Contains(notice, sum) {
		t.Fatal("incomplete package provenance")
	}
	if err := installLogin(dir); !os.IsExist(err) {
		t.Fatal("reused existing login overlay")
	}
	for _, edit := range changes {
		for _, text := range []string{strings.Replace(source, edit.from, "", 1), source + "\n" + edit.from} {
			broken, _ := fixtureLogin(t, text)
			if err := installLogin(broken); err == nil || !strings.Contains(err.Error(), "unexpected compatibility call site") {
				t.Fatal("accepted drift or duplicate upstream login call site")
			}
			if _, err := os.Stat(filepath.Join(broken, "argus-login.json")); !os.IsNotExist(err) {
				t.Fatal("published an incomplete overlay")
			}
		}
	}
}
