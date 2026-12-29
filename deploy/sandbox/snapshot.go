//go:build linux

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const (
	maxFiles = 50000
	maxBytes = 256 << 20
	maxDepth = 96
)

// Never hand the daemon an RPC-supplied source path, even after Lstat. Instead
// open each component relative to an already-open directory with O_NOFOLLOW.
// Only regular, single-link, same-owner files are copied. A separate directory
// under the broker's control becomes the sole read-only volume source.
func snapshot(ctx context.Context, work, src, stage string) (string, error) {
	if !sourcePath(work, src) {
		return "", errDenied
	}
	root, err := os.OpenFile(work, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", errDenied
	}
	defer root.Close()
	fi, err := root.Stat()
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 || int(fi.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return "", errDenied
	}
	b := &copyBudget{files: maxFiles, bytes: maxBytes, dev: fi.Sys().(*syscall.Stat_t).Dev}
	job, err := b.open(root, filepath.Base(filepath.Dir(src)), true)
	if err != nil {
		return "", errDenied
	}
	defer job.Close()
	tree, err := b.open(job, "src", true)
	if err != nil {
		return "", errDenied
	}
	defer tree.Close()
	dir, err := os.MkdirTemp(stage, "job-")
	if err != nil {
		return "", errDenied
	}
	if err := b.copyTree(ctx, tree, filepath.Join(dir, "src"), 0); err != nil {
		_ = os.RemoveAll(dir)
		return "", errDenied
	}
	return dir, nil
}

type copyBudget struct {
	files int
	bytes int64
	dev   uint64
}

func (b *copyBudget) open(parent *os.File, child string, directory bool) (*os.File, error) {
	flags := syscall.O_RDONLY | syscall.O_CLOEXEC | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_NOCTTY
	if directory {
		flags |= syscall.O_DIRECTORY
	}
	fd, err := syscall.Openat(int(parent.Fd()), child, flags, 0)
	if err != nil {
		return nil, errDenied
	}
	f := os.NewFile(uintptr(fd), filepath.Join(parent.Name(), child))
	fi, err := f.Stat()
	if err == nil {
		st := fi.Sys().(*syscall.Stat_t)
		kindOK := (directory && fi.IsDir()) || (!directory && fi.Mode().IsRegular() && st.Nlink == 1)
		if st.Dev == b.dev && int(st.Uid) == os.Getuid() && kindOK {
			return f, nil
		}
	}
	f.Close()
	return nil, errDenied
}

func (b *copyBudget) copyTree(ctx context.Context, in *os.File, dst string, depth int) error {
	if depth > maxDepth || len(dst) > 4096 || os.Mkdir(dst, 0o755) != nil || os.Chmod(dst, 0o755) != nil {
		return errDenied
	}
	for {
		entries, err := in.ReadDir(128)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errDenied
		}
		for _, entry := range entries {
			b.files--
			if ctx.Err() != nil || b.files < 0 || (!entry.IsDir() && !entry.Type().IsRegular()) {
				return errDenied
			}
			child, err := b.open(in, entry.Name(), entry.IsDir())
			if err != nil {
				return errDenied
			}
			path := filepath.Join(dst, entry.Name())
			if entry.IsDir() {
				err = b.copyTree(ctx, child, path, depth+1)
			} else {
				err = b.copyFile(child, path)
			}
			child.Close()
			if err != nil {
				return errDenied
			}
		}
	}
}

func (b *copyBudget) copyFile(in *os.File, dest string) error {
	fi, err := in.Stat()
	if err != nil || fi.Size() > b.bytes {
		return errDenied
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errDenied
	}
	n, err := io.Copy(out, io.LimitReader(in, fi.Size()+1))
	mode := os.FileMode(0o444)
	if fi.Mode().Perm()&0o111 != 0 {
		mode = 0o555
	}
	if err == nil {
		err = out.Chmod(mode)
	}
	if cerr := out.Close(); err != nil || n != fi.Size() || cerr != nil {
		return errDenied
	}
	b.bytes -= n
	return nil
}
