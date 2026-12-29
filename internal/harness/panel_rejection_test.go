package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestPanelRejectionAllowlist(t *testing.T) {
	negative, zero, seven, eight, last, all := -1, 0, 7, 8, 31, 32
	for _, reason := range []PanelRejectionReason{
		"malformed_ballot", "missing_changed_path", "invalid_anchor",
		"malformed_worker_id", "malformed_size", "malformed_json", "malformed_schema",
		"malformed_checked_empty", "malformed_checked_limit", "malformed_findings_missing", "malformed_findings_limit",
		"malformed_line", "malformed_unchecked_path", "malformed_claim_empty", "malformed_title_empty", "malformed_fix_empty",
		"malformed_title_limit", "malformed_claim_limit", "malformed_fix_limit", "malformed_category_limit", "malformed_severity",
	} {
		for _, n := range []*int{&zero, &seven, &last} {
			detail := &PanelRejection{Reason: reason, Usable: n}
			if !detail.Valid() || !errors.Is(detail, ErrPanelWorkers) || errors.Is(detail, ErrPanelSession) {
				t.Fatalf("rejected %s with %d usable votes", reason, *n)
			}
		}
		for _, n := range []*int{nil, &negative, &all} {
			if (&PanelRejection{Reason: reason, Usable: n}).Valid() {
				t.Fatal("accepted invalid usable count")
			}
		}
	}
	for _, reason := range []PanelRejectionReason{"worker_count", "too_many_claims", "oversize", "empty_synthesis", "invalid_synthesis"} {
		if !(&PanelRejection{Reason: reason}).Valid() || (&PanelRejection{Reason: reason, Usable: &zero}).Valid() {
			t.Fatalf("accepted a ballot count for %s or rejected a valid label", reason)
		}
	}
	var absent *PanelRejection
	if absent.Valid() || (&PanelRejection{Reason: "synthetic-marker"}).Valid() ||
		(&PanelRejection{Reason: "malformed_synthetic-marker", Usable: &seven}).Valid() {
		t.Fatal("unknown rejection accepted")
	}
	for _, callback := range []error{
		absent, ErrPanelWorkers, errors.New("synthetic-marker"), &PanelRejection{Reason: "synthetic-marker"},
		&PanelRejection{Reason: "invalid_anchor", Usable: &eight},
		&PanelRejection{Reason: "missing_changed_path", Usable: &last},
	} {
		if got := panelRejection(callback, "", 8); got != ErrPanelWorkers {
			t.Fatal("untrusted callback error or impossible team count escaped")
		}
	}
}

func TestPanelRejectionHistoricalBallot(t *testing.T) {
	const archived = `{"reason":"malformed_ballot","usable":0}`
	var detail PanelRejection
	if json.Unmarshal([]byte(archived), &detail) != nil || !detail.Valid() {
		t.Fatal("legacy rejection no longer readable")
	}
	encoded, err := json.Marshal(panelRejection(&detail, "", 8))
	if err != nil || string(encoded) != archived {
		t.Fatal("legacy rejection changed during validation")
	}
}

func TestPanelRejectionDetachesCallback(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("HTTPS_PROXY", "")
	f := newPanel(t, 8)
	n := 7
	detail := &PanelRejection{Reason: "missing_changed_path", Usable: &n}
	secret := errors.New("synthetic-marker")
	answers, stats, err := Panel(panelContext(t), f.cfg, f.bin, f.auth, f.src, f.parent, f.workers("normal"),
		func(map[string]string) (string, error) {
			return "synthetic-marker", errors.Join(secret, fmt.Errorf("synthetic-marker: %w", detail))
		})
	n, detail.Reason = -1, "synthetic-marker"
	var safe *PanelRejection
	if !errors.As(err, &safe) || !safe.Valid() || safe == detail || safe.Usable == &n ||
		safe.Reason != "missing_changed_path" || *safe.Usable != 7 {
		t.Fatal("panel retained callback-owned data or dropped valid labels")
	}
	if !errors.Is(err, ErrPanelWorkers) || errors.Is(err, secret) || errors.Unwrap(err) != ErrPanelWorkers ||
		err.Error() != ErrPanelWorkers.Error() {
		t.Fatal("unsafe callback error reached the public error chain")
	}
	encoded, marshalErr := json.Marshal(safe)
	if marshalErr != nil || string(encoded) != `{"reason":"missing_changed_path","usable":7}` {
		t.Fatal("rejection disclosed more than a label and count")
	}
	if answers != nil || !stats.Error || stats.Workers != 8 || stats.Steps != 16 || stats.InputTokens != 128 ||
		stats.OutputTokens != 32 || stats.CacheReads != 32 {
		t.Fatal("rejection changed worker accounting")
	}
	if _, stopped, err := f.schedule(); err != nil || stopped != 8 {
		t.Fatal("coordinator started after rejection")
	}
}

func TestPanelRejectionSynthesis(t *testing.T) {
	for _, tc := range []struct {
		goal   string
		reason PanelRejectionReason
	}{
		{" \t\n", "empty_synthesis"},
		{"synthetic-marker\x00", "invalid_synthesis"},
		{"\xff", "invalid_synthesis"},
		{strings.Repeat("x", maxPanelPrompt+1), "oversize"},
	} {
		var detail *PanelRejection
		err := panelRejection(nil, tc.goal, 8)
		if validPanelGoal(tc.goal) || !errors.As(err, &detail) || !detail.Valid() || detail.Reason != tc.reason ||
			detail.Usable != nil || err.Error() != ErrPanelWorkers.Error() {
			t.Fatalf("synthesis rejection lost its %s label", tc.reason)
		}
	}
}
