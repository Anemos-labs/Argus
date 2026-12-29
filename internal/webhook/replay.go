package webhook

import (
	"crypto/sha256"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultReplayWindow applies to the built-in in-memory cache.
	DefaultReplayWindow = 24 * time.Hour
	replayLimit         = 8192
)

type digest [sha256.Size]byte

type admission struct {
	done     chan struct{}
	accepted bool // published by closing done
	temp     *os.File
}

type receipt struct {
	key     digest
	expires time.Time
}

type replayCache struct {
	processing atomic.Int32 // also shared by replacement handlers using one store
	mu         sync.Mutex
	pending    map[digest]*admission
	accepted   map[digest]struct{}
	order      []receipt // earliest expiration first
	file       *replayFile
	dirty      bool // an admitted job could not yet be recorded durably
}

// seen avoids reparsing large authenticated redeliveries. begin checks again
// after parsing to close the race with a concurrent admission. Dirty receipts
// go through begin, which retries persistence without repeating the callback.
func (c *replayCache) seen(k digest, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.dirty && c.knownLocked(k, now)
}

func (c *replayCache) knownLocked(k digest, now time.Time) bool {
	for len(c.order) > 0 && !c.order[0].expires.After(now) {
		c.expireFirst()
	}
	_, ok := c.accepted[k]
	return ok
}

// begin returns (nil, false, nil) for an accepted redelivery. Only the first
// caller submits work. Followers wait for the same admission and commit.
func (c *replayCache) begin(k digest, now time.Time) (*admission, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = make(map[digest]*admission)
		c.accepted = make(map[digest]struct{})
	}
	known := c.knownLocked(k, now)
	if c.dirty {
		if err := c.file.save(c.order, nil); err != nil {
			return nil, false, err
		}
		c.dirty = false
	}
	if known {
		return nil, false, nil
	}
	if a, ok := c.pending[k]; ok {
		return a, false, nil
	}
	a := &admission{done: make(chan struct{})}
	if c.file != nil {
		// Check for an unavailable directory before starting a paid review.
		tmp, err := c.file.prepare()
		if err != nil {
			return nil, false, err
		}
		a.temp = tmp
	}
	c.pending[k] = a
	return a, true, nil
}

func (c *replayCache) finish(k digest, a *admission, accepted bool, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, k)
	var err error
	if accepted {
		window := DefaultReplayWindow
		if c.file != nil {
			window = c.file.window
		}
		c.knownLocked(k, now)
		c.remember(k, now.Add(window))
		if c.file != nil {
			err = c.file.save(c.order, a.temp)
			c.dirty = err != nil
		}
	} else if a.temp != nil {
		discard(a.temp)
	}
	a.accepted = accepted && err == nil
	close(a.done)
	return err
}

func (c *replayCache) remember(k digest, expires time.Time) {
	if len(c.order) >= replayLimit {
		c.expireFirst()
	}
	// Concurrent callbacks may obtain timestamps in a different order from
	// their mutex acquisition. Keep pruning correct even after a clock step.
	i := len(c.order)
	for i > 0 && c.order[i-1].expires.After(expires) {
		i--
	}
	c.order = slices.Insert(c.order, i, receipt{k, expires})
	c.accepted[k] = struct{}{}
}

func (c *replayCache) expireFirst() {
	delete(c.accepted, c.order[0].key)
	c.order = c.order[1:]
}
