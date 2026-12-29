package harness

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func testAuth(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "chatgpt.json")
	if err := os.WriteFile(token, []byte("offline fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("  {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestPrivateHomesShareRenewalsOnly(t *testing.T) {
	auth := testAuth(t)
	if err := os.Remove(filepath.Join(filepath.Dir(auth), "config.json")); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	a, err := NewHome(parent, auth)
	if err != nil {
		t.Fatal(err)
	}
	authDir := filepath.Dir(auth)
	if err := os.Mkdir(filepath.Join(authDir, "locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Simulate Sleipnir's atomic file replacement mid-way through another run.
	next := filepath.Join(a, ".sleipnir", ".chatgpt-renewal.tmp")
	if err := os.WriteFile(next, []byte("synthetic replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := NewHome(parent, auth)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("homes should be isolated")
	}
	if err := os.Rename(next, filepath.Join(a, ".sleipnir", "chatgpt.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a, "state", "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b, "state", "a")); !os.IsNotExist(err) {
		t.Fatal("state visible between trials")
	}
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(b, ".sleipnir", "chatgpt.json"))
	if err != nil || info.Size() != int64(len("synthetic replacement")) {
		t.Fatal("renewal did not propagate across homes")
	}
	if err := os.RemoveAll(b); err != nil {
		t.Fatal(err)
	}
	if err := CheckAuth(auth); err != nil {
		t.Fatal("cleanup removed the source login")
	}
}

func TestEnvironmentAllowlist(t *testing.T) {
	for _, key := range []string{"GITHUB_TOKEN", "GH_TOKEN", "GITHUB_APP_PRIVATE_KEY", "OPENAI_API_KEY", "HOME",
		"REVIEWER_ADMIN_TOKEN", "GIT_CONFIG_COUNT", "SLEIPNIR_MODEL", "TMPDIR", "PATH", "SLEIPNIR_HOME", "HTTP_PROXY", "NO_PROXY"} {
		t.Setenv(key, "forbidden")
	}
	t.Setenv("DOCKER_HOST", "unix:///run/argus/docker.sock")
	t.Setenv("HTTPS_PROXY", "http://proxy.example:8080")
	env := Env("/tmp/isolated")
	if strings.Contains(strings.Join(env, "\n"), "forbidden") {
		t.Fatal("inherited untrusted values")
	}
	for _, required := range []string{"HOME=/tmp/isolated", "SLEIPNIR_HOME=/tmp/isolated/state", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "DOCKER_HOST=unix:///run/argus/docker.sock", "HTTPS_PROXY=http://proxy.example:8080"} {
		if !slices.Contains(env, required) {
			t.Fatalf("missing %s", required)
		}
	}
}

func TestRejectSharedOrOverridingHomes(t *testing.T) {
	for name, change := range map[string]func(string, string) error{
		"missing":    func(path, _ string) error { return os.Remove(path) },
		"empty":      func(path, _ string) error { return os.Truncate(path, 0) },
		"public":     func(path, _ string) error { return os.Chmod(path, 0o644) },
		"shared dir": func(path, _ string) error { return os.Chmod(filepath.Dir(path), 0o750) },
		"extra config": func(path, _ string) error {
			return os.WriteFile(filepath.Join(filepath.Dir(path), "auth.json"), nil, 0o600)
		},
		"lock link":       func(path, _ string) error { return os.Symlink(t.TempDir(), filepath.Join(filepath.Dir(path), "locks")) },
		"nonempty config": func(_, cfg string) error { return os.WriteFile(cfg, []byte(`{"plugins":{}}`), 0600) },
		"extra role": func(_, cfg string) error {
			return os.WriteFile(cfg, []byte(`{"models":{"roles":{"fallback":"other"}}}`), 0o600)
		},
		"duplicate key": func(_, cfg string) error {
			return os.WriteFile(cfg, []byte(`{"a":{},"a":{}}`), 0o600)
		},
		"credential link": func(path, cfg string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Symlink(cfg, path)
		},
		"config link": func(path, cfg string) error {
			if err := os.Remove(cfg); err != nil {
				return err
			}
			return os.Symlink(path, cfg)
		},
	} {
		t.Run(name, func(t *testing.T) {
			token := testAuth(t)
			if err := change(token, filepath.Join(filepath.Dir(token), "config.json")); err != nil {
				t.Fatal(err)
			}
			if home, err := NewHome(t.TempDir(), token); err == nil || home != "" {
				t.Fatalf("accepted unsafe profile %s", name)
			}
		})
	}
	for _, path := range []string{"", "./chatgpt.json", "/sample/../chatgpt.json", "/sample/credentials.json"} {
		if err := CheckAuth(path); err == nil {
			t.Fatalf("accepted invalid auth path %q", path)
		}
	}
}

func TestFreshCheckout(t *testing.T) {
	dir := t.TempDir()
	if CheckCheckout(dir) == nil {
		t.Fatal("accepted checkout without .git")
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CheckCheckout(dir); err != nil {
		t.Fatal(err)
	}
	reserved := filepath.Join(dir, ".sleipnir")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), reserved); err != nil {
		t.Fatal(err)
	}
	if CheckCheckout(dir) == nil {
		t.Fatal("accepted dangling state symlink")
	}
	if err := os.Remove(reserved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(reserved, 0o700); err != nil {
		t.Fatal(err)
	}
	if CheckCheckout(dir) == nil {
		t.Fatal("accepted project-provided state")
	}
}
