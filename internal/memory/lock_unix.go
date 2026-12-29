//go:build linux || darwin || freebsd || dragonfly || netbsd || openbsd

package memory

import (
	"errors"
	"os"
	"syscall"
)

func lockDirectory(dir *os.File) (func(), error) {
	fd := int(dir.Fd())
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return func() { _ = syscall.Flock(fd, syscall.LOCK_UN) }, err
		}
	}
}
