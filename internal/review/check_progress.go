package review

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Each check owns one reporter. Only sustained stage changes reach GitHub.
// Store no outcomes, credentials, paths or requests in stage events.
func (rn *Runner) withCheckProgress(ctx context.Context, send func(context.Context, string) error) (func(string), func()) {
	const initial = "fetch" // Already set when the check was created.
	const interval = 5 * time.Second
	type visit struct {
		name  string
		since time.Time
	}
	var latest atomic.Pointer[visit]
	start := time.Now()
	latest.Store(&visit{initial, start})
	observe := func(name string) {
		if latest.Load().name != name {
			latest.Store(&visit{name, time.Now()})
		}
		rn.stage(name)
	}

	// Stop before publication and on every early return. Let the one
	// bounded request in flight drain before sending the final conclusion.
	// Repeated stops are safe, including after cancellation or a failed write.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		previous := initial
		next := start.Add(interval)
		for sent := 0; sent < 4; {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-tick.C:
			}
			select {
			case <-stop:
				return
			default:
			}
			// Don't spend the closing seconds of a review on optional text.
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= 15*time.Second {
				return
			}
			if ctx.Err() != nil {
				return
			}
			stage := latest.Load()
			now := time.Now()
			if stage.name == previous || now.Before(next) {
				continue
			}
			// Leave room for review and synthesis even when mapping and
			// planning are slow. Ignore short transitions between passes.
			minAge := 2 * time.Second
			if stage.name != "review" && stage.name != "synthesis" {
				if sent >= 2 {
					continue
				}
				minAge = 6 * time.Second
			}
			if now.Sub(stage.since) < minAge {
				continue
			}
			request, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := send(request, stage.name)
			cancel()
			if err != nil {
				return // Keep remaining requests for publication and finalization.
			}
			previous = stage.name
			next = time.Now().Add(interval)
			sent++
		}
	}()
	return observe, sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}
