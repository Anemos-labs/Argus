package codemap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Avoid a checkout entirely. The removal path needs only a known cache scope
// and must also remove old, unreadable snapshot formats from that scope.
func cacheSlot(t *testing.T, req Request) string {
	t.Helper()
	store, err := openCache(req, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	return filepath.Join(req.CacheDir, store.filename())
}

func TestRemoveExactScopeOnly(t *testing.T) {
	target := Request{CacheDir: t.TempDir(), Installation: 1, RepositoryID: 101, Repo: "example/widgets"}
	otherInstall, otherRepo, nameOnly := target, target, target
	otherInstall.Installation++
	otherRepo.RepositoryID++
	nameOnly.RepositoryID = 0
	file := cacheSlot(t, target)
	others := []string{
		cacheSlot(t, otherInstall), cacheSlot(t, otherRepo), cacheSlot(t, nameOnly),
		file + ".backup", filepath.Join(target.CacheDir, ".map-in-progress"),
	}
	for _, name := range append(others, file) {
		if err := os.WriteFile(name, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	target.Repo = "example/renamed"
	t.Setenv("PATH", "")
	for range 2 {
		if err := Remove(t.Context(), target); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target still present: %v", err)
	}
	for _, name := range others {
		if b, err := os.ReadFile(name); err != nil || string(b) != "fixture" {
			t.Errorf("neighbor changed %s: %v", name, err)
		}
	}
	nameOnly.Repo = "EXAMPLE/Widgets"
	if err := Remove(t.Context(), nameOnly); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(others[2]); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("name fallback did not normalize case")
	}
}

func TestRemoveValidatesScopeBeforeTouchingStorage(t *testing.T) {
	req := Request{CacheDir: filepath.Join(t.TempDir(), "absent"), Installation: 1, RepositoryID: 101, Repo: "example/widgets"}
	if err := Remove(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(req.CacheDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing cache was created")
	}
	for _, change := range []func(*Request){
		func(r *Request) { r.CacheDir = "" },
		func(r *Request) { r.Installation = 0 },
		func(r *Request) { r.RepositoryID = -1 },
		func(r *Request) { r.Repo = "example/.." },
		func(r *Request) { r.Repo = "example/name/extra" },
	} {
		bad := req
		change(&bad)
		if err := Remove(t.Context(), bad); err == nil {
			t.Fatalf("accepted invalid scope %+v", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Remove(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored %v", err)
	}
}

func TestRemoveRefusesSymlinksAndDirectories(t *testing.T) {
	root := t.TempDir()
	req := Request{CacheDir: filepath.Join(root, "maps"), Installation: 2, RepositoryID: 33, Repo: "sample/name"}
	if err := os.Mkdir(req.CacheDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := cacheSlot(t, req)
	marker := filepath.Join(root, "keep")
	if err := os.WriteFile(marker, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(marker, path); err != nil {
		t.Fatal(err)
	}
	if err := Remove(t.Context(), req); err == nil {
		t.Fatal("accepted symlinked cache file")
	}
	if target, err := os.Readlink(path); err != nil || target != marker {
		t.Fatalf("cache symlink changed %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Remove(t.Context(), req); err == nil {
		t.Fatal("accepted directory")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, symlinkParent := range []bool{false, true} {
		bad := req
		link := filepath.Join(t.TempDir(), "alias")
		dest := req.CacheDir
		bad.CacheDir = link
		if symlinkParent {
			dest = root
			bad.CacheDir = filepath.Join(link, "maps")
		}
		if err := os.Symlink(dest, link); err != nil {
			t.Fatal(err)
		}
		if err := Remove(t.Context(), bad); err == nil {
			t.Fatal("accepted indirect cache directory")
		}
	}
	for _, file := range []string{marker, path} {
		if _, err := os.Lstat(file); err != nil {
			t.Fatalf("unexpected removal %v", err)
		}
	}
}

func TestRemoveWaitsForWriters(t *testing.T) {
	req := Request{CacheDir: t.TempDir(), Installation: 1, RepositoryID: 101, Repo: "example/widgets"}
	store, err := openCache(req, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	release, err := store.enter(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	// A deletion blocked by a live writer honors the caller's deadline.
	blocked, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := Remove(blocked, req); !errors.Is(err, context.DeadlineExceeded) {
		release()
		t.Fatalf("removal did not wait for the writer or honor cancellation: %v", err)
	}
	other := req
	other.RepositoryID++
	deadline, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := Remove(deadline, other); err != nil {
		release()
		t.Fatalf("unrelated project blocked: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- Remove(t.Context(), req) }()
	err = store.write(&snapshot{Scope: store.key})
	release()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lstat(store.filename()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("late snapshot survived deletion: %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := Remove(t.Context(), req); err != nil {
				t.Errorf("repeated delete: %v", err)
			}
		})
	}
	wg.Wait()
}
