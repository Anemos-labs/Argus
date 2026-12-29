// Package watchschedule selects projects for a caller-driven watch loop.
// It owns no timers, goroutines, credentials or network clients.
package watchschedule

import (
	"math"
	"sync"
	"time"
)

const (
	maxProjects = 128
	spacing     = 3 * time.Second
	interval    = 3 * time.Minute
)

// Status is a copy of one project's timing and latest completion. A zero
// timestamp means no observation yet. NextDue is the project's own earliest
// eligibility, before global spacing and competition from other projects.
type Status struct {
	LastCheck, NextDue, LastCompleted, LastSuccess time.Time
	InFlight                                       bool
	Failures                                       int
	Reason                                         string
}

// Claim reserves a request. Pass it unchanged to Complete. The private
// pointer distinguishes overlapping generations, even for the same ID.
type Claim struct {
	ID     string
	ticket *time.Time
}

type slot struct {
	Status
	active *time.Time
	seen   bool // only during Next, under the scheduler lock
}

// Scheduler is safe for concurrent use. Do not copy it after first use.
type Scheduler struct {
	mu       sync.Mutex
	projects map[string]*slot
	earliest time.Time
	changed  chan struct{}
}

func New() *Scheduler { return &Scheduler{} }

// Next accepts the complete eligible set, including projects already being
// checked. Omitted IDs and their claims expire immediately. Up to 128 distinct
// nonempty IDs are supported. Order does not affect admission within that limit.
//
// A nonempty ID reserves a request starting now. Otherwise wait for Changed
// or the returned duration, whichever comes first. A zero duration with no
// claim means there is no timed deadline.
func (s *Scheduler) Next(now time.Time, eligible []string) (Claim, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.projects == nil {
		s.projects = make(map[string]*slot, min(len(eligible), maxProjects))
	}
	live := 0
	var id string
	var first *slot
	for _, key := range eligible {
		if key == "" {
			continue
		}
		p := s.projects[key]
		if p == nil {
			p = &slot{Status: Status{NextDue: now}}
			s.projects[key] = p
		} else if p.seen {
			continue
		}
		p.seen = true
		live++
		// Keep the original due time while waiting. A large backlog or a
		// stream of newly enrolled projects cannot jump ahead of older work.
		if !p.InFlight && (first == nil || p.NextDue.Before(first.NextDue) ||
			p.NextDue.Equal(first.NextDue) && key < id) {
			id, first = key, p
		}
		if live == maxProjects {
			break
		}
	}
	// Reconcile even when every slot is busy or held by the global limit.
	for key, p := range s.projects {
		if !p.seen {
			delete(s.projects, key)
		}
		p.seen = false
	}
	if first == nil {
		return Claim{}, 0
	}
	if wait := max(first.NextDue.Sub(now), s.earliest.Sub(now)); wait > 0 {
		return Claim{}, wait
	}
	s.earliest = now.Add(spacing)
	first.LastCheck, first.NextDue, first.InFlight = now, time.Time{}, true
	start := now
	first.active = &start
	return Claim{ID: id, ticket: first.active}, 0
}

// Complete accepts a claim once. Stale requests cannot update a re-enrolled
// project. Delay the next check from completion even for a slow request.
func (s *Scheduler) Complete(now time.Time, c Claim, success bool, reason string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.projects[c.ID]
	if p == nil || c.ticket == nil || p.active != c.ticket {
		return false
	}
	if now.Before(p.LastCheck) {
		now = p.LastCheck
	}
	p.active, p.InFlight = nil, false
	p.LastCompleted, p.Reason = now, reasonKey(reason)
	if success {
		p.LastSuccess, p.NextDue, p.Failures = now, now.Add(interval), 0
	} else {
		p.NextDue = now.Add((5 * time.Minute) << min(p.Failures, 3))
		if p.Failures < math.MaxInt {
			p.Failures++
		}
	}
	s.signalLocked()
	return true
}

func reasonKey(reason string) string {
	switch reason {
	case "baseline", "current", "queued", "limited", "incomplete",
		"capacity", "unavailable", "storage", "stale", "busy":
		return reason
	default:
		return "unknown"
	}
}

// Status never creates a slot.
func (s *Scheduler) Status(id string) (Status, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.projects[id]; p != nil {
		return p.Status, true
	}
	return Status{}, false
}

// Forget resets a project without resetting the deployment-wide spacing.
func (s *Scheduler) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.projects, id)
	s.signalLocked()
}

// Changed coalesces completion, reset and configuration notifications.
// The caller can listen after Next without missing a concurrent wake.
func (s *Scheduler) Changed() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changedLocked()
}

// Wake asks the caller to enumerate eligible projects again.
func (s *Scheduler) Wake() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signalLocked()
}

func (s *Scheduler) changedLocked() chan struct{} {
	if s.changed == nil {
		s.changed = make(chan struct{}, 1)
	}
	return s.changed
}

func (s *Scheduler) signalLocked() {
	select {
	case s.changedLocked() <- struct{}{}:
	default:
	}
}
