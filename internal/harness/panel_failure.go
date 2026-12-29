package harness

import (
	"errors"
	"os"
)

type PanelRole string
type PanelStage string
type PanelReason string

// PanelFailure refines ErrPanelSession for private aggregate diagnostics.
// Keep only fixed labels. Never retain a process error, event or identifier.
type PanelFailure struct {
	Role   PanelRole   `json:"role"`
	Stage  PanelStage  `json:"stage"`
	Reason PanelReason `json:"reason"`
}

func (*PanelFailure) Error() string { return ErrPanelSession.Error() }
func (*PanelFailure) Unwrap() error { return ErrPanelSession }

func (r PanelReason) stage() PanelStage {
	switch r {
	case "executable", "checkout", "home":
		return "setup"
	case "start", "exit", "interrupted":
		return "process"
	case "no_output", "missing_result", "invalid_event", "missing_response":
		return "stream"
	case "invalid_result", "reported_error", "unfinished", "empty_usage", "unexpected_stop":
		return "result"
	}
	return ""
}

// Valid verifies all three labels, including the stage/reason pairing.
func (f *PanelFailure) Valid() bool {
	return f != nil && (f.Role == "worker" || f.Role == "coordinator") &&
		f.Stage != "" && f.Stage == f.Reason.stage()
}

func panelSessionFailure(role PanelRole, reason PanelReason) error {
	f := &PanelFailure{Role: role, Stage: reason.stage(), Reason: reason}
	if !f.Valid() {
		return ErrPanelSession
	}
	return f
}

// Classify result.error and result.unfinished without making a copy of the
// diagnostic. The main stream decoder remains responsible for validation.
type panelStatusField uint8

const (
	panelAbsent panelStatusField = iota
	panelEmpty
	panelNonempty
)

func (f *panelStatusField) UnmarshalJSON(raw []byte) error {
	switch {
	case len(raw) < 2 || raw[0] != '"':
		*f = panelAbsent
	case len(raw) == 2:
		*f = panelEmpty
	default:
		*f = panelNonempty
	}
	return nil
}

// The stream may stop the process on a bad event. Prefer the event that
// triggered that stop over a subsequent exit signal. An externally canceled
// worker is handled by the caller before this method is reached.
func (p *panelOutput) failureReason(streamErr error, state *os.ProcessState) PanelReason {
	switch {
	case state == nil:
		return "start"
	case errors.Is(streamErr, errStream):
		if p.result {
			return "invalid_result"
		}
		return "invalid_event"
	case p.result && streamErr != nil:
		if p.panel.terminal != "" {
			return p.panel.terminal
		}
		if !p.main {
			return "missing_response"
		}
		return "invalid_result"
	case !state.Exited():
		return "interrupted"
	case p.n == 0:
		return "no_output"
	case !p.result:
		return "missing_result"
	default:
		return "exit"
	}
}
