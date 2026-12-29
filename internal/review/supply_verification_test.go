package review

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

func supplyEvidenceExample(restricted bool) (webhook.Job, Outcome) {
	out := Outcome{
		Status: "completed", Restricted: restricted, Head: strings.Repeat("a", 40),
		Base: strings.Repeat("b", 40), BaseRef: "main",
		SupplyChain: policy.SupplyChainWithGitlinks(
			[]string{"package.json", ".npmrc", ".github/workflows/release.yml"}, []string{"shared/palette"}),
	}
	j := webhook.Job{ID: "current", Reason: "manual", Number: 4, Head: out.Head, Approval: &webhook.Approval{
		Head: out.Head, Base: out.Base, BaseRef: out.BaseRef, Restricted: restricted,
		SupplyRun: "earlier", SupplyChecks: policy.SupplyChecklist(out.SupplyChain),
	}}
	return j, out
}

func TestSupplyEvidenceExactAndIndependent(t *testing.T) {
	want := []string{"full_diff", "publishers", "versions_integrity", "registries", "build_sources", "imported_code"}
	for _, restricted := range []bool{false, true} {
		j, out := supplyEvidenceExample(restricted)
		out.Status = "running"
		out.applySupplyApproval(j)
		if out.supplyPending() || !slices.Equal(out.SupplyChecks, want) || out.SupplyReviewed != j.Approval.SupplyRun {
			t.Fatal("the exact manual decision was not applied")
		}
		progress := out
		progress.retainCompletedSupply()
		if progress.SupplyReviewed != "" || progress.SupplyChecks != nil || !progress.supplyPending() {
			t.Fatal("a progress snapshot carried an unfinished verification")
		}
		j.Approval.SupplyChecks[0] = "changed-after-admission"
		out.Status = "completed"
		out.retainCompletedSupply()
		if out.supplyPending() || !slices.Equal(out.SupplyChecks, want) || out.SupplyReviewed != "earlier" {
			t.Fatal("the retained evidence aliases a mutable approval")
		}
		raw, err := json.Marshal(out)
		var saved Outcome
		if err != nil || !strings.Contains(string(raw), `"supplyChecks":`) || json.Unmarshal(raw, &saved) != nil ||
			saved.SupplyReviewed != "earlier" || !slices.Equal(saved.SupplyChecks, want) || saved.supplyPending() {
			t.Fatal("structured verification did not survive local history serialization")
		}
		for _, mode := range []string{"all", "high"} {
			if got, _ := gateResult(mode, saved); got != "success" {
				t.Fatalf("verified supply checks blocked an otherwise complete review in %q mode", mode)
			}
		}
		saved.Findings = []Summary{{Severity: "high"}}
		if got, _ := gateResult("high", saved); got != "failure" {
			t.Fatal("supply verification bypassed a finding")
		}
	}
}

func TestSupplyEvidenceRejectsStaleOrIncompleteApproval(t *testing.T) {
	for name, change := range map[string]func(*webhook.Job, *Outcome){
		"automatic":       func(j *webhook.Job, _ *Outcome) { j.Reason = "synchronize" },
		"command":         func(j *webhook.Job, _ *Outcome) { j.Reason = "command" },
		"missing":         func(j *webhook.Job, _ *Outcome) { j.Approval = nil },
		"wrong job head":  func(j *webhook.Job, _ *Outcome) { j.Head = strings.Repeat("c", 40) },
		"wrong head":      func(j *webhook.Job, _ *Outcome) { j.Approval.Head = strings.Repeat("c", 40) },
		"wrong base":      func(j *webhook.Job, _ *Outcome) { j.Approval.Base = strings.Repeat("c", 40) },
		"wrong branch":    func(j *webhook.Job, _ *Outcome) { j.Approval.BaseRef = "Main" },
		"wrong scope":     func(j *webhook.Job, _ *Outcome) { j.Approval.Restricted = !j.Approval.Restricted },
		"empty run":       func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyRun = "" },
		"blank run":       func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyRun = "  " },
		"oversize run":    func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyRun = strings.Repeat("x", 129) },
		"same run":        func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyRun = j.ID },
		"no checklist":    func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyChecks = nil },
		"empty checklist": func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyChecks = []string{} },
		"short":           func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyChecks = j.Approval.SupplyChecks[:3] },
		"duplicated":      func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyChecks[2] = j.Approval.SupplyChecks[1] },
		"reordered":       func(j *webhook.Job, _ *Outcome) { slices.Reverse(j.Approval.SupplyChecks) },
		"unknown check":   func(j *webhook.Job, _ *Outcome) { j.Approval.SupplyChecks[0] = "other" },
		"extra": func(j *webhook.Job, _ *Outcome) {
			j.Approval.SupplyChecks = append(j.Approval.SupplyChecks, "path_list")
		},
		"changed flags": func(_ *webhook.Job, o *Outcome) { o.SupplyChain = policy.SupplyChain([]string{"package.json"}) },
		"unknown flag":  func(_ *webhook.Job, o *Outcome) { o.SupplyChain[0].Name = "other" },
		"partial":       func(_ *webhook.Job, o *Outcome) { o.Status = "partial" },
	} {
		t.Run(name, func(t *testing.T) {
			for _, restricted := range []bool{true, false} {
				j, out := supplyEvidenceExample(restricted)
				out.applySupplyApproval(j)
				change(&j, &out)
				out.applySupplyApproval(j)
				if out.SupplyReviewed != "" || out.SupplyChecks != nil || !out.supplyPending() {
					t.Fatal("invalid evidence replaced or retained an earlier approval")
				}
				if got, _ := gateResult("high", out); got != "action_required" {
					t.Fatal("invalid evidence passed the gate")
				}
			}
		})
	}
}

