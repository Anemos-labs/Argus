// Package queue runs a bounded number of reviews concurrently. Each installation
// gets a turn in round-robin order. Within an installation, the oldest runnable
// pull request goes first. A pull request has at most one running job and one
// queued successor, even during a rename or while cancellation is in progress.
package queue

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/anemos-labs/reviewer/internal/webhook"
)

var (
	// Workers can use context.Cause to distinguish a push from a user stop.
	ErrSuperseded = errors.New("a newer commit superseded this review")
	ErrCanceled   = errors.New("review canceled")
	ErrClosed     = errors.New("review queue closed")
)

// Limits bound waiting work. Running work is independently bounded by workers.
// A nonpositive value selects the default (256 total, 64 per installation).
type Limits struct {
	Waiting         int
	PerInstallation int
}

// Prefer immutable IDs to a mutable repository name. Older in-process callers
// that lack an ID still get a case-insensitive name within their installation.
type key struct {
	installation int64
	repository   int64
	name         string
	number       int
}

func identity(j webhook.Job) key {
	k := key{installation: j.Installation, repository: j.RepositoryID, number: j.Number}
	if j.RepositoryID == 0 {
		k.name = strings.ToLower(j.Repo)
	}
	return k
}

type active struct {
	job  webhook.Job
	ctx  context.Context
	stop context.CancelCauseFunc
}

// Queue owns all scheduling state. The worker callback executes without mu.
type Queue struct {
	run    func(context.Context, webhook.Job)
	limits Limits

	mu     sync.Mutex
	cond   *sync.Cond
	closed bool
	wg     sync.WaitGroup

	turns   []int64 // installations with pending work, in round-robin order
	last    int64
	lanes   map[int64][]key
	waiting map[key]webhook.Job
	started []key
	running map[key]active
	ids     map[string]key // nonempty IDs across both waiting and running jobs
}

// New starts workers using the default admission limits.
func New(workers int, run func(context.Context, webhook.Job)) *Queue {
	return NewWithLimits(workers, run, Limits{})
}

// NewWithLimits starts workers and sets the admission limits.
func NewWithLimits(workers int, run func(context.Context, webhook.Job), limits Limits) *Queue {
	if limits.Waiting <= 0 {
		limits.Waiting = 256
	}
	if limits.PerInstallation <= 0 {
		limits.PerInstallation = 64
	}
	q := &Queue{
		run: run, limits: limits, last: -1,
		lanes:   make(map[int64][]key),
		waiting: make(map[key]webhook.Job),
		running: make(map[key]active),
		ids:     make(map[string]key),
	}
	q.cond = sync.NewCond(&q.mu)
	for range max(workers, 1) {
		q.wg.Go(q.work)
	}
	return q
}

// Add is the fire-and-forget API. HTTP handlers should use TryAdd so they can
// report backpressure instead of acknowledging a delivery that was dropped.
func (q *Queue) Add(j webhook.Job) { q.TryAdd(j) }

// TryAdd accepts a job or coalesces a duplicate. It returns false when the
// queue is closed or cannot admit this work.
func (q *Queue) TryAdd(j webhook.Job) bool {
	ok, _, _ := q.TryAddDetail(j)
	return ok
}

// TryAddDetail also identifies a waiting job replaced by this request. When
// duplicate is true the existing job was retained and j.ID will not start.
// Explicit commands always request another run, even for the same commit.
func (q *Queue) TryAddDetail(j webhook.Job) (accepted bool, supersededID string, duplicate bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false, "", false
	}
	k := identity(j)
	prev, waiting := q.waiting[k]
	cur, running := q.running[k]
	// An ID identifies one job, even while its worker is still canceling.
	if other, exists := q.ids[j.ID]; exists {
		return other == k, "", other == k
	}
	if (j.Reason == "synchronize" || j.Reason == "push") && j.Head != "" {
		if (waiting && prev.Head == j.Head) ||
			(running && cur.ctx.Err() == nil && cur.job.Head == j.Head) {
			return true, "", true
		}
	}
	if waiting {
		// Replacements consume no new slot, even when the lane is full.
		supersededID = prev.ID
		delete(q.ids, prev.ID)
	} else {
		lane := q.lanes[k.installation]
		if len(q.waiting) >= q.limits.Waiting || len(lane) >= q.limits.PerInstallation {
			return false, "", false
		}
		if len(lane) == 0 {
			q.turns = append(q.turns, k.installation)
		}
		q.lanes[k.installation] = append(lane, k)
	}
	q.waiting[k] = j
	if j.ID != "" {
		q.ids[j.ID] = k
	}
	if running && j.Reason == "synchronize" {
		cur.stop(ErrSuperseded)
	}
	q.cond.Signal()
	return true, supersededID, false
}

