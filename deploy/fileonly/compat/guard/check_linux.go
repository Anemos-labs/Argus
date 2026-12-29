// Package guard is compiled into the file-only Sleipnir build. It replaces
// only calls that cannot run with the launcher's strict syscall policy.
package guard

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

const (
	program = "/usr/local/bin/sleipnir"
	login   = "/run/argus-auth"
)

var errUnsafe = errors.New("file-only identity or permission check failed")

// Private accepts an already-private, regular file owned by this user. It
// never repairs or relaxes permissions, including on the error path.
func Private(info os.FileInfo, err error) error {
	if err != nil || info == nil || info.Mode() != 0o600 {
		return errUnsafe
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return errUnsafe
	}
	return nil
}

// Executable supplies the path for the Git guard. The launcher has already
// validated the root-owned inode, digest and argv[0]. No readlink is needed.
func Executable() (string, error) {
	if len(os.Args) == 0 || os.Args[0] != program {
		return "", errUnsafe
	}
	return program, nil
}

type sharedLock func(state, path string) (func(), error)

// LockLogin gives all isolated homes the same key for the upstream flock.
// Never attempt renewal when the real shared lock could not be acquired.
func LockLogin(path string, lock sharedLock) (func(), error) {
	return lockLogin(path, os.Getenv("HOME"), login, lock)
}

func lockLogin(path, home, dir string, lock sharedLock) (func(), error) {
	link := filepath.Join(home, ".sleipnir")
	if !filepath.IsAbs(home) || path != filepath.Join(link, "chatgpt.json") {
		return nil, errUnsafe
	}
	alias, err := os.Stat(link)
	if err != nil {
		return nil, errUnsafe
	}
	target, err := os.Lstat(dir)
	if err != nil || !target.IsDir() || target.Mode().Perm() != 0o700 || !os.SameFile(alias, target) {
		return nil, errUnsafe
	}
	key := filepath.Join(dir, "chatgpt.json")
	if err := Private(os.Lstat(key)); err != nil {
		return nil, err
	}
	unlock, err := lock(dir, key)
	if err != nil {
		// On a filesystem or timeout error, SharedWriteLock can return an
		// in-process fallback which must be released even on failure.
		if unlock != nil {
			unlock()
		}
		return nil, err
	}
	if unlock == nil {
		return nil, errUnsafe
	}
	return unlock, nil
}
