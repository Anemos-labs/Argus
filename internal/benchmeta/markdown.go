package benchmeta

import (
	"fmt"
	"strings"
)

func percent(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", *v*100)
}

func probability(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.5g", *v)
}

func duration(v *Interval) string {
	if v == nil {
		return "—"
	}
	if v.Low95 == nil {
		return fmt.Sprintf("%.3f [—]", v.Median)
	}
	return fmt.Sprintf("%.3f [%.3f, %.3f]", v.Median, *v.Low95, *v.High95)
}

func delta(p Pair) string {
	if p.DeltaMin == p.DeltaMax {
		return fmt.Sprintf("%+.2f pp", 100*p.DeltaMin)
	}
	return fmt.Sprintf("[%+.2f, %+.2f] pp", 100*p.DeltaMin, 100*p.DeltaMax)
}

// Markdown emits validated labels and aggregate measurements only.
func (r Report) Markdown() string {
	var b strings.Builder
	write := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	c := r.Controls
	write("# Cross-corpus review comparison\n\n")
	write("%d studies · %d families · %s · rounds per case %d · %s\n\n", len(r.Corpora), r.Pooled.Families, c.Split, c.Repeat, c.Runtime)
	if !r.Eligible {
		write("**Descriptive counts only.** Inference and resource estimates withheld for %s.\n\n", strings.Join(r.Reasons, ", "))
	}
	write("%s at %s effort · Sleipnir %s · %s · %s · $%g budget and %s timeout per review\n\n",
		c.Model, c.Effort, c.Release, c.Protocol, c.Assessment, c.BudgetUSD, c.Timeout)
	write("|Study|Fixture digest prefix|Plan digest prefix|Families|\n|---|---|---|---:|\n")
	for _, g := range r.Corpora {
		write("|%s|%.12s|%.12s|%d|\n", g.Label, g.Fixtures, g.PlanID, g.Families)
	}
	groups := append([]Group{r.Pooled}, r.Corpora...)
	write("\n## Review quality\n\n")
	write("|Study|Arm|Pass / families|Undecided|TP|FP|FN|Precision|Recall|Recall floor|Alarms / controls|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, g := range groups {
		for _, a := range g.Arms {
			write("|%s|%s|%d/%d|%d|%d|%d|%d|%s|%s|%s|%d/%d|\n", g.Label, a.ID, a.Passed, g.Families,
				a.Undecided, a.TP, a.FP, a.FN, percent(a.Precision), percent(a.Recall), percent(a.RecallFloor), a.Alarms, a.Controls)
		}
	}
	write("\n## Completion and resource use\n\n")
	write("|Study|Arm|Done / planned|Failed|Pending|Retries|Unknown usage / time|Limited maps|First try / families|95%% lower|Tokens / review|Median seconds [95%% limits]|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, g := range groups {
		for _, a := range g.Arms {
			tokens := "—"
			if a.MeanTokens != nil {
				tokens = fmt.Sprintf("%.0f", *a.MeanTokens)
			}
			write("|%s|%s|%d/%d|%d|%d|%d|%d / %d|%d|%d/%d|%s|%s|%s|\n", g.Label, a.ID, a.Completed, a.Planned,
				a.Failed, a.Pending, a.Retries, a.MissingUsage, a.MissingTime, a.LimitedMaps, a.FirstPass, g.Families,
				percent(a.FirstPassLow95), tokens, duration(a.Seconds))
		}
	}
	write("\n## Paired family outcomes\n\n")
	write("Differences are left minus right. Positive pass-rate differences favor the left arm. Negative time differences mean less elapsed time for the left arm. A dash indicates an unavailable or inapplicable estimate.\n\n")
	write("|Study|Pair|Left only|Right only|Both pass|Both fail|Incomplete|Pass difference|Sign p|Holm p|Median Δ seconds [95%% limits]|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, g := range groups {
		for _, p := range g.Pairs {
			write("|%s|%s − %s|%d|%d|%d|%d|%d|%s|%s|%s|%s|\n", g.Label, p.Left, p.Right,
				p.LeftOnly, p.RightOnly, p.BothPassed, p.BothFailed, p.Incomplete, delta(p), probability(p.P), probability(p.HolmP), duration(p.Seconds))
		}
	}
	write("\n## Interpretation\n\n")
	for _, note := range r.Notes {
		write("- %s\n", note)
	}
	return b.String()
}
