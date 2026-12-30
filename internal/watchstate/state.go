// Package watchstate tracks PR heads for one opt-in project. The controller
// serializes observations and owns durable storage. All inputs are metadata.
package watchstate

import (
	"cmp"
	"errors"
	"math"
	"slices"

	"github.com/anemos-labs/argus/internal/github"
)

// MaxRevisions bounds a project's lifetime receipts, including baselines.
// Reaching it stops new reservations. Only removing and re-registering the
// project clears history. Evicting old heads would allow duplicate charges.
const MaxRevisions = 1024

var (
	ErrSnapshot = errors.New("incomplete or invalid pull request watch snapshot")
	ErrCapacity = errors.New("project watch revision limit reached")
	ErrState    = errors.New("invalid stored project watch state")
)

// Revision is the billing identity within a project. Changes to a base branch,
// title, or other metadata never create another review of the same head.
type Revision struct {
	Number int    `json:"number"`
	Head   string `json:"head"`
}

// State starts paused. Seen is sorted by PR number and then by head.
// A ready state always has a non-null list, even after an empty baseline.
type State struct {
	Ready bool       `json:"ready"`
	Seen  []Revision `json:"seen"`
}

func (s State) Clone() State {
	s.Seen = slices.Clone(s.Seen)
	return s
}

func (r Revision) valid() bool {
	if r.Number < 1 || r.Number > math.MaxInt32 || (len(r.Head) != 40 && len(r.Head) != 64) {
		return false
	}
	nonzero := false
	for i := range len(r.Head) {
		c := r.Head[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		nonzero = nonzero || c != '0'
	}
	return nonzero
}

func compare(a, b Revision) int {
	if n := cmp.Compare(a.Number, b.Number); n != 0 {
		return n
	}
	return cmp.Compare(a.Head, b.Head)
}

// Validate checks the durable representation before the controller uses it.
func (s State) Validate() error {
	if len(s.Seen) > MaxRevisions || (s.Ready && s.Seen == nil) {
		return ErrState
	}
	for i, r := range s.Seen {
		if !r.valid() || (i > 0 && compare(s.Seen[i-1], r) >= 0) {
			return ErrState
		}
	}
	return nil
}

// Recorded checks a PR and commit in an already validated project ledger.
// A receipt can describe the initial snapshot, a canceled job or a manual
// start. It never implies that a review finished.
func (s State) Recorded(number int, head string) bool {
	_, known := slices.BinarySearchFunc(s.Seen, Revision{Number: number, Head: head}, compare)
	return known
}

// Pause requires a fresh silent baseline on resume, preserving all receipts.
// An ordinary restart can resume the last committed state without calling Pause.
func (s *State) Pause() {
	s.Ready = false
}

// Observe checks a complete, canonical GitHub snapshot. The first snapshot
// after enabling or resuming records all eligible heads without queuing them.
// Drafts remain candidates for a later transition to eligible, even at the
// same head. Subsequent observations return unreserved candidates in snapshot
// order. Deferred candidates can be offered again while still current.
//
// Persist a successful baseline even when Observe returns no candidates.
// Incomplete or invalid observations never change state.
func (s *State) Observe(list github.WatchList) ([]github.WatchPull, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if list.Partial || list.Pulls == nil || len(list.Pulls) > github.MaxWatchPulls {
		return nil, ErrSnapshot
	}
	var pending []github.WatchPull
	for i, p := range list.Pulls {
		r := Revision{Number: p.Number, Head: p.Head}
		if !r.valid() || (i > 0 && list.Pulls[i-1].Number <= p.Number) {
			return nil, ErrSnapshot
		}
		if p.Eligible && !s.Recorded(p.Number, p.Head) {
			pending = append(pending, p)
		}
	}
	if len(pending) > MaxRevisions-len(s.Seen) {
		return nil, ErrCapacity
	}
	if s.Ready {
		return pending, nil
	}
	seen := make([]Revision, len(s.Seen), len(s.Seen)+len(pending))
	copy(seen, s.Seen)
	for _, p := range pending {
		seen = append(seen, Revision{Number: p.Number, Head: p.Head})
	}
	slices.SortFunc(seen, compare)
	s.Seen, s.Ready = seen, true
	return nil, nil
}

// Reserve marks a revision once. The controller must reserve on a clone, save
// it durably, and only then enqueue a newly reserved review. A crash between
// saving and enqueueing may skip work but cannot replay a paid revision.
// Manual reviews can also record a receipt without enabling the watch.
func (s *State) Reserve(number int, head string) (bool, error) {
	if err := s.Validate(); err != nil {
		return false, err
	}
	r := Revision{Number: number, Head: head}
	if !r.valid() {
		return false, ErrSnapshot
	}
	at, known := slices.BinarySearchFunc(s.Seen, r, compare)
	if known {
		return false, nil
	}
	if len(s.Seen) == MaxRevisions {
		return false, ErrCapacity
	}
	seen := make([]Revision, len(s.Seen)+1)
	copy(seen, s.Seen[:at])
	seen[at] = r
	copy(seen[at+1:], s.Seen[at:])
	s.Seen = seen
	return true, nil
}
