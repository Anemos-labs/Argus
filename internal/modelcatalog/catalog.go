// Package modelcatalog reads public Heimdallm metadata on demand. It has no
// account, repository or inference client and accepts no provider credentials.
package modelcatalog

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
)

const (
	endpoint  = "https://api-staging.heimdallm.com/api/v1/models"
	freshFor  = 5 * time.Minute
	maxAge    = time.Hour
	retryWait = 30 * time.Second
	timeout   = 5 * time.Second
	maxBytes  = 8 << 20
)

// ErrUnavailable is safe to surface. Upstream errors, payloads and redirection
// targets are never returned to the caller.
var ErrUnavailable = errors.New("public Heimdallm catalogue unavailable")

// Model exposes only selection metadata. Tools is nil when the provider
// supplied no parameter list. ContextWindow is the largest declared window.
type Model struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	ContextWindow int    `json:"contextWindow,omitempty"`
	Tools         *bool  `json:"tools,omitempty"`
}

type Snapshot struct {
	Status     string    `json:"status"` // fresh, or stale after a failed refresh
	FetchedAt  time.Time `json:"fetchedAt"`
	AgeSeconds int64     `json:"ageSeconds"`
	Truncated  bool      `json:"truncated"`
	Models     []Model   `json:"models"`
}

// Catalog shares a single bounded in-memory snapshot across manual requests.
// Construct it with New. Construction performs no I/O.
type Catalog struct {
	client *http.Client
	now    func() time.Time

	mu        sync.Mutex
	cache     Snapshot
	loading   chan struct{}
	retryFrom time.Time
}

func New() *Catalog {
	return newCatalog(&http.Transport{
		Proxy: func(r *http.Request) (*url.URL, error) {
			proxy, err := http.ProxyFromEnvironment(r)
			if err != nil || (proxy != nil && proxy.User != nil) {
				return nil, ErrUnavailable
			}
			return proxy, nil
		},
		DialContext:            (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		TLSHandshakeTimeout:    2 * time.Second,
		ResponseHeaderTimeout:  4 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		MaxConnsPerHost:        1,
		MaxIdleConns:           1,
		IdleConnTimeout:        20 * time.Second,
	}, time.Now)
}

func newCatalog(transport http.RoundTripper, now func() time.Time) *Catalog {
	return &Catalog{now: now, client: &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// List performs at most one request per refresh, even with concurrent callers.
// Once a snapshot expires, only a failed refresh permits a stale result. A
// caller cancelling its own request does not poison the cache for other users.
func (c *Catalog) List(ctx context.Context) (Snapshot, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		c.mu.Lock()
		now := c.now()
		s, ok := c.snapshot(now)
		if (ok && s.Status == "fresh") || now.Before(c.retryFrom) {
			c.mu.Unlock()
			if !ok {
				return Snapshot{}, ErrUnavailable
			}
			return s.clone(), nil
		}
		if wait := c.loading; wait != nil {
			c.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return Snapshot{}, ctx.Err()
			}
		}
		c.loading = make(chan struct{})
		c.mu.Unlock()

		next, err := c.fetch(ctx)
		c.mu.Lock()
		now = c.now()
		if err == nil {
			// Retain time.Now's monotonic component for expiry checks.
			next.FetchedAt = now
			c.cache, c.retryFrom = next, time.Time{}
		} else if ctx.Err() == nil {
			c.retryFrom = now.Add(retryWait)
		}
		close(c.loading)
		c.loading = nil
		s, ok = c.snapshot(now)
		c.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !ok {
			return Snapshot{}, ErrUnavailable
		}
		return s.clone(), nil
	}
}

// snapshot is called with mu held. The cache's model slice is immutable.
func (c *Catalog) snapshot(now time.Time) (Snapshot, bool) {
	s := c.cache
	age := now.Sub(s.FetchedAt)
	if s.FetchedAt.IsZero() || age < 0 || age >= maxAge {
		c.cache = Snapshot{}
		return Snapshot{}, false
	}
	s.Status = "fresh"
	if age >= freshFor {
		s.Status = "stale"
	}
	s.AgeSeconds = int64(age / time.Second)
	s.FetchedAt = s.FetchedAt.UTC()
	return s, true
}

// Copy only once per successful caller, after releasing the lock. Include
// optional bool pointers so callers cannot mutate other snapshots.
func (s Snapshot) clone() Snapshot {
	s.Models = slices.Clone(s.Models)
	for i, model := range s.Models {
		if model.Tools != nil {
			value := *model.Tools
			s.Models[i].Tools = &value
		}
	}
	return s
}

func (c *Catalog) fetch(ctx context.Context) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "argus-model-catalog/1")
	resp, err := c.client.Do(req)
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || err != nil || media != "application/json" || resp.ContentLength > maxBytes {
		return Snapshot{}, ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(body) > maxBytes {
		return Snapshot{}, ErrUnavailable
	}
	return decode(body)
}
