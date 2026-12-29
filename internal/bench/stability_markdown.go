package bench

import (
	"fmt"
	"strings"
)

func stabilityNotes() []string {
	return []string{
		"Input 0 is the original. Each other input is one development variation. In comparison rows, variant 0 means all variations together. These are repeated observations of the same examples.",
		"A case-round is perfect with no actionable false positives or missed labels. A family is perfect only when both twins are perfect in every round. Any missing review makes its unit unobserved.",
		"Stable outcomes keep the original perfect or non-perfect status. Gained and lost require a flip in every variant. Mixed means variants disagree on this status.",
		"Count drift compares matching case-rounds. Any changed counter counts once per field even across several variants. Diagnostic and citation counts use only their measured subsets.",
		"Opposing flips mean one member gained and another lost in the same family and variant. Elapsed seconds and tokens include retries. Estimates require complete paired coverage for that resource and row.",
		"Differences are variation minus original. The all-variations estimate averages the supplied variants. Counter agreement cannot establish semantic agreement or verify what transformations occurred. No independence or statistical significance is assumed.",
	}
}

func stabilityLabel(i int) string {
	if i == 0 {
		return "All"
	}
	return fmt.Sprintf("Variant %d", i)
}

func stabilityCoverage(changed, measured int) string {
	if measured == 0 {
		return "—"
	}
	return fmt.Sprintf("%d/%d", changed, measured)
}

func stabilityValues(c stabilityCost, planned int) string {
	if c.Delta == nil {
		return fmt.Sprintf("%d/%d|—|—|—", c.Measured, planned)
	}
	return fmt.Sprintf("%d/%d|%.3f|%.3f|%+.3f", c.Measured, planned, *c.Original, *c.Variant, *c.Delta)
}

// Markdown uses computed identifiers and validated settings, never input
// paths, individual case IDs, source text or generated reviewer messages.
func (r StabilityReport) Markdown() string {
	var out strings.Builder
	write := func(format string, args ...any) { fmt.Fprintf(&out, format, args...) }
	write("# Development review stability\n\n")
	write("Families %d · Cases %d · Rounds %d · Variations %d · %s\n\n", r.Families, r.Cases, r.Rounds, len(r.Inputs)-1, r.Runtime)
	write("%s at %s effort · Sleipnir %s · %s · %s · $%g budget per review · %s timeout\n\n", r.Model, r.Effort, r.Version, r.Protocol, r.Assessment, r.BudgetUSD, r.Timeout)
	if !r.ObservationsComplete {
		write("**Incomplete reviews.** Missing family members appear under No observation. Drift counts apply only to matched case-rounds.\n\n")
	}
	if !r.ResourcesComplete {
		write("**Incomplete resource coverage.** A dash indicates a withheld or unavailable estimate.\n\n")
	}
	write("|Input|Fixture digest prefix|Plan digest prefix|Changed cases|Pending|Failed|Retries|\n")
	write("|---|---|---|---:|---:|---:|---:|\n")
	for _, v := range r.Inputs {
		label := stabilityLabel(v.Index)
		if v.Index == 0 {
			label = "Original"
		}
		write("|%s|%.12s|%.12s|%d|%d|%d|%d|\n", label, v.Fixtures, v.PlanID, v.Changed, v.Pending, v.Failed, v.Retries)
	}
	for _, family := range []bool{true, false} {
		if family {
			write("\n## Family outcomes\n\n")
		} else {
			write("\n## Case-round outcomes\n\n")
		}
		write("|Variation|Arm|Total|Stable perfect|Stable non-perfect|Gained|Lost|Mixed|No observation|\n")
		write("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, row := range r.Rows {
			c := row.CaseRounds
			if family {
				c = row.Families
			}
			write("|%s|%s|%d|%d|%d|%d|%d|%d|%d|\n", stabilityLabel(row.Input), row.Arm, c.Total, c.StablePerfect, c.StableNonPerfect, c.Gained, c.Lost, c.Mixed, c.NoObservation)
		}
	}
	write("\n## Matched count drift\n\n")
	write("Each column counts changes from the original. Diagnostic and citation columns show changed / measured case-rounds. The last two columns count complete families.\n\n")
	write("|Variation|Arm|Matched|Any score count|TP|FP|FN|Text|Duplicates|Unproven|Diagnostic|Citation|Families changed|Opposing flips|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range r.Rows {
		d := row.Drift
		write("|%s|%s|%d|%d|%d|%d|%d|%d|%d|%d|%s|%s|%d|%d|\n", stabilityLabel(row.Input), row.Arm, d.Matched, d.Changed, d.TP, d.FP, d.FN, d.Text, d.Duplicates, d.Unproven, stabilityCoverage(d.Diagnostics, d.DiagnosticCoverage), stabilityCoverage(d.Anchors, d.AnchorCoverage), row.ChangedFamilies, row.OpposingFamilies)
	}
	write("\n## Paired mean cost per review\n\n")
	write("|Variation|Arm|Time coverage|Original s|Variant s|Δ s|Usage coverage|Original tokens|Variant tokens|Δ tokens|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, row := range r.Rows {
		write("|%s|%s|%s|%s|\n", stabilityLabel(row.Input), row.Arm, stabilityValues(row.Seconds, row.CaseRounds.Total), stabilityValues(row.Tokens, row.CaseRounds.Total))
	}
	write("\n## Interpretation\n\n")
	for _, note := range r.Notes {
		write("- %s\n", note)
	}
	return out.String()
}
