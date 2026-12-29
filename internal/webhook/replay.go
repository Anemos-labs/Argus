package webhook

import (
	"crypto/sha256"
	"sync"
	"time"
)

// Keep only the verified digests for this process, bounded by time and count.
// Concurrent admissions share an outcome. A failed admission never consumes a
// replay slot, so a provider redelivery after backpressure can succeed.
const (
	replayLifetime = 24 * time.Hour
	replayLimit    = 8192
)

type digest [sha256.Size]byte

type admission struct {
	done     chan struct{}
	accepted bool // published by closing done
}

type receipt struct {
	key     digest
	expires time.Time
}

type replayCache struct {
	mu       sync.Mutex
	pending  map[digest]*admission
	accepted map[digest]struct{}
	order    []receipt
}

// seen avoids reparsing large signed redeliveries. The lookup must always
// follow signature verification. begin checks again after parsing to close
// the race with another request completing in the meantime.
func (c *replayCache) seen(k digest, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.knownLocked(k, now)
}

func (c *replayCache) knownLocked(k digest, now time.Time) bool {
	for len(c.order) > 0 && !c.order[0].expires.After(now) {
		c.expireFirst()
	}
	_, ok := c.accepted[k]
	return ok
}

// begin returns (nil, false) for an accepted redelivery. Only the first
// caller should submit work; followers wait on admission.done.
func (c *replayCache) begin(k digest, now time.Time) (*admission, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = make(map[digest]*admission)
		c.accepted = make(map[digest]struct{})
	}
	if c.knownLocked(k, now) {
		return nil, false
	}
	if a, ok := c.pending[k]; ok {
		return a, false
	}
	a := &admission{done: make(chan struct{})}
	c.pending[k] = a
	return a, true
}

func (c *replayCache) finish(k digest, a *admission, accepted bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, k)
	if accepted {
		if len(c.order) >= replayLimit {
			c.expireFirst()
		}
		c.accepted[k] = struct{}{}
		c.order = append(c.order, receipt{k, now.Add(replayLifetime)})
	}
	a.accepted = accepted
	close(a.done)
}

func (c *replayCache) expireFirst() {
	delete(c.accepted, c.order[0].key)
	c.order = c.order[1:]
}
