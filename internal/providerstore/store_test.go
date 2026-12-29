package providerstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/anemos-labs/argus/internal/harness"
)

type fixture struct {
	store             *Store
	chat, key, source string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	base := t.TempDir()
	path := func(folder, name string) string {
		dir := filepath.Join(base, folder)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, name)
	}
	f := fixture{
		chat:   path("synthetic-private-one", profileName),
		key:    path("synthetic-private-two", keyName),
		source: path("synthetic-private-staging", profileName),
	}
	var err error
	if f.store, err = Open(f.chat, f.key); err != nil {
		t.Fatal(err)
	}
	return f
}

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func expectFile(t *testing.T, path, want string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !privateFile(info) {
		t.Fatal("expected private regular file")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatal("unexpected file contents")
	}
	return info
}

func expectOnly(t *testing.T, path string, present bool) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || present && (len(entries) != 1 || entries[0].Name() != filepath.Base(path)) ||
		!present && len(entries) != 0 {
		t.Fatal("unexpected entry or leftover temporary file")
	}
}

func denied(t *testing.T, err error) {
	t.Helper()
	if err != errStore && err != errProfile && err != ErrInvalidKey {
		t.Fatal("operation succeeded or exposed an unexpected error")
	}
	if errors.Unwrap(err) != nil || strings.ContainsAny(err.Error(), "/\\") {
		t.Fatal("provider storage exposed an underlying diagnostic")
	}
}

func TestInstallReplaceAndDisconnect(t *testing.T) {
	f := newFixture(t)
	expectOnly(t, f.chat, false)
	expectOnly(t, f.key, false)
	put(t, f.source, syntheticProfile)
	if err := f.store.InstallChatGPT(f.source); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveHeimdallm("synthetic-key\r\n"); err != nil {
		t.Fatal(err)
	}
	first := expectFile(t, f.chat, syntheticProfile)
	second := expectFile(t, f.key, "synthetic-key")
	if os.SameFile(first, expectFile(t, f.source, syntheticProfile)) {
		t.Fatal("adapter output and installed profile share an inode")
	}
	if harness.CheckAuth(f.chat) != nil || harness.CheckHeimdallmKey(f.key) != nil {
		t.Fatal("installed profile or key incompatible with the harness")
	}
	reopened, err := Open(f.chat, f.key)
	if err != nil {
		t.Fatal(err)
	}
	replacement := strings.Replace(syntheticProfile, "synthetic-access", "synthetic-next", 1)
	put(t, f.source, replacement)
	if err := reopened.InstallChatGPT(f.source); err != nil {
		t.Fatal(err)
	}
	if err := reopened.SaveHeimdallm("synthetic-replacement"); err != nil {
		t.Fatal(err)
	}
	if os.SameFile(first, expectFile(t, f.chat, replacement)) ||
		os.SameFile(second, expectFile(t, f.key, "synthetic-replacement")) {
		t.Fatal("replacement reused the previous file")
	}
	expectOnly(t, f.chat, true)
	expectOnly(t, f.key, true)
	for _, invalid := range []string{"", "ChatGPT", "heimdallm.key", "../chatgpt", "other"} {
		denied(t, reopened.Disconnect(invalid))
	}
	expectFile(t, f.chat, replacement)
	for range 2 {
		if err := reopened.Disconnect("chatgpt"); err != nil {
			t.Fatal(err)
		}
		expectOnly(t, f.chat, false)
		expectFile(t, f.key, "synthetic-replacement")
	}
	for range 2 {
		if err := reopened.Disconnect("heimdallm"); err != nil {
			t.Fatal(err)
		}
		expectOnly(t, f.key, false)
	}
	expectFile(t, f.source, replacement)
}

