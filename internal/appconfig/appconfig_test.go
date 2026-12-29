package appconfig

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var exampleRSA = sync.OnceValues(func() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, 2048)
})

func fixture(t *testing.T) Input {
	t.Helper()
	key, err := exampleRSA()
	if err != nil {
		t.Fatal(err)
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return Input{AppID: 12345, PrivateKey: string(b), WebhookSecret: "synthetic-fixture-only-" + rand.Text()}
}

func credentialsDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "credentials")
}

func TestValidateAndRedact(t *testing.T) {
	in := fixture(t)
	app, err := in.Validate("")
	if err != nil || app.ID != in.AppID || app.API != "https://api.github.com" {
		t.Fatal("valid PKCS#1 key rejected")
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(app.Key)
	if err != nil {
		t.Fatal(err)
	}
	in.PrivateKey = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	in.WebhookSecret = strings.Repeat("x", 32)
	app, err = in.Validate("https://api.example.invalid/api/v3")
	if err != nil || app.API != "https://api.example.invalid/api/v3" {
		t.Fatal("valid PKCS#8 key rejected")
	}

	// The HTTP handler decodes the UI request into Input, which must be
	// safe even if accidentally sent to a response encoder or logger.
	raw, err := json.Marshal(map[string]any{"appId": in.AppID, "privateKey": in.PrivateKey, "webhookSecret": in.WebhookSecret})
	if err != nil {
		t.Fatal(err)
	}
	var decoded Input
	if json.Unmarshal(raw, &decoded) != nil || decoded != in {
		t.Fatal("input did not decode")
	}
	public, err := json.Marshal(in)
	if err != nil || string(public) != `{"appId":12345}` {
		t.Fatal("unexpected data in JSON")
	}
	var log bytes.Buffer
	fmt.Fprintf(&log, "%+v %#v %v %q", in, in, &in, in)
	slog.New(slog.NewTextHandler(&log, nil)).Info("test", "input", in)
	slog.New(slog.NewJSONHandler(&log, nil)).Info("test", "input", &in)
	if strings.Contains(log.String(), in.WebhookSecret) || strings.Contains(log.String(), "PRIVATE KEY") {
		t.Fatal("credentials exposed to logging")
	}
}

func TestRejectInvalidCredentials(t *testing.T) {
	in := fixture(t)
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	weakPEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(weak)}))
	for name, modify := range map[string]func(*Input){
		"zero id":           func(i *Input) { i.AppID = 0 },
		"negative id":       func(i *Input) { i.AppID = -1 },
		"short secret":      func(i *Input) { i.WebhookSecret = strings.Repeat("x", 31) },
		"long secret":       func(i *Input) { i.WebhookSecret = strings.Repeat("x", 513) },
		"trailing newline":  func(i *Input) { i.WebhookSecret += "\n" },
		"leading space":     func(i *Input) { i.WebhookSecret = " " + i.WebhookSecret },
		"control character": func(i *Input) { i.WebhookSecret += "\x00test" },
		"invalid utf8":      func(i *Input) { i.WebhookSecret += "\xff" },
		"short RSA key":     func(i *Input) { i.PrivateKey = weakPEM },
		"malformed PEM":     func(i *Input) { i.PrivateKey = i.WebhookSecret },
		"multiple keys":     func(i *Input) { i.PrivateKey += i.PrivateKey },
		"unexpected data":   func(i *Input) { i.PrivateKey += i.WebhookSecret },
		"long key":          func(i *Input) { i.PrivateKey += strings.Repeat(" ", 16<<10) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := in
			modify(&bad)
			app, err := bad.Validate("")
			if app != nil || err == nil || strings.Contains(err.Error(), in.WebhookSecret) ||
				strings.Contains(err.Error(), "-----BEGIN") {
				t.Fatal("expected safe validation error")
			}
			dir := credentialsDir(t)
			if Save(dir, bad) == nil {
				t.Fatal("saved invalid credentials")
			}
			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("invalid save touched disk")
			}
		})
	}
	if _, err := in.Validate("https://user:" + in.WebhookSecret + "@example.invalid"); err == nil || strings.Contains(err.Error(), in.WebhookSecret) {
		t.Fatal("expected safe URL error")
	}
}

func TestSaveAndRotate(t *testing.T) {
	dir := credentialsDir(t)
	if got, err := Load(dir); !errors.Is(err, os.ErrNotExist) || got != (Input{}) {
		t.Fatal("missing directory should mean unconfigured")
	}
	in := fixture(t)
	if err := Save(dir, in); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fileName)
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal("expected private directory")
	}
	first, err := os.Stat(path)
	if err != nil || first.Mode() != 0o600 {
		t.Fatal("expected private file")
	}
	if got, err := Load(dir); err != nil || got != in {
		t.Fatal("failed to load saved credentials")
	}
	update := in
	update.WebhookSecret = "updated-token-" + rand.Text()
	if err := Save(dir, update); err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(path)
	if err != nil || os.SameFile(first, second) || second.Mode() != 0o600 {
		t.Fatal("file did not change atomically")
	}
	if Save(dir, Input{}) == nil {
		t.Fatal("unexpected success on invalid rotation")
	}
	if got, err := Load(dir); err != nil || got != update {
		t.Fatal("failed update replaced good credentials")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != fileName {
		t.Fatal("unexpected temporary files")
	}
}

func TestRejectUnsafeStorage(t *testing.T) {
	in := fixture(t)
	dir := credentialsDir(t)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("absent file should mean unconfigured")
	}
	reject := func(dir string) {
		t.Helper()
		got, err := Load(dir)
		if err == nil || errors.Is(err, os.ErrNotExist) || got != (Input{}) {
			t.Fatal("unsafe storage silently accepted")
		}
		if err := Save(dir, in); err == nil {
			t.Fatal("wrote into unsafe storage")
		}
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	reject(dir)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, in); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fileName)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	reject(dir)
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	link := credentialsDir(t)
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("symlink unavailable")
	}
	reject(link)
	other := credentialsDir(t)
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(other, fileName)); err != nil {
		t.Fatal(err)
	}
	reject(other)
}

func TestRejectCorruptStorage(t *testing.T) {
	dir := credentialsDir(t)
	in := fixture(t)
	if err := Save(dir, in); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, fileName)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		"", "{", "null", `{"version":1}`, string(data) + "{}",
		strings.Replace(string(data), `"version":1`, `"version":2`, 1),
		strings.Repeat("x", maxFile+1), `{"` + in.WebhookSecret + `":true}`,
	} {
		if err := os.WriteFile(file, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(dir)
		if err == nil || errors.Is(err, os.ErrNotExist) || got != (Input{}) || strings.Contains(err.Error(), in.WebhookSecret) {
			t.Fatal("corrupt settings did not fail closed")
		}
	}
}

func TestReadersAlwaysSeeCompleteSettings(t *testing.T) {
	dir := credentialsDir(t)
	in := fixture(t)
	in.WebhookSecret = "synthetic secret for identifier " + strconv.FormatInt(in.AppID, 10)
	if err := Save(dir, in); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			next := in
			next.AppID += int64(i)
			next.WebhookSecret = "synthetic secret for identifier " + strconv.FormatInt(next.AppID, 10)
			if err := Save(dir, next); err != nil {
				t.Error(err)
			}
		})
		group.Go(func() {
			got, err := Load(dir)
			if err != nil || got.PrivateKey != in.PrivateKey ||
				got.WebhookSecret != "synthetic secret for identifier "+strconv.FormatInt(got.AppID, 10) {
				t.Error("inconsistent settings read")
			}
		})
	}
	group.Wait()
}
