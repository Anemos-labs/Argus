package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// CheckCheckout is for a freshly checked-out disposable clone. Never let a PR
// pre-populate project settings or links to another working tree.
func CheckCheckout(dir string) error {
	for _, path := range []string{dir, filepath.Join(dir, ".git")} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return errors.New("Sleipnir requires a fresh standalone checkout")
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, ".sleipnir")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("refusing a checkout with pre-existing Sleipnir state")
	}
	return nil
}

// NewHome creates an isolated home and state directory outside the sandbox
// mounts. chatGPTFile must be a service-specific login, never the operator's
// general Sleipnir home. Caller must defer os.RemoveAll on the returned path.
//
// Sleipnir rotates login tokens by atomically replacing chatgpt.json and locks
// its resolved path across processes. Link the dedicated directory, never copy
// the token or link just the file (a rename would break a file symlink).
func NewHome(parent, chatGPTFile string) (string, error) {
	if err := CheckAuth(chatGPTFile); err != nil {
		return "", err
	}
	home, err := privateHome(parent)
	if err != nil {
		return "", err
	}
	if os.Symlink(filepath.Dir(chatGPTFile), filepath.Join(home, ".sleipnir")) != nil {
		_ = os.RemoveAll(home)
		return "", errors.New("cannot attach dedicated Sleipnir login")
	}
	return home, nil
}

func privateHome(parent string) (string, error) {
	home, err := os.MkdirTemp(parent, "argus-home-")
	if err != nil {
		return "", errors.New("cannot create isolated Sleipnir home")
	}
	abs, err := filepath.Abs(home)
	if err != nil || os.Mkdir(filepath.Join(abs, "state"), 0o700) != nil {
		_ = os.RemoveAll(home)
		return "", errors.New("cannot provision isolated Sleipnir home")
	}
	return abs, nil
}

// CheckAuth checks the dedicated directory and config only. The credential
// file itself is never opened by Argus. This cannot establish authentication,
// token freshness, quota, or which models a subscription can actually access.
func CheckAuth(chatGPTFile string) error {
	if !filepath.IsAbs(chatGPTFile) || filepath.Clean(chatGPTFile) != chatGPTFile || filepath.Base(chatGPTFile) != "chatgpt.json" {
		return errors.New("set an absolute path to the dedicated Sleipnir chatgpt.json")
	}
	dir := filepath.Dir(chatGPTFile)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return errors.New("Sleipnir login directory must be private (0700)")
	}
	if info, err := os.Lstat(chatGPTFile); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() == 0 {
		return errors.New("Sleipnir login must be a nonempty regular file (0600)")
	}
	f, err := os.Open(dir)
	if err != nil {
		return errors.New("cannot check Sleipnir login directory")
	}
	defer f.Close()
	entries, err := f.ReadDir(33)
	if err != nil || len(entries) > 32 {
		return errors.New("unexpected contents of Sleipnir login directory")
	}
	for _, e := range entries {
		switch {
		case e.Name() == "chatgpt.json", e.Name() == "config.json":
		case e.Name() == "locks" && e.IsDir():
		case strings.HasPrefix(e.Name(), ".chatgpt-") && strings.HasSuffix(e.Name(), ".tmp") && e.Type().IsRegular():
			// Another worker may be refreshing the login.
		default:
			return errors.New("use a dedicated Sleipnir login directory with no other settings")
		}
	}
	cfg := filepath.Join(dir, "config.json")
	if info, err := os.Lstat(cfg); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return errors.New("invalid dedicated Sleipnir config.json")
	}
	// Compare compacted JSON to reject additional keys, duplicate keys,
	// role overrides, fallback models and anything else enabling extensions.
	data, err := os.ReadFile(cfg)
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, data) != nil || compact.String() != "{}" {
		return errors.New("dedicated Sleipnir config.json must be an empty object")
	}
	return nil
}

// Env returns an allowlist for Sleipnir only. The operator can specify an
// isolated Docker daemon and HTTPS egress proxy. Webhook, App, GitHub and
// unrelated provider credentials are never passed to the process.
func Env(home string) []string {
	env := []string{
		"HOME=" + home,
		"SLEIPNIR_HOME=" + filepath.Join(home, "state"),
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0",
	}
	for _, name := range []string{"DOCKER_HOST", "HTTPS_PROXY"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}
