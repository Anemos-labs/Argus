// Package providerstore installs service-managed credentials in dedicated
// private directories. It has no readback API and never opens installed
// credentials for reading. Callers must quiesce native provider writers
// before replacing or disconnecting their login.
package providerstore

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/anemos-labs/argus/internal/harness"
)

const (
	profileName = "chatgpt.json"
	keyName     = "heimdallm.key"
)

var (
	// ErrInvalidKey signals invalid operator input independently of storage failures.
	ErrInvalidKey = errors.New("invalid provider credential")
	errStore      = errors.New("private provider storage is unavailable")
	errProfile    = errors.New("could not install the confirmed sign-in")
)

// Store serializes local writes. It retains directory identities, never
// credential material or open files. There is no Close requirement.
type Store struct {
	mu                 *sync.Mutex
	chatgpt, heimdallm target
}

func (Store) Format(w fmt.State, _ rune) { _, _ = io.WriteString(w, "[private provider storage]") }
func (Store) LogValue() slog.Value       { return slog.StringValue("[private provider storage]") }

type target struct {
	dir, name string
	identity  os.FileInfo
}

// Open requires two distinct, existing, service-owned 0700 directories.
// Managed destinations must be absent or owner-only 0600 regular files.
func Open(chatgptPath, heimdallmPath string) (*Store, error) {
	a, err := bind(chatgptPath, profileName)
	if err != nil {
		return nil, errStore
	}
	h, err := bind(heimdallmPath, keyName)
	if err != nil || os.SameFile(a.identity, h.identity) {
		return nil, errStore
	}
	return &Store{mu: new(sync.Mutex), chatgpt: a, heimdallm: h}, nil
}

