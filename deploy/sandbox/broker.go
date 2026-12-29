//go:build linux

package main

import (
	"context"
	"crypto/subtle"
	"os"
	"sync"
	"time"
)

const (
	maxLeases   = 8
	maxExecs    = 16
	leaseTime   = 110 * time.Minute
	execTimeout = 10 * time.Minute
)

type broker struct {
	work, stage, image string
	call               invoke
	networkCheck       func(context.Context) bool
	blocked            bool
	mu                 sync.Mutex
	jobs               map[string]*lease
}

type lease struct {
	src, token, owner     string
	imageID, snapshot, id string
	ctx                   context.Context
	stop                  context.CancelFunc
	ready                 bool
	busy                  int
	timer                 *time.Timer
	cleanup               sync.Once
	cleaned               bool
}

func failure(msg string) result {
	return result{Code: 125, Err: []byte("sandbox gateway: " + msg + "\n")}
}

func (b *broker) handle(ctx context.Context, r request) result {
	if !r.valid(b.work, b.image) {
		return failure("request refused")
	}
	switch r.Op {
	case "ready", "image":
		id, err := b.preflight(ctx)
		if err != nil {
			return failure("isolated engine unavailable")
		}
		if r.Op == "ready" {
			return result{Out: []byte("argus-sandbox/1\n")}
		}
		return result{Out: []byte(id + "\n")}
	case "create":
		return b.create(ctx, r)
	}
	l := b.authorize(r)
	if l == nil {
		return failure("session unavailable")
	}
	if r.Op == "remove" {
		if !b.retire(r.Name, l) {
			return failure("session cleanup could not be confirmed")
		}
		return result{}
	}
	defer func() {
		b.mu.Lock()
		l.busy--
		b.mu.Unlock()
	}()
	ctx, stop := context.WithTimeout(ctx, execTimeout)
	defer stop()
	unlink := context.AfterFunc(l.ctx, stop)
	defer unlink()
	res := l.command(ctx, b.call, r)
	if res.Code < 0 || ctx.Err() != nil {
		// Losing a CLI process need not stop the process inside the sandbox.
		// Tear down the entire lease on disconnect, timeout or output overflow.
		b.retire(r.Name, l)
		return failure("command interrupted, session closed")
	}
	return res
}

func (b *broker) authorize(r request) *lease {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.jobs[r.Name]
	if l == nil || !l.ready || l.src != r.Src || subtle.ConstantTimeCompare([]byte(l.token), []byte(r.Token)) != 1 {
		return nil
	}
	if r.Op == "exec" {
		if l.busy >= maxExecs {
			return nil
		}
		l.busy++
	}
	return l
}

func (b *broker) create(ctx context.Context, r request) result {
	b.mu.Lock()
	if b.jobs == nil {
		b.jobs = map[string]*lease{}
	}
	if b.blocked || len(b.jobs) >= maxLeases || b.jobs[r.Name] != nil {
		b.mu.Unlock()
		return failure("session limit reached")
	}
	// Independent plan-only agents may share a source, never a snapshot or capability.
	l := &lease{src: r.Src, token: r.Token, owner: nonce()}
	l.ctx, l.stop = context.WithCancel(context.Background())
	b.jobs[r.Name] = l
	b.mu.Unlock()

	ctx, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	var err error
	if l.imageID, err = b.preflight(ctx); err != nil {
		b.retire(r.Name, l)
		return failure("isolated engine unavailable")
	}
	if l.snapshot, err = snapshot(ctx, b.work, l.src, b.stage); err != nil {
		b.retire(r.Name, l)
		return failure("checkout unavailable or outside limits")
	}
	if err = l.start(ctx, b.call); err != nil || ctx.Err() != nil {
		b.retire(r.Name, l)
		return failure("sandbox did not pass isolation checks")
	}
	b.mu.Lock()
	l.ready = true
	l.timer = time.AfterFunc(leaseTime, func() { b.retire(r.Name, l) })
	b.mu.Unlock()
	return result{Out: []byte(r.Name + "\n")}
}

// retire is idempotent across concurrent rm, timeout, and command cancellation.
// Only the full ID and broker-generated label of the original lease may match.
// A finite sleep and automatic removal also bound lifetime after broker failure.
func (b *broker) retire(name string, l *lease) bool {
	l.cleanup.Do(func() {
		b.mu.Lock()
		l.ready = false
		if l.timer != nil {
			l.timer.Stop()
		}
		l.stop()
		b.mu.Unlock()

		ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		l.cleaned = l.id == ""
		if _, owned := l.inspect(ctx, b.call); owned {
			for range 2 {
				if b.call(ctx, "rm", "--force", l.id).Code == 0 {
					l.cleaned = true
					break
				}
			}
		}
		if !l.cleaned && hexRE.MatchString(l.id) {
			// --rm may have removed a container that already exited.
			found := b.call(ctx, "container", "ls", "--all", "--no-trunc", "--filter", "id="+l.id, "--format", "{{.ID}}")
			l.cleaned = found.Code == 0 && len(found.Out) == 0
		}
		if l.snapshot != "" && os.RemoveAll(l.snapshot) != nil {
			l.cleaned = false
		}
		b.mu.Lock()
		delete(b.jobs, name)
		// Never keep admitting leases if the total resource bound is uncertain.
		b.blocked = b.blocked || !l.cleaned
		b.mu.Unlock()
	})
	return l.cleaned
}

// shutdown runs after HTTP admission and all handlers have stopped.
func (b *broker) shutdown() {
	b.mu.Lock()
	pending := make(map[string]*lease, len(b.jobs))
	for name, l := range b.jobs {
		pending[name] = l
	}
	b.mu.Unlock()
	var wg sync.WaitGroup
	for name, l := range pending {
		wg.Go(func() { b.retire(name, l) })
	}
	wg.Wait()
}
