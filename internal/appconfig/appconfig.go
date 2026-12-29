// Package appconfig stores GitHub App credentials entered in the admin UI.
// The supplied directory must be private to the service, separate from its
// public assets, working trees, and all agent or sandbox mounts.
package appconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/github"
)

// Input is a write-only admin request. JSON responses expose only AppID.
type Input struct {
	AppID           int64  `json:"appId"`
	PrivateKey      string `json:"privateKey"`
	WebhookSecret   string `json:"webhookSecret"`
	WebhookDisabled bool   `json:"webhookDisabled,omitempty"`
}

func (in Input) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		AppID int64 `json:"appId"`
	}{in.AppID})
}

func (Input) Format(w fmt.State, _ rune) { _, _ = io.WriteString(w, "[GitHub App credentials]") }
func (Input) LogValue() slog.Value       { return slog.StringValue("[GitHub App credentials]") }

// Validate checks the credentials locally. Only the operator's configuration
// supplies the API URL. This does not verify registration with GitHub.
func (in Input) Validate(apiURL string) (*github.App, error) {
	if in.AppID <= 0 {
		return nil, errors.New("enter a positive GitHub App ID")
	}
	secret := in.WebhookSecret
	if len(secret) < 32 || len(secret) > 512 || !utf8.ValidString(secret) ||
		strings.TrimSpace(secret) != secret || strings.IndexFunc(secret, unicode.IsControl) >= 0 {
		return nil, errors.New("use a webhook secret of 32–512 bytes without surrounding whitespace or control characters")
	}
	if len(in.PrivateKey) > 16<<10 || !utf8.ValidString(in.PrivateKey) {
		return nil, errKey
	}
	app, err := github.NewApp(in.AppID, []byte(in.PrivateKey), apiURL)
	if err != nil {
		return nil, errors.New("invalid GitHub App RSA private key or API URL")
	}
	if app.Key.N.BitLen() < 2048 || app.Key.Validate() != nil {
		return nil, errKey
	}
	return app, nil
}

const (
	fileName = "github-app.json"
	version  = 1
	maxFile  = 64 << 10
)

var (
	errKey  = errors.New("enter one unencrypted PEM RSA private key of at least 2048 bits")
	errDir  = errors.New("GitHub App credentials require a private directory with mode 0700")
	errRead = errors.New("cannot read the private GitHub App credentials file")
	errSave = errors.New("cannot save GitHub App credentials")
)

// This type without Input's redacting methods is used only on private disk.
type storedInput Input

type document struct {
	Version     int         `json:"version"`
	Credentials storedInput `json:"credentials"`
}

func privateRoot(dir string) (*os.Root, error) {
	if dir == "" {
		return nil, errDir
	}
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil, errDir
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errDir
	}
	if actual, err := root.Stat("."); err != nil || !os.SameFile(info, actual) {
		root.Close()
		return nil, errDir
	}
	return root, nil
}

func privateFile(info os.FileInfo) bool {
	return info.Mode() == 0o600 && info.Size() <= maxFile
}

// Load returns os.ErrNotExist only if the directory or file does not exist.
// A corrupt, unreadable or unsafe file must not look like an unconfigured app.
func Load(dir string) (Input, error) {
	root, err := privateRoot(dir)
	if err != nil {
		return Input{}, err
	}
	defer root.Close()
	info, err := root.Lstat(fileName)
	if errors.Is(err, os.ErrNotExist) {
		return Input{}, os.ErrNotExist
	}
	if err != nil || !privateFile(info) {
		return Input{}, errRead
	}
	f, err := root.Open(fileName)
	if err != nil {
		return Input{}, errRead
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !privateFile(info) {
		return Input{}, errRead
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(b) > maxFile || !utf8.Valid(b) {
		return Input{}, errRead
	}
	var doc document
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&doc) != nil || dec.Decode(new(any)) != io.EOF || doc.Version != version {
		return Input{}, errRead
	}
	in := Input(doc.Credentials)
	if _, err := in.Validate(""); err != nil {
		return Input{}, errRead
	}
	return in, nil
}

// Save atomically replaces the credentials. The disk copy is plaintext
// protected by the service's filesystem permissions. Use a private volume.
func Save(dir string, in Input) error {
	if _, err := in.Validate(""); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errDir
	}
	root, err := privateRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(fileName)
	if (err == nil && !privateFile(info)) || (err != nil && !errors.Is(err, os.ErrNotExist)) {
		return errSave
	}
	tmp := ".github-app-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errSave
	}
	defer root.Remove(tmp)
	doc := document{Version: version, Credentials: storedInput(in)}
	if err = f.Chmod(0o600); err == nil {
		err = json.NewEncoder(f).Encode(doc)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errSave
	}
	if err := root.Rename(tmp, fileName); err != nil {
		return errSave
	}
	d, err := root.Open(".")
	if err != nil {
		return errSave
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return errSave
	}
	return nil
}