func TestKeyValidationAndRedaction(t *testing.T) {
	f := newFixture(t)
	for _, accepted := range []string{"!", "~", "synthetic-key!_~\r\n\n", strings.Repeat("s", 4096)} {
		if err := f.store.SaveHeimdallm(accepted); err != nil {
			t.Fatal(err)
		}
		expectFile(t, f.key, strings.TrimRight(accepted, "\r\n"))
	}
	for _, rejected := range []string{
		"", "\r\n", " ", "\t", " bad", "bad ", "synthetic\x00key", "break\ninside", "a\x7f", "é", "\xff",
		strings.Repeat("a", 4097), strings.Repeat("b", 4096) + "\n",
	} {
		err := f.store.SaveHeimdallm(rejected)
		if !errors.Is(err, ErrInvalidKey) {
			t.Fatal("expected operator validation failure")
		}
		denied(t, err)
		expectFile(t, f.key, strings.Repeat("s", 4096))
	}
	expectOnly(t, f.key, true)

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	logger.Info("test", "store", f.store)
	fmt.Fprintf(&logs, "%v %#v %+v", f.store, f.store, *f.store)
	if data, err := json.Marshal(f.store); err != nil || string(data) != "{}" {
		t.Fatal("store exposes details in JSON")
	}
	for _, marker := range []string{"synthetic", profileName, keyName, filepath.Dir(f.key)} {
		if strings.Contains(logs.String(), marker) {
			t.Fatal("store formatting exposed private data")
		}
	}
}

func TestOpenRequiresCanonicalDedicatedDirectories(t *testing.T) {
	f := newFixture(t)
	chatDir, keyDir := filepath.Dir(f.chat), filepath.Dir(f.key)
	alias := filepath.Join(filepath.Dir(chatDir), "alias")
	if err := os.Symlink(chatDir, alias); err != nil {
		t.Fatal(err)
	}
	parentAlias := filepath.Join(t.TempDir(), "parent")
	if err := os.Symlink(filepath.Dir(keyDir), parentAlias); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][2]string{
		{"", f.key}, {f.chat, ""}, {"./chatgpt.json", f.key}, {f.chat, "heimdallm.key"},
		{chatDir + "/./chatgpt.json", f.key}, {f.chat, keyDir + "//heimdallm.key"},
		{f.chat, filepath.Join(chatDir, keyName)}, {filepath.Join(keyDir, profileName), f.key},
		{filepath.Join(chatDir, "other.json"), f.key}, {f.chat, filepath.Join(keyDir, "other.key")},
		{filepath.Join(alias, profileName), f.key}, {f.chat, filepath.Join(parentAlias, filepath.Base(keyDir), keyName)},
		{filepath.Join(chatDir, "missing", profileName), f.key},
	} {
		s, err := Open(paths[0], paths[1])
		denied(t, err)
		if s != nil {
			t.Fatal("unsafe store returned")
		}
	}
	for _, mode := range []os.FileMode{0o750, 0o755, 0o500, 0o777} {
		if err := os.Chmod(keyDir, mode); err != nil {
			t.Fatal(err)
		}
		_, err := Open(f.chat, f.key)
		denied(t, err)
		denied(t, f.store.SaveHeimdallm("synthetic"))
		denied(t, f.store.Disconnect("heimdallm"))
	}
	if err := os.Chmod(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	expectOnly(t, f.key, false)
	expectOnly(t, f.chat, false)
}

func TestGuardEveryNamedFile(t *testing.T) {
	for _, kind := range []string{"symlink", "dangling", "hardlink", "group", "readonly", "directory", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			outside := filepath.Join(t.TempDir(), "untouched")
			put(t, outside, syntheticProfile)
			for _, path := range []string{f.source, f.chat, f.key} {
				var err error
				switch kind {
				case "symlink":
					err = os.Symlink(outside, path)
				case "dangling":
					err = os.Symlink("missing", path)
				case "hardlink":
					err = os.Link(outside, path)
				case "group":
					err = os.WriteFile(path, []byte(syntheticProfile), 0o600)
					if err == nil {
						err = os.Chmod(path, 0o640)
					}
				case "readonly":
					err = os.WriteFile(path, []byte(syntheticProfile), 0o400)
				case "directory":
					err = os.Mkdir(path, 0o700)
				case "fifo":
					err = syscall.Mkfifo(path, 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
				before, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				switch path {
				case f.source:
					denied(t, f.store.InstallChatGPT(f.source))
					expectOnly(t, f.chat, false)
				case f.chat:
					denied(t, f.store.InstallChatGPT(f.source))
					_, err = Open(f.chat, f.key)
					denied(t, err)
					denied(t, f.store.Disconnect("chatgpt"))
				case f.key:
					_, err = Open(f.chat, f.key)
					denied(t, err)
					denied(t, f.store.SaveHeimdallm("synthetic"))
					denied(t, f.store.Disconnect("heimdallm"))
				}
				if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) {
					t.Fatal("unsafe entry changed")
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if path == f.source {
					put(t, f.source, syntheticProfile)
				}
			}
			expectFile(t, outside, syntheticProfile)
		})
	}
}

