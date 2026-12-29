// Package mapcheck decides when to check one project's default branch.
// The controller owns project authorization, timers, storage and execution.
package mapcheck

import (
	"errors"
	"math"
	"time"

	"github.com/anemos-labs/argus/internal/memory"
)

const (
	interval = 24 * time.Hour
	debounce = 5 * time.Minute
	recovery = time.Hour
)

var ErrState = errors.New("invalid default branch check state")

// State is stored only for an opted-in project. Zero means due immediately.
// LastCheck records the latest scheduling decision, even if the project was
// busy. LastSuccess covers an unchanged branch or a verified refresh. Neither
// timestamp is evidence of a particular note's verification or human renewal.
type State struct {
	LastCheck   time.Time `json:"lastCheck,omitzero"`
	LastSuccess time.Time `json:"lastSuccess,omitzero"`
	NextDue     time.Time `json:"nextDue,omitzero"`
	Reason      string    `json:"reason,omitempty"`
	Failures    int       `json:"failures"`
}

func retryDelay(failures int) time.Duration {
	// Cap the shift before multiplying, including on a saturated counter.
	shift := min(max(failures, 1), 6) - 1
	return min(6*time.Hour, (15*time.Minute)<<shift)
}

// Validate checks the persisted form at the catalog boundary. An edit can
// shorten a daily interval without changing the recorded outcome.
func (s State) Validate() error {
	if s == (State{}) {
		return nil
	}
	for _, at := range [...]time.Time{s.LastCheck, s.LastSuccess, s.NextDue} {
		if at.Location() != time.UTC || at.Year() < 1 || at.Year() > 9999 {
			return ErrState
		}
	}
	if s.LastCheck.IsZero() || s.LastSuccess.After(s.LastCheck) || s.Failures < 0 {
		return ErrState
	}
	wait := s.NextDue.Sub(s.LastCheck)
	switch s.Reason {
	case "current", "refreshed":
		if s.Failures != 0 || !s.LastSuccess.Equal(s.LastCheck) || wait < debounce || wait > interval {
			return ErrState
		}
	case "canceled":
		if wait < debounce || wait > interval {
			return ErrState
		}
	case "busy":
		if wait != debounce {
			return ErrState
		}
	case "queued":
		if wait != recovery {
			return ErrState
		}
	case "unavailable", "incomplete", "storage":
		if s.Failures == 0 || wait != retryDelay(s.Failures) {
			return ErrState
		}
	default:
		return ErrState
	}
	return nil
}

// Due includes the exact deadline. The caller checks eligibility separately.
func (s State) Due(now time.Time) bool {
	return s.NextDue.IsZero() || !now.Before(s.NextDue)
}

// Complete returns the next schedule. A queued reservation has a recovery
// deadline in case its worker never finishes. Explicit cancellation restores
// the daily interval while preserving the previous success and failure count.
// An unexpected outcome is a retryable failure and is never stored verbatim.
func (s State) Complete(now time.Time, reason string) State {
	now = now.UTC()
	if now.Before(s.LastCheck) {
		now = s.LastCheck
	}
	s.LastCheck, s.Reason = now, reason
	switch reason {
	case "current", "refreshed":
		s.LastSuccess, s.Failures = now, 0
		s.NextDue = now.Add(interval)
	case "canceled":
		s.NextDue = now.Add(interval)
	case "busy":
		s.NextDue = now.Add(debounce)
	case "queued":
		s.NextDue = now.Add(recovery)
	default:
		if reason != "incomplete" && reason != "storage" {
			s.Reason = "unavailable"
		}
		if s.Failures < math.MaxInt {
			s.Failures++
		}
		s.NextDue = now.Add(retryDelay(s.Failures))
	}
	return s
}

// Expedite coalesces project note edits into one check. Subsequent edits
// cannot postpone a check, bypass error backoff or duplicate a queued job.
func (s State) Expedite(now time.Time) State {
	// A delayed edit from before an operator stop cannot undo the stop.
	afterStop := s.Reason == "canceled" && now.After(s.LastCheck)
	if s.Reason != "current" && s.Reason != "refreshed" && !afterStop {
		return s
	}
	now = now.UTC()
	if now.Before(s.LastCheck) {
		now = s.LastCheck
	}
	if early := now.Add(debounce); early.Before(s.NextDue) {
		s.NextDue = early
	}
	return s
}

// NeedsRefresh is a scheduling hint for entries already validated by
// memory.Store.List. The caller must supply this project's independently
// verified default-branch head. It must also check the saved map separately.
// An unchanged head cannot substitute for memory.Store.ValidateFor.
func NeedsRefresh(notes []memory.Entry, now time.Time, head string) bool {
	oldest := -1
	for i := range notes {
		note := &notes[i]
		if note.Org || !now.Before(note.ExpiresAt) {
			continue
		}
		switch note.Status {
		case memory.Pending:
			return true
		case memory.Active:
			if head == "" || note.BaseSHA != head || note.VerifiedAt.After(now) {
				return true
			}
			if oldest < 0 || note.VerifiedAt.Before(notes[oldest].VerifiedAt) {
				oldest = i
			}
		}
	}
	// All live project proofs have the same verification interval. Applying
	// the dashboard's deadline to the oldest one avoids collecting a set of
	// every evidence path just to answer whether any proof is due.
	return oldest >= 0 && memory.Health(notes[oldest:oldest+1], now).VerificationDue > 0
}
