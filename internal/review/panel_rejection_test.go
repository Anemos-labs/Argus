package review

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func expectPanelRejection(t *testing.T, goal string, err error, reason harness.PanelRejectionReason, count int) {
	t.Helper()
	var detail *harness.PanelRejection
	if goal != "" || !errors.Is(err, harness.ErrPanelWorkers) || !errors.As(err, &detail) ||
		!detail.Valid() || detail.Reason != reason || strings.Contains(err.Error(), "synthetic-marker") {
		t.Fatalf("expected sanitized %s rejection without a synthesis prompt", reason)
	}
	if count < 0 && detail.Usable != nil || count >= 0 && (detail.Usable == nil || *detail.Usable != count) {
		t.Fatalf("wrong usable count for %s", reason)
	}
}

func TestPanelRejectionBallotPriority(t *testing.T) {
	cfg := Config{Team: 8, Depth: "standard", Panel: true}
	d := changes.Diff{Files: []changes.File{{Path: "quota.py"}}}
	clean := testNominations(t)
	malformed := `{"checked":["quota.py"],"findings":"synthetic-marker"}`
	unrelated := `{"checked":["synthetic-marker.go"],"findings":[]}`
	unanchored := testNominations(t, observation{Path: "quota.py", Line: 7, Severity: "medium", Category: "policy",
		Title: "Sample", Claim: "synthetic-marker", Fix: "sample"})
	for _, tc := range []struct {
		bad    []string
		reason harness.PanelRejectionReason
	}{
		{[]string{unanchored}, "invalid_anchor"},
		{[]string{unrelated, unanchored}, "missing_changed_path"},
		{[]string{unanchored, malformed, unrelated}, "malformed_schema"},
		{[]string{malformed, malformed, malformed, malformed, malformed, malformed, malformed, malformed}, "malformed_schema"},
		{[]string{malformed, unrelated, unanchored, "synthetic-marker"}, "malformed_json"},
	} {
		// Rotate the errors among reviewer IDs and insert in different orders.
		for offset := range cfg.Team {
			for first := range cfg.Team {
				votes := map[string]string{}
				for i := range cfg.Team {
					id := (first + i) % cfg.Team
					raw := clean
					if idx := (id + offset) % cfg.Team; idx < len(tc.bad) {
						raw = tc.bad[idx]
					}
					votes[fmt.Sprint(id)] = raw
				}
				goal, err := panelCoordinator(cfg, d, "source", votes)
				expectPanelRejection(t, goal, err, tc.reason, cfg.Team-len(tc.bad))
			}
		}
	}
	votes := map[string]string{}
	for i := range cfg.Team - 1 {
		votes[fmt.Sprint(i)] = clean
	}
	goal, err := panelCoordinator(cfg, d, "", votes)
	expectPanelRejection(t, goal, err, "worker_count", -1)
	votes["main"] = clean
	goal, err = panelCoordinator(cfg, d, "", votes)
	expectPanelRejection(t, goal, err, "malformed_worker_id", 7)
}

func TestPanelRejectionClaimLimits(t *testing.T) {
	h := newPipelineHistory(t)
	d, err := changes.Read(t.Context(), h.origin, h.fork, h.head)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Team: 8, Depth: "standard", Panel: true}
	// Split unique claims over eight stable ballots. When size is supplied,
	// distribute the ASCII payload evenly after subtracting JSON framing.
	claims := func(n, size int) map[string]string {
		t.Helper()
		const overhead = len(`{"path":"quota.py","line":2,"claim":""}`)
		payload := size - n*overhead - (n - 1) - 2
		byWorker := make([][]observation, cfg.Team)
		for i := range n {
			text := fmt.Sprintf("q%03d", i)
			if size > 0 {
				length := payload / n
				if i < payload%n {
					length++
				}
				text += strings.Repeat("x", length-len(text))
			}
			v := observation{Path: "quota.py", Line: 2, Category: "policy", Severity: "medium", Title: "sample", Claim: text, Fix: "sample"}
			byWorker[i%cfg.Team] = append(byWorker[i%cfg.Team], v)
		}
		votes := map[string]string{}
		for i, ballot := range byWorker {
			votes[fmt.Sprint(i)] = testNominations(t, ballot...)
		}
		return votes
	}
	for _, tc := range []struct {
		n, bytes int
		reason   harness.PanelRejectionReason
	}{
		{160, 0, ""},
		{161, 0, "too_many_claims"},
		{32, 32 << 10, ""},
		{32, 32<<10 + 1, "oversize"},
	} {
		votes := claims(tc.n, tc.bytes)
		goal, err := panelCoordinator(cfg, d, "source", votes)
		if tc.reason != "" {
			expectPanelRejection(t, goal, err, tc.reason, -1)
		} else if err != nil || goal == "" {
			t.Fatalf("exact boundary rejected: %d claims, %d bytes", tc.n, tc.bytes)
		}
	}

	// Seven valid ballots already contain 161 distinct claims. Even when
	// those appear first, the remaining ballot must still be checked.
	overflow := claims(184, 0)
	for i := range cfg.Team {
		id := fmt.Sprint(i)
		saved := overflow[id]
		overflow[id] = `{"checked":["synthetic-marker.go"],"findings":[]}`
		goal, err := panelCoordinator(cfg, d, "source", overflow)
		expectPanelRejection(t, goal, err, "missing_changed_path", cfg.Team-1)
		overflow[id] = saved
	}

	cfg.Restricted = true
	for _, tc := range []struct {
		source string
		reason harness.PanelRejectionReason
	}{
		{strings.Repeat("x", maxEvidencePrompt+1), "oversize"},
		{"synthetic-marker\x00", "invalid_synthesis"},
	} {
		goal, err := panelCoordinator(cfg, d, tc.source, claims(0, 0))
		expectPanelRejection(t, goal, err, tc.reason, -1)
		if !errors.Is(err, ErrEvidenceDiff) {
			t.Fatal("restricted evidence no longer reports its original boundary error")
		}
	}
}