func TestInterruptedChangesLeavePriorFileIntact(t *testing.T) {
	f := newFixture(t)
	put(t, f.key, "synthetic-old")
	prev := expectFile(t, f.key, "synthetic-old")
	for _, mode := range []string{"error", "empty", "closed", "changed-mode", "link"} {
		err := f.store.heimdallm.change(func(stage *os.File) error {
			if info, err := stage.Stat(); err != nil || !privateFile(info) {
				t.Fatal("temporary file is not private")
			}
			if mode == "empty" {
				return nil
			}
			if _, err := stage.WriteString("incomplete"); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "error":
				return fmt.Errorf("private-marker %s", f.key)
			case "closed":
				return stage.Close()
			case "changed-mode":
				return stage.Chmod(0o640)
			case "link":
				path := filepath.Join(filepath.Dir(f.key), filepath.Base(stage.Name()))
				return os.Link(path, filepath.Join(t.TempDir(), "another-link"))
			}
			return nil
		})
		denied(t, err)
		if !os.SameFile(prev, expectFile(t, f.key, "synthetic-old")) {
			t.Fatal("failed operation replaced the original")
		}
		expectOnly(t, f.key, true)
	}

	// A newer native writer takes precedence over a pending replacement.
	err := f.store.heimdallm.change(func(stage *os.File) error {
		if _, err := stage.WriteString("stale"); err != nil {
			t.Fatal(err)
		}
		next := filepath.Join(filepath.Dir(f.key), "incoming")
		put(t, next, "synthetic-new")
		if err := os.Rename(next, f.key); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	denied(t, err)
	expectFile(t, f.key, "synthetic-new")
	expectOnly(t, f.key, true)
}

func TestDirectoryReplacedDuringWrite(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Dir(f.key)
	put(t, f.key, "old")
	err := f.store.heimdallm.change(func(stage *os.File) error {
		if _, err := stage.WriteString("partial"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(dir, dir+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		put(t, f.key, "new")
		return nil
	})
	denied(t, err)
	denied(t, f.store.SaveHeimdallm("synthetic"))
	denied(t, f.store.Disconnect("heimdallm"))
	expectFile(t, f.key, "new")
	old := filepath.Join(dir+"-old", keyName)
	expectOnly(t, old, true)
	expectFile(t, old, "old")
}

func TestConcurrentSavesExposeOnlyCompleteFiles(t *testing.T) {
	f := newFixture(t)
	a, b := strings.Repeat("a", 4096), "b"
	if err := f.store.SaveHeimdallm(a); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			text := a
			if i%2 == 0 {
				text = b
			}
			if err := f.store.SaveHeimdallm(text); err != nil {
				t.Error("concurrent write failed")
			}
			raw, err := os.ReadFile(f.key)
			if err != nil || string(raw) != a && string(raw) != b {
				t.Error("concurrent read encountered partial contents")
			}
		})
	}
	wg.Wait()
	expectOnly(t, f.key, true)
}

type alternateOwner struct{ os.FileInfo }

func (info alternateOwner) Sys() any {
	stat := *info.FileInfo.Sys().(*syscall.Stat_t)
	stat.Uid++
	return &stat
}

func TestRejectUnownedAndLockedTargets(t *testing.T) {
	f := newFixture(t)
	put(t, f.key, "old")
	info := expectFile(t, f.key, "old")
	dir, err := os.Open(filepath.Dir(f.key))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	parent, err := dir.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !privateDir(parent) || privateDir(alternateOwner{parent}) || privateFile(alternateOwner{info}) {
		t.Fatal("owner mismatch was accepted")
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	denied(t, f.store.SaveHeimdallm("synthetic"))
	denied(t, f.store.Disconnect("heimdallm"))
	expectFile(t, f.key, "old")
	expectOnly(t, f.key, true)
	put(t, f.source, syntheticProfile)
	if err := f.store.InstallChatGPT(f.source); err != nil {
		t.Fatal("lock on one provider must leave the other provider available")
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveHeimdallm("next"); err != nil {
		t.Fatal("failed to acquire released lock")
	}
	expectFile(t, f.key, "next")
}

func TestUnboundStoreCannotMutate(t *testing.T) {
	for _, s := range []*Store{nil, {}} {
		denied(t, s.SaveHeimdallm("synthetic"))
		denied(t, s.InstallChatGPT(""))
		denied(t, s.Disconnect("heimdallm"))
	}
}
