//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type fixture struct{ root, src, state, stage string }

func setup(t *testing.T) fixture {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "work")
	job := filepath.Join(root, "job-71")
	f := fixture{root: root, src: filepath.Join(job, "src"), state: filepath.Join(job, "argus-home-1", "state"), stage: filepath.Join(base, "stage")}
	for _, p := range []string{f.src + "/pkg", f.state, f.stage} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if os.WriteFile(f.src+"/pkg/main.go", []byte("package example"), 0o600) != nil ||
		os.WriteFile(f.state+"/excluded", []byte("private fixture"), 0o600) != nil {
		t.Fatal("fixture write")
	}
	return f
}

func TestSnapshotIndependentAndImmutable(t *testing.T) {
	f := setup(t)
	if !privateDir(f.root) || !privateDir(f.stage) || !disjoint(f.root, f.stage) || disjoint(f.root, f.src) {
		t.Fatal("private directory controls")
	}
	stage, err := snapshot(t.Context(), f.root, f.src, f.stage)
	if err != nil {
		t.Fatal(err)
	}
	file := stage + "/src/pkg/main.go"
	if err := os.WriteFile(f.src+"/pkg/main.go", []byte("new version"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "package example" {
		t.Fatal("staged content changed")
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o444 {
		t.Fatal("snapshot file is mutable or inaccessible to an isolated UID")
	}
	files, err := os.ReadDir(stage + "/src")
	if err != nil || len(files) != 1 || files[0].Name() != "pkg" {
		t.Fatal("unrelated data staged")
	}
}

func TestSnapshotRefusals(t *testing.T) {
	for _, kind := range []string{"link", "hardlink", "fifo", "oversize", "canceled", "parent-link", "wrong-root"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			p := filepath.Join(f.src, "entry")
			var err error
			ctx := t.Context()
			switch kind {
			case "link":
				err = os.Symlink(f.state, p)
			case "hardlink":
				err = os.Link(f.state+"/excluded", p)
			case "fifo":
				err = syscall.Mkfifo(p, 0o600)
			case "oversize":
				err = os.Truncate(f.src+"/pkg/main.go", maxBytes+1)
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "parent-link":
				err = os.Symlink(filepath.Dir(f.src), f.root+"/job-other")
				f.src = f.root + "/job-other/src"
			case "wrong-root":
				f.src = f.state
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := snapshot(ctx, f.root, f.src, f.stage); err == nil {
				t.Fatal("accepted unsafe or unbounded snapshot")
			}
			if data, err := os.ReadDir(f.stage); err != nil || len(data) != 0 {
				t.Fatal("partial snapshot was retained")
			}
		})
	}
}
