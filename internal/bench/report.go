package bench

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

func (a archive) writeReports(root *os.Root) (Summary, error) {
	if a.Plan.Model != harness.Model || a.Plan.Effort != harness.Effort {
		return Summary{}, errors.New("incompatible benchmark route")
	}
	if err := a.validateCounters(); err != nil {
		return Summary{}, err
	}
	s := a.summarize(time.Now())
	if err := atomicWrite(root, "report.md", []byte(s.markdown(a.familyReport())+a.diagnosticReport()+a.panelStops())); err != nil {
		return Summary{}, err
	}
	return s, saveJSON(root, "summary.json", s)
}

func runtimeLabel(runtime string) string {
	if runtime == FileOnlyRuntime || runtime == EvidenceOnlyRuntime {
		return runtime
	}
	return "Docker"
}

func pct(x *float64) string {
	if x == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", *x*100)
}

func points(x *float64) string {
	if x == nil {
		return "—"
	}
	return fmt.Sprintf("%+.1f pp", *x*100)
}

func tokensPer(m Metrics, den int) string {
	v := tokenRate(m, den)
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.0f", *v)
}

func number(x *float64) string {
	if x == nil {
		return "—"
	}
	return fmt.Sprintf("%.2f", *x)
}

const panelNote = "E uses eight independent sessions followed by a separate coordinator. One trial covers all nine sessions. D and E use the same standard review depth and map. With a checkout, E adds up to 4 KiB of HEAD excerpts. With evidence-only workers, D and E receive the same bounded source evidence.\n\n"

const variantNote = "F, G and H keep E's panel, review depth and map budget. F changes the review wording. G uses a balanced map. H changes both. Compare E with F and G with H for wording, or E with G and F with H for map presentation. Pairwise intervals are descriptive and do not adjust for multiple comparisons.\n\n"

func panelNotes(selected []arm) string {
	var notes string
	for _, a := range selected {
		if a.calibrated() || a.balanced() {
			return panelNote + variantNote
		}
		if a.panel() {
			notes = panelNote
		}
	}
	return notes
}

func (a arm) label() string {
	label := a.Depth
	if a.balanced() {
		label += " + balanced impact map"
	} else if a.Impact {
		label += " + impact map"
	}
	if a.panel() {
		label += " + independent panel"
	}
	if a.calibrated() {
		label += " + calibrated wording"
	}
	return label
}

