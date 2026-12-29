package review

import "github.com/anemos-labs/argus/internal/harness"

// The order sets the priority when different workers fail different rules.
// A single ballot reports the first failure in the original decoder order.
type ballotIssue uint8

const (
	ballotOK ballotIssue = iota
	ballotWorkerID
	ballotSize
	ballotJSON
	ballotSchema
	ballotCheckedEmpty
	ballotCheckedLimit
	ballotFindingsMissing
	ballotFindingsLimit
	ballotLine
	ballotUncheckedPath
	ballotClaimEmpty
	ballotTitleEmpty
	ballotFixEmpty
	ballotTitleLimit
	ballotClaimLimit
	ballotFixLimit
	ballotCategoryLimit
	ballotSeverity
)

// Map only internal codes. Decoding errors, field values and paths stay out
// of the diagnostic even when a malformed ballot supplied them.
var ballotReasons = [...]harness.PanelRejectionReason{
	ballotWorkerID:        "malformed_worker_id",
	ballotSize:            "malformed_size",
	ballotJSON:            "malformed_json",
	ballotSchema:          "malformed_schema",
	ballotCheckedEmpty:    "malformed_checked_empty",
	ballotCheckedLimit:    "malformed_checked_limit",
	ballotFindingsMissing: "malformed_findings_missing",
	ballotFindingsLimit:   "malformed_findings_limit",
	ballotLine:            "malformed_line",
	ballotUncheckedPath:   "malformed_unchecked_path",
	ballotClaimEmpty:      "malformed_claim_empty",
	ballotTitleEmpty:      "malformed_title_empty",
	ballotFixEmpty:        "malformed_fix_empty",
	ballotTitleLimit:      "malformed_title_limit",
	ballotClaimLimit:      "malformed_claim_limit",
	ballotFixLimit:        "malformed_fix_limit",
	ballotCategoryLimit:   "malformed_category_limit",
	ballotSeverity:        "malformed_severity",
}
