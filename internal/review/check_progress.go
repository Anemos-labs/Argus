package review

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Each running check owns one reporter. Read the latest stage periodically
// so fast passes and many parallel assignments never create a burst of
// writes. Store no outcomes, credentials, paths or requests in stage events.
func (rn *Runner) withCheckProgress(ctx context.Context, send func(context.Context, string) error) (func(string), func()) {
	const initial = "fetch" // Already set when the check was created.
	var latest atomic.Value
	latest.Store(initial)
	observe := func(name string) {
		latest.Store(name)
		rn.stage(name)
	}

	// Stop before publication and on every early return. Let the one
	// bounded request in flight drain before sending the final conclusion.
	// Repeated stops are safe, including after cancellation or a failed write.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		previous := initial
		delay := 15 * time.Second
		for sent := 0; sent < 4; {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-time.After(delay):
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
			stage := latest.Load().(string)
			if stage == previous {
				continue
			}
			request, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := send(request, stage)
			cancel()
			if err != nil {
				return // Keep remaining requests for publication and finalization.
			}
			previous = stage
			delay = min(2*delay, time.Minute)
			sent++
		}
	}()
	return observe, sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}