func TestSupplyEvidenceRetainedOnlyOnCompletion(t *testing.T) {
	for _, status := range []string{"running", "queued", "partial", "failed", "skipped", "canceled", ""} {
		j, out := supplyEvidenceExample(true)
		out.applySupplyApproval(j)
		out.Status = status
		out.retainCompletedSupply()
		if out.SupplyReviewed != "" || out.SupplyChecks != nil || !out.supplyPending() {
			t.Fatalf("kept operator evidence for %q", status)
		}
	}
	j, out := supplyEvidenceExample(false)
	out.SupplyChain = nil
	out.applySupplyApproval(j)
	if out.SupplyReviewed != "" || out.SupplyChecks != nil || out.supplyPending() {
		t.Fatal("a review without supply changes retained an unrelated answer")
	}
}

func TestSupplyEvidenceHistoricalDisplayIsNotAuthorization(t *testing.T) {
	j, historical := supplyEvidenceExample(false)
	historical.SupplyReviewed = j.Approval.SupplyRun
	data, err := json.Marshal(historical)
	var old Outcome
	if err != nil || strings.Contains(string(data), "supplyChecks") || json.Unmarshal(data, &old) != nil ||
		old.SupplyReviewed != j.Approval.SupplyRun || old.SupplyChecks != nil {
		t.Fatal("changed historical display or fabricated structured checks")
	}
	for _, checks := range [][]string{nil, {}, {"full_diff"}, {"versions_integrity"}} {
		old.SupplyChecks = checks
		if got, _ := gateResult("all", old); got != "action_required" || old.SupplyReviewed != j.Approval.SupplyRun {
			t.Fatal("a historical reference authorized a review or was erased by a read")
		}
	}
	old.SupplyChecks = j.Approval.SupplyChecks
	old.SupplyReviewed = ""
	if got, _ := gateResult("all", old); got != "action_required" {
		t.Fatal("an unbound checklist authorized the review")
	}
}

func TestInventoryAttestationNeverCertifiesModelCoverage(t *testing.T) {
	for _, status := range []string{"partial", "running", "failed", "skipped", "canceled"} {
		j, o := supplyEvidenceExample(true)
		o.Status = "running"
		o.SupplyInventory = true
		o.Coverage = &ReviewCoverage{Paths: 6, Verified: 4, Binary: 1, Excluded: 1}
		o.applySupplyApproval(j)
		o.Status = status
		o.retainCompletedSupply()
		if status != "partial" {
			if o.SupplyInventory || o.SupplyReviewed != "" || !o.supplyPending() {
				t.Fatal("aborted review retained supply evidence", status)
			}
			continue
		}
		if !o.SupplyInventory || o.SupplyReviewed != "earlier" || o.supplyPending() {
			t.Fatal("operator's independent decision lost")
		}
		if got, _ := gateResult("all", o); got != "action_required" {
			t.Fatal("partial coverage accepted after supply approval")
		}
		body, _, _, err := GitHubReportBody("o/r", 4, o, "summary")
		if err != nil || !strings.Contains(body, "Partial review") || !strings.Contains(body, "Operator verification recorded") || strings.Contains(body, "Pending dependency") {
			t.Fatal("model coverage conflated with operator verification")
		}
		o.SupplyInventory = false
		o.retainCompletedSupply()
		if o.SupplyReviewed != "" || !o.supplyPending() {
			t.Fatal("legacy partial was promoted")
		}
	}
}
