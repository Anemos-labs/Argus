package guard

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func privateDir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestPrivate(t *testing.T) {
	dir := t.TempDir()
	tmp, err := os.CreateTemp(dir, "fresh-*")
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Close()
	if Private(tmp.Stat()) != nil || Private(os.Lstat(tmp.Name())) != nil {
		t.Fatal("fresh mode 0600 tempfile rejected")
	}
	if err := tmp.Chmod(0o640); err != nil {
		t.Fatal(err)
	}
	if Private(tmp.Stat()) == nil || Private(os.Lstat(tmp.Name())) == nil {
		t.Fatal("group-readable tempfile admitted")
	}
	if err := tmp.Chmod(0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(tmp.Name(), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if Private(tmp.Stat()) == nil || Private(os.Lstat(dir)) == nil || Private(nil, os.ErrNotExist) == nil {
		t.Fatal("unsafe or missing tempfile admitted")
	}
	if _, err := Executable(); err == nil {
		t.Fatal("accepted unpinned argv[0]")
	}
}

func loginTree(t *testing.T) (string, []string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "login")
	privateDir(t, dir)
	privateDir(t, filepath.Join(dir, "locks"))
	if err := os.WriteFile(filepath.Join(dir, "chatgpt.json"), []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	homes := []string{filepath.Join(base, "home-a"), filepath.Join(base, "home-b")}
	for _, home := range homes {
		privateDir(t, home)
		if err := os.Symlink(dir, filepath.Join(home, ".sleipnir")); err != nil {
			t.Fatal(err)
		}
	}
	return dir, homes
}

func alias(home string) string { return filepath.Join(home, ".sleipnir", "chatgpt.json") }

func TestFailClosedLock(t *testing.T) {
	dir, homes := loginTree(t)
	home := homes[0]
	called, released := 0, 0
	fallback := func(state, key string) (func(), error) {
		called++
		if state != dir || key != filepath.Join(dir, "chatgpt.json") {
			t.Fatal("lock used a per-session path")
		}
		return func() { released++ }, syscall.EWOULDBLOCK
	}
	unlock, err := lockLogin(alias(home), home, dir, fallback)
	if unlock != nil || !errors.Is(err, syscall.EWOULDBLOCK) || called != 1 || released != 1 {
		t.Fatal("lock failure was ignored or leaked")
	}
	if _, err := lockLogin(alias(homes[1]), home, dir, fallback); err == nil || called != 1 {
		t.Fatal("accepted different home")
	}
	if _, err := lockLogin(alias(home), home, homes[1], fallback); err == nil || called != 1 {
		t.Fatal("accepted unrelated login")
	}
	if err := os.Chmod(filepath.Join(dir, "chatgpt.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lockLogin(alias(home), home, dir, fallback); err == nil || called != 1 {
		t.Fatal("accepted unsafe login permissions")
	}
}

// Model v1.22.2's hashed lock filename and nonblocking flock. Never call the
// provider or operate on anything besides the test's temporary directory.
func tryLock(dir, key string) (func(), error) {
	hash := sha256.Sum256([]byte(key))
	name := filepath.Join(dir, "locks", fmt.Sprintf("%x.lock", hash[:12]))
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

func TestLockProcess(t *testing.T) {
	dir, home, want := os.Getenv("LOCK_TEST_DIR"), os.Getenv("LOCK_TEST_HOME"), os.Getenv("LOCK_TEST_WANT")
	if dir == "" || home == "" || want == "" {
		t.Skip("subprocess only")
	}
	unlock, err := lockLogin(alias(home), home, dir, tryLock)
	if unlock != nil {
		unlock()
	}
	switch want {
	case "blocked":
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Fatalf("expected held lock, got %v", err)
		}
	case "acquired":
		if err != nil || unlock == nil {
			t.Fatal("failed to acquire released lock")
		}
	default:
		t.Fatal("invalid lock test")
	}
}

func TestCrossProcessLock(t *testing.T) {
	dir, homes := loginTree(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inOtherHome := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, self, "-test.run=^TestLockProcess$")
		cmd.Env = []string{"LOCK_TEST_DIR=" + dir, "LOCK_TEST_HOME=" + homes[1], "LOCK_TEST_WANT=" + want}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("second process: %v %s", err, out)
		}
	}
	unlock, err := lockLogin(alias(homes[0]), homes[0], dir, tryLock)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer unlock()
		inOtherHome("blocked")
	}()
	inOtherHome("acquired")
}
