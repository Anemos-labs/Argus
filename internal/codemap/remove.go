package codemap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Concurrent analyses share a scope. Removal needs exclusive access so
// an already-running analysis cannot republish its snapshot after deletion.
// Keep entries only while active. Never wait for unrelated projects.
type activity struct {
	count    int
	removing bool
	done     chan struct{}
}

var (
	activityMu sync.Mutex
	active     = make(map[string]*activity)
)

func (c *cache) enter(ctx context.Context, remove bool) (func(), error) {
	key := filepath.Join(c.Name(), c.filename())
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		activityMu.Lock()
		a := active[key]
		if a == nil {
			a = &activity{removing: remove, done: make(chan struct{})}
			active[key] = a
		} else if remove || a.removing {
			activityMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-a.done:
				continue
			}
		}
		a.count++
		activityMu.Unlock()
		return func() {
			activityMu.Lock()
			a.count--
			if a.count == 0 {
				delete(active, key)
				close(a.done)
			}
			activityMu.Unlock()
		}, nil
	}
}

// Remove forgets exactly one installation's repository map. Supply the same
// service-owned CacheDir, Installation, RepositoryID and Repo used for Analyze.
// If a stable ID is supplied, a name-only snapshot is never removed as a
// fallback. The caller must also stop new work for this project until its
// removal commits. Missing snapshots are a successful no-op.
func Remove(ctx context.Context, req Request) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := openCache(req, "")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer store.Close()
	// openCache canonicalizes its root. Refuse any symlinked parent, in
	// addition to its checks on the final cache directory.
	dir, err := filepath.Abs(req.CacheDir)
	if err != nil || store.Name() != dir {
		return errors.New("codemap: refusing indirect cache path")
	}
	release, err := store.enter(ctx, true)
	if err != nil {
		return err
	}
	defer release()
	name := store.filename()
	info, err := store.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("codemap: refusing nonregular cache entry")
	}
	parent, err := store.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.Root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return parent.Sync()
}
