package review

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestCheckProgressCoalescesBurstsAndKeepsLocalStages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var local, sent []string
		var at []int
		start := time.Now()
		runner := Runner{Stage: func(stage string) { local = append(local, stage) }}
		observe, stop := runner.withCheckProgress(t.Context(), func(ctx context.Context, stage string) error {
			until, ok := ctx.Deadline()
			if !ok || time.Until(until) != 2*time.Second {
				t.Error("unbounded progress request")
			}
			sent = append(sent, stage)
			at = append(at, int(time.Since(start)/time.Second))
			return nil
		})
		defer stop()
		advance := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
		for _, stage := range []string{"map", "inventory", "search", "review"} {
			observe(stage)
		}
		advance(14 * time.Second)
		if !slices.Equal(local, []string{"map", "inventory", "search", "review"}) {
			t.Fatal("lost local progress")
		}
		advance(time.Second)
		advance(30 * time.Second) // no duplicate for the same stage
		runner.stage("map")       // Original runner stays unmodified.
		observe("synthesis")
		advance(29 * time.Second)
		advance(time.Second)
		observe("review")
		advance(time.Minute)
		observe("synthesis")
		advance(time.Minute)
		observe("review")
		advance(time.Hour)
		stop()
		if !slices.Equal(sent, []string{"review", "synthesis", "review", "synthesis"}) ||
			!slices.Equal(at, []int{15, 75, 135, 195}) {
			t.Fatalf("unexpected progress %v at %v", sent, at)
		}
		observe("finalize")
		if local[len(local)-1] != "finalize" {
			t.Error("finalization missing in console")
		}
	})
}

func TestCheckProgressStopsOnReturnFailureAndCancellation(t *testing.T) {
	for _, mode := range []string{"short", "unchanged", "failure", "cancel", "timeout", "join"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				calls, finished := 0, 0
				observe, stop := new(Runner).withCheckProgress(ctx, func(req context.Context, _ string) error {
					calls++
					defer func() { finished++ }()
					switch mode {
					case "cancel", "timeout":
						<-req.Done()
						return req.Err()
					case "join":
						time.Sleep(time.Second)
						return nil
					case "failure":
						return errors.New("progress unavailable")
					}
					return nil
				})
				defer stop()
				if mode != "unchanged" {
					observe("review")
				}
				if mode == "short" {
					stop()
				}
				time.Sleep(15 * time.Second)
				synctest.Wait()
				switch mode {
				case "cancel":
					cancel()
				case "failure", "timeout":
					observe("synthesis")
					time.Sleep(time.Minute)
				}
				stop()
				want := 1
				if mode == "short" || mode == "unchanged" {
					want = 0
				}
				if calls != want || finished != want {
					t.Fatalf("attempts %d, returned %d, want %d", calls, finished, want)
				}
				observe("review")
				time.Sleep(time.Hour)
				if calls != want {
					t.Fatal("progress continued after stop")
				}
			})
		})
	}
}

func TestCheckProgressLeavesTimeForPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		observe, stop := new(Runner).withCheckProgress(ctx, func(context.Context, string) error {
			t.Error("sent an optional update near the deadline")
			return nil
		})
		observe("review")
		time.Sleep(16 * time.Second)
		stop()
		if ctx.Err() != nil {
			t.Fatal("stopping updates canceled the review")
		}
	})
}