// Present reports only safe, removable credential files. No contents are
// opened or returned, even when the runtime is unavailable.
func (s *Store) Present() (chatgpt, heimdallm bool) {
	if s == nil || s.mu == nil {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	present := func(t target) bool {
		root, err := t.open()
		if err != nil {
			return false
		}
		defer root.Close()
		fi, err := checkedFile(root, t.name)
		return err == nil && fi != nil
	}
	return present(s.chatgpt), present(s.heimdallm)
}

// SaveHeimdallm accepts the exact key-file syntax read by the harness.
// Optional trailing line endings are omitted from the managed copy.
func (s *Store) SaveHeimdallm(key string) error {
	if !harness.ValidHeimdallmKey([]byte(key)) {
		return ErrInvalidKey
	}
	if s == nil || s.mu == nil {
		return errStore
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heimdallm.change(func(f *os.File) error {
		_, err := f.WriteString(strings.TrimRight(key, "\r\n"))
		return err
	})
}

// InstallChatGPT accepts only the private, freshly confirmed native adapter
// output. The caller supplies a server-generated location and owns cleanup
// of the entire temporary home on every exit path.
func (s *Store) InstallChatGPT(profilePath string) error {
	if s == nil || s.mu == nil {
		return errStore
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	src, err := bind(profilePath, profileName)
	if err != nil || src.dir == s.chatgpt.dir || src.dir == s.heimdallm.dir ||
		os.SameFile(src.identity, s.chatgpt.identity) || os.SameFile(src.identity, s.heimdallm.identity) {
		return errProfile
	}
	data, err := src.readProfile()
	if err != nil {
		return errProfile
	}
	defer clear(data)
	return s.chatgpt.change(func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
}

// Disconnect removes only the named provider's local file. Repeating a
// successful disconnect is harmless. No remote token revocation is attempted.
func (s *Store) Disconnect(provider string) error {
	if s == nil || s.mu == nil {
		return errStore
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch provider {
	case "chatgpt":
		return s.chatgpt.change(nil)
	case "heimdallm":
		return s.heimdallm.change(nil)
	default:
		return errStore
	}
}

func bind(path, name string) (target, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != name {
		return target{}, errStore
	}
	t := target{dir: filepath.Dir(path), name: name}
	root, err := t.open()
	if err != nil {
		return target{}, errStore
	}
	defer root.Close()
	t.identity, err = root.Stat(".")
	if err != nil || !privateDir(t.identity) {
		return target{}, errStore
	}
	if _, err := checkedFile(root, name); err != nil {
		return target{}, errStore
	}
	return t, nil
}

func privateDir(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && info.Mode() == os.ModeDir|0o700
}

// Open each path component below its checked parent. os.Root alone would
// permit symlinks that point inside the root. Recheck bound identities on
// subsequent operations, so a replaced directory never inherits authority.
func (t target) open() (*os.Root, error) {
	const sep = string(filepath.Separator)
	root, err := os.OpenRoot(sep)
	if err != nil {
		return nil, errStore
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(t.dir, sep), sep) {
		want, err := root.Lstat(part)
		if err != nil || !want.IsDir() {
			root.Close()
			return nil, errStore
		}
		next, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, errStore
		}
		root = next
		if got, err := root.Stat("."); err != nil || !os.SameFile(want, got) {
			root.Close()
			return nil, errStore
		}
	}
	dir, err := root.Stat(".")
	if err != nil || !privateDir(dir) || t.identity != nil && !os.SameFile(dir, t.identity) {
		root.Close()
		return nil, errStore
	}
	return root, nil
}

func privateFile(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1 && info.Mode() == 0o600
}

// Missing is distinct from an unsafe entry, even for disconnect.
func checkedFile(root *os.Root, name string) (os.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !privateFile(info) {
		return nil, errStore
	}
	return info, nil
}

func unchanged(root *os.Root, name string, want os.FileInfo) bool {
	now, err := checkedFile(root, name)
	if err != nil || now == nil || want == nil {
		return err == nil && now == nil && want == nil
	}
	return os.SameFile(want, now) && want.Size() == now.Size() && want.ModTime().Equal(now.ModTime())
}

// change publishes a complete replacement or removes the selected file when
// write is nil. No pathname derived from an HTTP value reaches this helper.
func (t target) change(write func(*os.File) error) error {
	root, err := t.open()
	if err != nil {
		return errStore
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return errStore
	}
	defer dir.Close()
	if syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errStore
	}
	old, err := checkedFile(root, t.name)
	if err != nil {
		return errStore
	}
	if write == nil {
		if old == nil {
			return nil
		}
		if dir.Sync() != nil || !unchanged(root, t.name, old) || root.Remove(t.name) != nil || dir.Sync() != nil {
			return errStore
		}
		return nil
	}

	// Keep staging files compatible with the harness's strict login directory
	// inventory. A private random sibling permits atomic publication.
	prefix := ".provider-"
	if t.name == profileName {
		prefix = ".chatgpt-"
	}
	tmp := prefix + rand.Text() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return errStore
	}
	published := false
	defer func() {
		if !published {
			_ = root.Remove(tmp)
		}
	}()
	staged, err := stage(f, write)
	// Refuse a directory that does not support durable metadata updates
	// before publishing anything under the managed name.
	if err != nil || dir.Sync() != nil {
		return errStore
	}
	// Recheck the destination and private directory after writing. A native
	// rotation or an unexpected replacement must leave that newer file intact.
	current, err := t.open()
	if err != nil {
		return errStore
	}
	defer current.Close()
	if !unchanged(root, tmp, staged) || !unchanged(root, t.name, old) || root.Rename(tmp, t.name) != nil {
		return errStore
	}
	published = true
	if dir.Sync() != nil {
		return errStore
	}
	return nil
}

func stage(f *os.File, write func(*os.File) error) (os.FileInfo, error) {
	if f.Chmod(0o600) != nil {
		f.Close()
		return nil, errStore
	}
	if info, err := f.Stat(); err != nil || !privateFile(info) || write(f) != nil || f.Sync() != nil {
		f.Close()
		return nil, errStore
	}
	info, err := f.Stat()
	if f.Close() != nil || err != nil || !privateFile(info) || info.Size() == 0 {
		return nil, errStore
	}
	return info, nil
}
