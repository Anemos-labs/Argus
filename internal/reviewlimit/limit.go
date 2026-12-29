// Package reviewlimit accounts for automatic review starts on one project.
// The caller supplies the clock, serializes decisions, and commits each new
// Usage value before allowing provider work. There are no timers or retries.
package reviewlimit

import (
	"errors"
	"slices"
	"time"
)

const (
	Default = 4
	Max     = 100
)

var (
	ErrInvalid   = errors.New("invalid review limit, usage or identity")
	ErrClock     = errors.New("review limit clock is invalid or behind the recorded day")
	ErrDuplicate = errors.New("review request already counted today")
	ErrLimit     = errors.New("daily review limit reached")
)

// Key identifies a PR revision across automatic triggers or one explicit
// comment command. A redelivery preserves its original identity.
type Key struct {
	Number    int    `json:"number"`
	Head      string `json:"head,omitempty"`
	CommentID int64  `json:"commentId,omitempty"`
}

func (k Key) valid() bool {
	if k.Number <= 0 {
		return false
	}
	if k.Head == "" {
		return k.CommentID > 0
	}
	if k.CommentID != 0 || len(k.Head) != 40 {
		return false
	}
	nonzero := false
	for i := range len(k.Head) {
		c := k.Head[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		nonzero = nonzero || c != '0'
	}
	return nonzero
}

// Usage persists as {} before the first start, then as a UTC day in
// YYYY-MM-DD form and 1..Max distinct keys in dispatch order. Treat Keys
// as read-only. Successful spends allocate a new slice.
//
//	{"day":"2028-02-29","keys":[{"number":7,"commentId":65}]}
type Usage struct {
	Day  string `json:"day,omitempty"`
	Keys []Key  `json:"keys,omitempty"`
}

// Validate checks the full stored record, including expired days. Changing
// the configured limit never invalidates starts already charged to a day.
func (u Usage) Validate() error {
	if len(u.Keys) == 0 && u.Day == "" {
		return nil
	}
	if len(u.Keys) == 0 || len(u.Keys) > Max || len(u.Day) != len(time.DateOnly) {
		return ErrInvalid
	}
	if day, err := time.Parse(time.DateOnly, u.Day); err != nil || day.Year() < 1 {
		return ErrInvalid
	}
	seen := make(map[Key]bool, len(u.Keys))
	for _, k := range u.Keys {
		if !k.valid() || seen[k] {
			return ErrInvalid
		}
		seen[k] = true
	}
	return nil
}

// Used reports starts for display. A backward clock retains the recorded
// count. Call Check or Spend for admission.
func (u Usage) Used(now time.Time) int {
	if u.Day < now.UTC().Format(time.DateOnly) {
		return 0
	}
	return len(u.Keys)
}

// ResetAt returns midnight UTC after the later of the current and stored
// days. A clock rollback cannot make a reset appear earlier.
func (u Usage) ResetAt(now time.Time) time.Time {
	day := now.UTC()
	if u.Day != "" {
		stored, err := time.Parse(time.DateOnly, u.Day)
		if err != nil {
			return time.Time{}
		}
		if stored.After(day) {
			day = stored
		}
	}
	return time.Date(day.Year(), day.Month(), day.Day()+1, 0, 0, 0, 0, time.UTC)
}

// Check reserves nothing. An already counted request reports ErrDuplicate
// even when no capacity remains.
func (u Usage) Check(now time.Time, limit int, key Key) error {
	if limit < 1 || limit > Max || !key.valid() || u.Validate() != nil {
		return ErrInvalid
	}
	utc := now.UTC()
	if utc.IsZero() || utc.Year() < 1 || utc.Year() > 9999 {
		return ErrClock
	}
	today := utc.Format(time.DateOnly)
	switch {
	case u.Day > today:
		return ErrClock
	case u.Day < today:
		return nil
	case slices.Contains(u.Keys, key):
		return ErrDuplicate
	case len(u.Keys) >= limit:
		return ErrLimit
	}
	return nil
}

// Spend returns the original value on failure. On success it records one
// start and discards any earlier day's keys without modifying the receiver.
func (u Usage) Spend(now time.Time, limit int, key Key) (Usage, error) {
	if err := u.Check(now, limit, key); err != nil {
		return u, err
	}
	n := u.Used(now)
	next := Usage{Day: now.UTC().Format(time.DateOnly), Keys: make([]Key, n+1)}
	copy(next.Keys[:n], u.Keys)
	next.Keys[n] = key
	return next, nil
}