// Len is how many reviews wait.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.waiting)
}

// Snapshot returns copies of waiting jobs grouped by installation, and running
// jobs in start order. A canceled job remains running until its worker exits.
func (q *Queue) Snapshot() (waiting, running []webhook.Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	waiting = make([]webhook.Job, 0, len(q.waiting))
	running = make([]webhook.Job, 0, len(q.running))
	for _, id := range q.turns {
		for _, k := range q.lanes[id] {
			waiting = append(waiting, q.waiting[k])
		}
	}
	for _, k := range q.started {
		running = append(running, q.running[k].job)
	}
	return waiting, running
}

// Cancel removes waiting work and stops running work by installation and
// repository name. Prefer CancelJob when the immutable repository ID is known.
func (q *Queue) Cancel(installation int64, repo string, number int) bool {
	return q.cancel(func(j webhook.Job) bool {
		return j.Installation == installation && j.Number == number && strings.EqualFold(j.Repo, repo)
	})
}

// CancelJob cancels both waiting and running work for a pull request.
func (q *Queue) CancelJob(j webhook.Job) bool {
	k := identity(j)
	return q.cancel(func(other webhook.Job) bool { return identity(other) == k })
}

// CancelID targets only the named job. Stopping a running job by ID leaves
// any newer request intact.
func (q *Queue) CancelID(id string) bool {
	return id != "" && q.cancel(func(j webhook.Job) bool { return j.ID == id })
}

func (q *Queue) cancel(match func(webhook.Job) bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	changed := false
	for k, j := range q.waiting {
		if match(j) {
			q.remove(k)
			delete(q.ids, j.ID)
			changed = true
		}
	}
	for _, a := range q.running {
		if match(a.job) && a.ctx.Err() == nil {
			a.stop(ErrCanceled)
			changed = true
		}
	}
	return changed
}

// Close discards waiting work, stops running work, and waits for all workers.
func (q *Queue) Close() {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		q.turns, q.lanes, q.waiting, q.ids = nil, nil, nil, nil
		for _, a := range q.running {
			a.stop(ErrClosed)
		}
		q.cond.Broadcast()
	}
	q.mu.Unlock()
	q.wg.Wait()
}

func (q *Queue) work() {
	q.mu.Lock()
	for !q.closed {
		k, ok := q.next()
		if !ok {
			q.cond.Wait()
			continue
		}
		j := q.waiting[k]
		q.remove(k)
		ctx, stop := context.WithCancelCause(context.Background())
		q.running[k] = active{job: j, ctx: ctx, stop: stop}
		q.started = append(q.started, k)
		q.mu.Unlock()

		q.run(ctx, j)
		stop(nil)

		q.mu.Lock()
		delete(q.running, k)
		delete(q.ids, j.ID)
		i := slices.Index(q.started, k)
		q.started = slices.Delete(q.started, i, i+1)
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

// next rotates past blocked installations. A new installation arriving while
// the only other tenant is running gets a turn before that tenant's next job.
func (q *Queue) next() (key, bool) {
	if len(q.turns) > 1 && q.turns[0] == q.last {
		q.rotate()
	}
	for range len(q.turns) {
		id := q.turns[0]
		q.rotate()
		for _, k := range q.lanes[id] {
			if _, busy := q.running[k]; !busy {
				q.last = id
				return k, true
			}
		}
	}
	return key{}, false
}

func (q *Queue) rotate() {
	first := q.turns[0]
	copy(q.turns, q.turns[1:])
	q.turns[len(q.turns)-1] = first
}

// remove deletes a known waiting key and unlinks an empty lane.
func (q *Queue) remove(k key) {
	delete(q.waiting, k)
	lane := q.lanes[k.installation]
	i := slices.Index(lane, k)
	lane = slices.Delete(lane, i, i+1)
	if len(lane) > 0 {
		q.lanes[k.installation] = lane
		return
	}
	delete(q.lanes, k.installation)
	i = slices.Index(q.turns, k.installation)
	q.turns = slices.Delete(q.turns, i, i+1)
}
