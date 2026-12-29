package harness

import (
	"errors"
	"strings"
)

type PanelRejectionReason string

// PanelRejection explains why completed worker responses could not be sent
// to the coordinator. Usable counts whole ballots that passed every check.
// It is absent for panel-wide limits and synthesis errors.
type PanelRejection struct {
	Reason PanelRejectionReason `json:"reason"`
	Usable *int                 `json:"usable,omitempty"`
}

func (*PanelRejection) Error() string { return ErrPanelWorkers.Error() }
func (*PanelRejection) Unwrap() error { return ErrPanelWorkers }

func (r *PanelRejection) Valid() bool {
	if r == nil {
		return false
	}
	switch r.Reason {
	// Older archives used one code for every malformed ballot.
	case "malformed_ballot", "missing_changed_path", "invalid_anchor",
		"malformed_worker_id", "malformed_size", "malformed_json", "malformed_schema",
		"malformed_checked_empty", "malformed_checked_limit", "malformed_findings_missing", "malformed_findings_limit",
		"malformed_line", "malformed_unchecked_path", "malformed_claim_empty", "malformed_title_empty", "malformed_fix_empty",
		"malformed_title_limit", "malformed_claim_limit", "malformed_fix_limit", "malformed_category_limit", "malformed_severity":
		return r.Usable != nil && *r.Usable >= 0 && *r.Usable < 32
	case "worker_count", "too_many_claims", "oversize", "empty_synthesis", "invalid_synthesis":
		return r.Usable == nil
	}
	return false
}

// The coordinator callback may return arbitrary errors. Copy only validated
// labels and counts, dropping its wrappers, message and mutable count pointer.
func panelRejection(err error, goal string, team int) error {
	if err != nil {
		var detail *PanelRejection
		if !errors.As(err, &detail) || !detail.Valid() {
			return ErrPanelWorkers
		}
		out := &PanelRejection{Reason: detail.Reason}
		if detail.Usable != nil {
			n := *detail.Usable
			if n >= team {
				return ErrPanelWorkers
			}
			out.Usable = &n
		}
		return out
	}
	switch {
	case len(goal) > maxPanelPrompt:
		return &PanelRejection{Reason: "oversize"}
	case strings.TrimSpace(goal) == "":
		return &PanelRejection{Reason: "empty_synthesis"}
	default:
		return &PanelRejection{Reason: "invalid_synthesis"}
	}
}
