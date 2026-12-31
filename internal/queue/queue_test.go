package queue

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/anemos-labs/argus/internal/webhook"
)

func job(id string, installation int64, number int) webhook.Job {
	return webhook.Job{ID: id, Installation: installation, Repo: "o/r", RepositoryID: 77, Number: number, Reason: "opened", Head: id}
}

func enqueue(t testing.TB, q *Queue, j webhook.Job) {
	t.Helper()
	if r := q.Submit(j); !r.Accepted || r.Duplicate {
		t.Fatalf("expected a new job %q, got %+v", j.ID, r)
	}
}

// Hold the first worker through cancellation so both pushes arrive before its
// successor can start. Concurrent scheduling must not decide which job wins.
func TestNewestWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var started []string
		var cause error
		release := make(chan struct{})
		q := New(2, func(ctx context.Context, j webhook.Job) {
			started = append(started, j.ID)
			if j.ID == "a" {
				<-ctx.Done()
				cause = context.Cause(ctx)
				<-release
			}
		})
		defer q.Close()
		defer func() {
			if release != nil {
				close(release)
			}
		}()
		enqueue(t, q, job("a", 1, 12))
		synctest.Wait()
		next := job("b", 1, 12)
		next.Reason, next.Head = "synchronize", "a"
		if got := q.Submit(next); got != (Admission{Accepted: true, Duplicate: true}) {
			t.Fatal("an identical head should be a no-op")
		}
		synctest.Wait()
		if cause != nil || q.Len() != 0 {
			t.Fatal("an identical head stopped or duplicated the running review")
		}
		next.Head = "b"
		enqueue(t, q, next)
		synctest.Wait()
		next.ID, next.Head, next.Repo = "c", "c", "new/name"
		if got := q.Submit(next); got != (Admission{Accepted: true, SupersededID: "b"}) {
			t.Fatal("a rename must preserve PR identity and replace the waiting review")
		}
		next.ID = "redelivered"
		if got := q.Submit(next); got != (Admission{Accepted: true, Duplicate: true}) {
			t.Fatal("a duplicate replaced the waiting job")
		}
		synctest.Wait()
		if cause != ErrSuperseded || !slices.Equal(started, []string{"a"}) || q.Len() != 1 {
			t.Fatalf("started %v, cancellation %v, waiting %d", started, cause, q.Len())
		}
		close(release)
		synctest.Wait()
		release = nil
		if !slices.Equal(started, []string{"a", "c"}) {
			t.Fatalf("starts %v", started)
		}
	})
}

func TestCommandWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		done := make(chan string, 3)
		q := New(2, func(ctx context.Context, j webhook.Job) {
			if j.ID == "original" {
				select {
				case <-ctx.Done():
					done <- "stopped"
					return
				case <-release:
				}
			}
			done <- j.ID
		})
		defer q.Close()
		j := job("original", 1, 4)
		enqueue(t, q, j)
		synctest.Wait()
		j.ID, j.Reason = "rerun", "command"
		enqueue(t, q, j)
		enqueue(t, q, job("other", 1, 5))
		synctest.Wait()
		if len(done) != 1 || <-done != "other" {
			t.Fatal("worker didn't bypass blocked rerun or ran same PR concurrently")
		}
		close(release)
		synctest.Wait()
		if len(done) != 2 || <-done != "original" || <-done != "rerun" {
			t.Fatal("command didn't run after original completed")
		}
	})
}

func TestIsolationAndFairAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var starts []string
		gate := make(chan struct{})
		q := NewWithLimits(1, func(ctx context.Context, j webhook.Job) {
			starts = append(starts, j.ID)
			if j.ID == "a1" {
				select {
				case <-gate:
				case <-ctx.Done():
				}
			}
		}, Limits{Waiting: 5, PerInstallation: 3})
		defer q.Close()
		enqueue(t, q, job("a1", 1, 1))
		synctest.Wait()
		for i := 2; i <= 4; i++ {
			if !q.TryAdd(job(fmt.Sprint("a", i), 1, i)) {
				t.Fatal("queue rejected within tenant limit")
			}
		}
		if q.TryAdd(job("a5", 1, 5)) {
			t.Fatal("tenant consumed another tenant's capacity")
		}
		if !q.TryAdd(job("b1", 2, 1)) || !q.TryAdd(job("b2", 2, 2)) {
			t.Fatal("identical PR numbers in another installation should be independent")
		}
		if q.TryAdd(job("c1", 3, 1)) || q.Len() != 5 {
			t.Fatal("global queue limit not enforced")
		}
		if got := q.Submit(job("updated", 1, 3)); got != (Admission{Accepted: true, SupersededID: "a3"}) {
			t.Fatal("replacement should not consume a new slot")
		}
		waiting, running := q.Snapshot()
		if len(waiting) != 5 || len(running) != 1 || running[0].ID != "a1" {
			t.Fatalf("snapshot: %v %v", waiting, running)
		}
		waiting[0].ID, running[0].ID = "mutated", "mutated"
		if q.CancelID("mutated") || q.CancelID("") {
			t.Fatal("snapshot should be detached and empty IDs ignored")
		}
		close(gate)
		synctest.Wait()
		if want := []string{"a1", "b1", "a2", "b2", "updated", "a4"}; !slices.Equal(starts, want) {
			t.Fatalf("starts %v want %v", starts, want)
		}
	})
}

func TestScopedCancellationAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stopped := make(chan string, 5)
		q := New(2, func(ctx context.Context, j webhook.Job) {
			<-ctx.Done()
			stopped <- j.ID + " " + context.Cause(ctx).Error()
		})
		defer q.Close()
		a, b := job("a", 1, 1), job("b", 2, 1)
		enqueue(t, q, a)
		enqueue(t, q, b)
		synctest.Wait()
		if q.TryAdd(job("a", 2, 2)) || q.TryAdd(job("b", 1, 2)) {
			t.Fatal("accepted another job's live ID")
		}
		if got := q.Submit(a); got != (Admission{Accepted: true, Duplicate: true}) {
			t.Fatal("repeat of same job ID not deduplicated")
		}
		next := job("next", 1, 1)
		next.Reason = "command"
		enqueue(t, q, next)
		if !q.CancelID("a") || q.CancelID("a") {
			t.Fatal("cancel by ID must affect exactly one active job")
		}
		synctest.Wait()
		if got := <-stopped; got != "a "+ErrCanceled.Error() {
			t.Fatal(got)
		}
		_, active := q.Snapshot()
		if len(active) != 2 || active[0].ID != "b" || active[1].ID != "next" {
			t.Fatalf("cancellation affected successor or other installation: %v", active)
		}
		enqueue(t, q, job("later", 2, 1))
		wrong := b
		wrong.Installation = 3
		if q.CancelJob(wrong) || !q.CancelJob(b) || q.Len() != 0 {
			t.Fatal("cancellation ignored installation or waiting work")
		}
		synctest.Wait()
		if got := <-stopped; got != "b "+ErrCanceled.Error() {
			t.Fatal(got)
		}
		next.Repo = "renamed/r"
		if !q.CancelJob(next) {
			t.Fatal("stable repository ID didn't follow rename")
		}
		synctest.Wait()
		if got := <-stopped; got != "next "+ErrCanceled.Error() {
			t.Fatal(got)
		}
		enqueue(t, q, job("end", 4, 9))
		synctest.Wait()
		enqueue(t, q, job("discard", 4, 9))
		q.Close()
		if got := <-stopped; got != "end "+ErrClosed.Error() {
			t.Fatal(got)
		}
		if q.TryAdd(a) || q.Len() != 0 || len(stopped) != 0 {
			t.Fatal("closed queue accepted, ran or retained work")
		}
	})
}

func TestCancellationWhenARepositoryNameIsReused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(1, func(ctx context.Context, _ webhook.Job) { <-ctx.Done() })
		defer q.Close()
		first := job("first", 1, 5)
		other := job("reused", 1, 5)
		other.RepositoryID++
		byName := job("legacy", 1, 5)
		byName.RepositoryID = 0
		enqueue(t, q, first)
		synctest.Wait()
		enqueue(t, q, other)
		enqueue(t, q, byName)
		byName.Repo = "O/R"
		if !q.CancelJob(byName) || q.CancelJob(byName) {
			t.Fatal("the name should identify only the waiting request without an ID")
		}
		waiting, active := q.Snapshot()
		if len(active) != 1 || active[0].ID != first.ID || len(waiting) != 1 || waiting[0].ID != other.ID {
			t.Fatal("a name matched a different repository with the same PR number")
		}
		first.Repo = "new/name"
		if !q.CancelJob(first) {
			t.Fatal("original project lost its identity across a rename")
		}
		synctest.Wait()
		if waiting, active = q.Snapshot(); len(waiting) != 0 || len(active) != 1 || active[0].ID != other.ID {
			t.Fatal("reusing a name prevented another repository's review")
		}
	})
}

func TestMapUpdatesAndPRsAreIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		done := make(chan string, 5)
		q := New(2, func(ctx context.Context, j webhook.Job) {
			if j.Number == 0 {
				select {
				case <-gate:
				case <-ctx.Done():
					done <- "interrupted"
					return
				}
			}
			done <- j.ID
		})
		defer q.Close()
		m := job("map", 1, 0)
		m.Reason = "push"
		enqueue(t, q, m)
		synctest.Wait()
		for _, id := range []string{"intermediate", "latest"} {
			m.ID, m.Head = id, id
			enqueue(t, q, m)
		}
		enqueue(t, q, job("pr", 1, 1))
		synctest.Wait()
		if len(done) != 1 || <-done != "pr" || q.Len() != 1 {
			t.Fatal("map updates interrupted work or blocked PRs")
		}
		close(gate)
		synctest.Wait()
		if len(done) != 2 || <-done != "map" || <-done != "latest" {
			t.Fatal("expected the newest map after the current one")
		}
	})
}

func TestConcurrentSchedulingAndStops(t *testing.T) {
	var mu sync.Mutex
	live := map[key]bool{}
	q := New(8, func(ctx context.Context, j webhook.Job) {
		k := identity(j)
		mu.Lock()
		if live[k] {
			t.Errorf("overlapping work for %v", k)
		}
		live[k] = true
		mu.Unlock()
		if j.Number%3 == 0 {
			<-ctx.Done()
		}
		mu.Lock()
		delete(live, k)
		mu.Unlock()
	})
	var group sync.WaitGroup
	for writer := range 10 {
		group.Go(func() {
			for i := range 100 {
				j := job(fmt.Sprintf("%d-%d", writer, i), int64(writer%4)+1, i%12+1)
				j.Reason = "synchronize"
				q.TryAdd(j)
				if i%3 == 0 {
					q.CancelJob(j)
				}
				if i%5 == 0 {
					q.Snapshot()
				}
			}
		})
	}
	group.Wait()
	group.Go(q.Close)
	group.Go(q.Close)
	group.Wait()
	if w, r := q.Snapshot(); len(w)+len(r)+len(live) != 0 {
		t.Fatal("shutdown left work behind")
	}
}

// BenchmarkReplacement models a burst of new commits while all workers are
// occupied. It measures admission independently from model and network time.
func BenchmarkReplacement(b *testing.B) {
	for _, size := range []int{8, 64, 256} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			started := make(chan struct{})
			q := New(1, func(ctx context.Context, j webhook.Job) {
				close(started)
				<-ctx.Done()
			})
			defer q.Close()
			enqueue(b, q, job("active", 99, 1))
			<-started
			for i := range size {
				if !q.TryAdd(job(fmt.Sprint(i), int64(i/64)+1, i+1)) {
					b.Fatal("unable to fill queue")
				}
			}
			first, second := job("replacement-1", 1, 1), job("replacement-2", 1, 1)
			first.Reason, second.Reason = "synchronize", "synchronize"
			b.ReportAllocs()
			for b.Loop() {
				if got := q.Submit(first); !got.Accepted || got.SupersededID == "" || got.Duplicate {
					b.Fatal("lost replacement")
				}
				first, second = second, first
			}
		})
	}
}

func TestIDIndexReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := New(1, func(ctx context.Context, j webhook.Job) {
			if j.ID == "busy" {
				<-ctx.Done()
			}
		})
		defer q.Close()
		enqueue(t, q, job("busy", 1, 1))
		synctest.Wait()
		enqueue(t, q, job("old", 1, 2))
		enqueue(t, q, job("new", 1, 2))
		if !q.TryAdd(job("old", 2, 1)) || !q.CancelID("old") || !q.TryAdd(job("old", 3, 1)) {
			t.Fatal("replaced or canceled ID still reserved")
		}
		q.CancelID("busy")
		synctest.Wait()
		q.mu.Lock()
		defer q.mu.Unlock()
		if len(q.ids) != 0 {
			t.Fatal("completed IDs still indexed")
		}
	})
}