func (s Summary) markdown(families string) string {
	var b strings.Builder
	write := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	write("# Argus synthetic PR evaluation\n\n")
	write("Sleipnir %s · %s · %s effort · %s\n\n", s.Version, s.Model, s.Effort, s.GeneratedAt.Format(time.RFC3339))
	write("Worker runtime · %s\n\n", runtimeLabel(s.Runtime))
	write("Completed %d/%d trials with %d failed, %d pending and %d retries.\n\n", s.Completed, s.Planned, s.Failed, s.Planned-s.Completed-s.Failed, s.Retries)
	if s.Completed != s.Planned {
		write("**Incomplete run.** Missing trials cannot establish a clean review or a winning configuration.\n\n")
	}
	write("Protocol `%s` · Assessment `%s`  \nCorpus `%s`  \nMatrix `%s`\n\n", s.Protocol, s.Assessment, s.Corpus, s.PlanID)
	write("## Quality\n\n")
	write("|Config|Review|Done|Failed|TP|FP|FN|Precision|Recall|Recall floor|F1|Location|Control alarms|Twin pass|Duplicates|Unproven|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	selected := make([]arm, 0, len(s.Configs))
	for _, m := range s.Configs {
		selected = append(selected, m.arm)
		write("|%s|%s|%d/%d|%d|%d|%d|%d|%s|%s|%s|%s|%s|%d/%d|%d/%d|%d|%d|\n", m.ID, m.label(), m.Completed, m.Planned, m.Failed, m.TruePositives, m.FalsePositives, m.FalseNegatives, pct(m.Precision), pct(m.Recall), pct(m.RecallFloor), pct(m.F1), pct(m.LocationAccuracy), m.FalseAlarms, m.ControlCases, m.PassingTwins, m.CompleteTwins, m.Duplicates, m.Unproven)
	}
	write("\nQuality uses completed trials only. The recall floor includes all planned labels. A dash means unavailable. A label needs a one-to-one match on diagnosis pattern, file and line range. Location measures exact matches among same-file diagnosis matches. Clean controls must receive no actionable comments. Twin passes require perfect positive and control reviews. These synthetic labels are proxies and unmatched findings require human adjudication.\n\n")
	b.WriteString(panelNotes(selected))
	if s.Runtime == EvidenceOnlyRuntime {
		write("## Evidence-only coverage\n\n")
		write("|Config|Attempts|Required change rejected|Supporting evidence rejected|Limited optional maps|\n")
		write("|---|---:|---:|---:|---:|\n")
		for _, m := range s.Configs {
			maps := "—"
			if m.Impact {
				maps = fmt.Sprint(m.LimitedMaps)
			}
			write("|%s|%d|%d|%d|%s|\n", m.ID, m.Attempts, m.Failures["evidence_diff"], m.Failures["evidence_data"], maps)
		}
		write("\nCounts include retries. Required changes that were incomplete, clipped, unsafe or over budget failed the trial. A limited map means the optional dependency map reported partial coverage or truncation. That alone does not fail a review. Other optional excerpt omissions are unmeasured.\n\n")
	}
	b.WriteString(families)
	write("## Resources\n\n")
	write("|Config|Minimum responders|Median s|p95 s|Input tokens|Output tokens|Tokens / completion|Tokens / TP|Billed USD|API list estimate USD|Missing usage|\n")
	write("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range s.Configs {
		write("|%s|%d|%s|%s|%d|%d|%s|%s|%.4f|%.4f|%d|\n", m.ID, m.WorkerMin, number(m.MedianSeconds), number(m.P95Seconds), m.InputTokens, m.OutputTokens, tokensPer(m, m.Completed), tokensPer(m, m.TruePositives), m.CostUSD, m.ListUSD, m.MissingUsage)
	}
	write("\nSuccessful latencies include checkout, analysis and cleanup. Usage totals include failed attempts when reported. Efficiency divides all input and output tokens by completed reviews or true positives. Missing usage suppresses both rates. Subscription list estimates do not represent a bill.\n\n")
	if len(s.Comparisons) > 0 {
		write("## Paired differences\n\n")
		write("|Left − right|Cases|Excluded|Families|Wins|Ties|Losses|Mean ΔF1|95%% interval|Mean Δseconds|\n")
		write("|---|---:|---:|---:|---:|---:|---:|---:|---|---:|\n")
		for _, c := range s.Comparisons {
			interval := "—"
			if c.Low95 != nil {
				interval = points(c.Low95) + " to " + points(c.High95)
			}
			write("|%s − %s|%d|%d|%d|%d|%d|%d|%s|%s|%s|\n", c.Left, c.Right, c.Pairs, c.Excluded, c.Clusters, c.Wins, c.Ties, c.Losses, points(c.DeltaF1), interval, number(c.DeltaSeconds))
		}
		write("\nPairing uses the same case and repeat. Quality differences are percentage points. A silent clean control scores 1 for this comparison. Positive differences favor the left configuration for quality and the right for latency. Intervals are descriptive percentile bootstraps over whole fixture families, grouping repeats and twins. Small samples can yield misleadingly narrow intervals.\n\n")
	}
	if s.Failed+s.Retries > 0 {
		write("## Failed attempts\n\n")
		write("|Config|Reason|Count|\n|---|---|---:|\n")
		for _, m := range s.Configs {
			for _, reason := range failures {
				if n := m.Failures[reason]; n > 0 {
					write("|%s|`%s`|%d|\n", m.ID, reason, n)
				}
			}
		}
		write("\nIncludes earlier failed attempts even if a later retry succeeded.\n\n")
	}
	write("## Cohorts\n\n")
	write("|Split|Suite|Language|Config|Done|TP|FP|FN|F1|Control alarms|\n")
	write("|---|---|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range s.Breakdown {
		write("|%s|%s|%s|%s|%d/%d|%d|%d|%d|%s|%d/%d|\n", m.Split, m.Suite, m.Language, m.ID, m.Completed, m.Planned, m.TruePositives, m.FalsePositives, m.FalseNegatives, pct(m.F1), m.FalseAlarms, m.ControlCases)
	}
	return b.String()
}
