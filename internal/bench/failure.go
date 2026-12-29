package bench

import (
	"context"
	"errors"
	"fmt"

	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

// Only emit stable, allowlisted codes. External errors can include model
// responses and local paths. Unknown messages stay opaque, including after
// a provider or harness upgrade. "run" is also the legacy catch-all.
func classifyFailure(err error, stats harness.Stats, team int) (string, *int) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout", nil
	case errors.Is(err, context.Canceled):
		return "interrupted", nil
	case errors.Is(err, review.ErrEvidenceMode):
		return "evidence_mode", nil
	case errors.Is(err, review.ErrEvidenceDiff):
		return "evidence_diff", nil
	case errors.Is(err, review.ErrEvidenceData):
		return "evidence_data", nil
	case errors.Is(err, review.ErrEvidenceJob):
		return "evidence_job", nil
	case errors.Is(err, harness.ErrPanelSession):
		return "panel_session", nil
	case errors.Is(err, harness.ErrPanelEvidence):
		return "panel_evidence", nil
	case errors.Is(err, harness.ErrPanelWorkers):
		return "panel_workers", nil
	case err == nil:
		switch {
		case stats.Error:
			return "stream", nil
		case !stats.Plan || stats.CostUSD != 0:
			return "subscription", nil
		case stats.Check(team) != nil:
			return "workers", nil
		default:
			return "", nil
		}
	}
	msg := err.Error()
	switch msg {
	case "The coordinator returned no valid structured assessment.":
		return "coordinator_answer", nil
	case "The read-only review process did not finish successfully.":
		return "cli", nil
	case "The isolated reviewer profile is unavailable.":
		return "credentials", nil
	case "The checkout does not match the selected revision.", "The checkout moved during review.":
		return "checkout", nil
	case "No verifiable change was available.":
		return "diff", nil
	case "Sleipnir did not report the requested subscription route":
		return "subscription", nil
	case "invalid Sleipnir event stream", "incomplete Sleipnir result":
		return "stream", nil
	case "Sleipnir changed the requested model or effort":
		return "model_drift", nil
	case "Sleipnir did not report a complete run":
		return "missing_result", nil
	case "Sleipnir recorded an error or unfinished work":
		return "unfinished", nil
	}
	const unusable = "Only %d of %d required worker assessments were usable."
	var usable, needed int
	if n, _ := fmt.Sscanf(msg, unusable, &usable, &needed); n == 2 && fmt.Sprintf(unusable, usable, needed) == msg &&
		needed == team && usable >= 0 && usable < needed {
		return "worker_answers", &usable
	}
	if msg == fmt.Sprintf("only %d of %d required review workers responded", stats.Workers, team) {
		return "workers", nil
	}
	return "run", nil
}
