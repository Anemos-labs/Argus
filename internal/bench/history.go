package bench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// History compares two frozen counter archives. Every difference is after
// minus before. Neither run is resumed or rewritten, even on version changes.
type History struct {
	Before          Identity        `json:"before"`
	After           Identity        `json:"after"`
	Changes         []string        `json:"changes"`
	Compatible      bool            `json:"compatible"`
	ControlsMatched bool            `json:"controls_matched"`
	Complete        bool            `json:"complete"`
	Configs         []HistoryConfig `json:"configs"`
}

// Identity names the recorded experiment. Fixtures excludes image and ordering
// so runtime changes can be distinguished from changed source or ground truth.
type Identity struct {
	PlanID     string `json:"plan_id"`
	Fixtures   string `json:"fixtures"`
	Protocol   string `json:"protocol"`
	Assessment string `json:"assessment"`
	Runtime    string `json:"runtime,omitempty"`
}

type HistoryConfig struct {
	ID     string       `json:"id"`
	Before RunRates     `json:"before"`
	After  RunRates     `json:"after"`
	Delta  Rates        `json:"delta"`
	Paired MatchedRates `json:"paired"`
}

type RunRates struct {
	Metrics
	Completion          *float64 `json:"completion"`
	TokensPerCompletion *float64 `json:"tokens_per_completion"`
	TokensPerTP         *float64 `json:"tokens_per_true_positive"`
}

type Rates struct {
	Completion          *float64 `json:"completion"`
	Precision           *float64 `json:"precision"`
	Recall              *float64 `json:"recall"`
	RecallFloor         *float64 `json:"recall_floor"`
	MedianSeconds       *float64 `json:"median_seconds"`
	TokensPerCompletion *float64 `json:"tokens_per_completion"`
	TokensPerTP         *float64 `json:"tokens_per_true_positive"`
}

type MatchedRates struct {
	Comparison
	DeltaPrecision *float64 `json:"delta_precision"`
	DeltaRecall    *float64 `json:"delta_recall"`
	DeltaTokens    *float64 `json:"delta_tokens"`
}

// Compare reads only results.json from each output directory. It deliberately
// leaves partial studies visible. Only cases completed on both sides contribute
// to paired estimates. A corpus or treatment mismatch produces no estimates.
func Compare(ctx context.Context, beforeDir, afterDir string) (History, error) {
	read := func(dir string) (archive, error) {
		if err := ctx.Err(); err != nil {
			return archive{}, err
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return archive{}, err
		}
		defer root.Close()
		lock, err := lockDirectory(root)
		if err != nil {
			return archive{}, err
		}
		defer lock.Close()
		a, err := readCounters(root)
		if err != nil {
			return archive{}, err
		}
		return a, a.validateCounters()
	}
	before, err := read(beforeDir)
	if err != nil {
		return History{}, fmt.Errorf("baseline counters: %w", err)
	}
	after, err := read(afterDir)
	if err != nil {
		return History{}, fmt.Errorf("candidate counters: %w", err)
	}
	return compareHistory(before, after), nil
}

func identity(p plan) Identity {
	cases := slices.Clone(p.Samples)
	for i := range cases {
		cases[i].Image = ""
	}
	slices.SortFunc(cases, func(l, r sample) int { return strings.Compare(l.ID, r.ID) })
	return Identity{PlanID: digest(p), Fixtures: digest(cases), Protocol: p.Protocol, Assessment: p.Assessment, Runtime: p.runtime()}
}

func compareHistory(before, after archive) History {
	l, r := before.Plan, after.Plan
	out := History{Before: identity(l), After: identity(r), Changes: []string{}, Configs: []HistoryConfig{}, ControlsMatched: true, Compatible: true}
	changed := func(name string, yes bool) {
		if !yes {
			return
		}
		out.Changes = append(out.Changes, name)
		if name != "assessment" {
			out.ControlsMatched = false
		}
		if name == "corpus" || name == "configs" || name == "repeat" {
			out.Compatible = false
		}
	}
	changed("assessment", l.Assessment != r.Assessment)
	changed("protocol", l.Protocol != r.Protocol)
	changed("sleipnir_version", l.Version != r.Version)
	changed("runtime", l.runtime() != r.runtime())
	changed("model", l.Model != r.Model)
	changed("effort", l.Effort != r.Effort)
	changed("budget_usd", l.BudgetUSD != r.BudgetUSD)
	changed("timeout", l.Timeout != r.Timeout)
	changed("repeat", l.Repeat != r.Repeat)
	changed("corpus", out.Before.Fixtures != out.After.Fixtures)
	changed("configs", len(l.Arms) != len(r.Arms) || slices.ContainsFunc(l.Arms, func(a arm) bool { return !slices.Contains(r.Arms, a) }))
	byID := make(map[string]string)
	for _, s := range l.Samples {
		byID[s.ID] = s.Image
	}
	changed("image", !l.FileOnly && !r.FileOnly && slices.ContainsFunc(r.Samples, func(s sample) bool { return byID[s.ID] != "" && byID[s.ID] != s.Image }))
	if !out.Compatible {
		return out
	}
	changed("order", !slices.Equal(l.Arms, r.Arms) || !slices.EqualFunc(l.Samples, r.Samples, func(a, b sample) bool { return a.ID == b.ID }))
	out.Complete = true
	for _, a := range l.Arms {
		b, c := ratesFor(before, a), ratesFor(after, a)
		if b.Completed != b.Planned || c.Completed != c.Planned {
			out.Complete = false
		}
		result := HistoryConfig{ID: a.ID, Before: b, After: c, Delta: Rates{
			Completion:          difference(c.Completion, b.Completion),
			Precision:           difference(c.Precision, b.Precision),
			Recall:              difference(c.Recall, b.Recall),
			RecallFloor:         difference(c.RecallFloor, b.RecallFloor),
			MedianSeconds:       difference(c.MedianSeconds, b.MedianSeconds),
			TokensPerCompletion: difference(c.TokensPerCompletion, b.TokensPerCompletion),
			TokensPerTP:         difference(c.TokensPerTP, b.TokensPerTP),
		}}
		var pre, post score
		var tokens int
		matched := comparePairs(after, before, a, a, func(next, prev attempt) {
			pre, post = pre.add(prev.score), post.add(next.score)
			tokens += (next.InputTokens + next.OutputTokens) - (prev.InputTokens + prev.OutputTokens)
		})
		matched.Left, matched.Right = "after", "before"
		result.Paired = MatchedRates{
			Comparison:     matched,
			DeltaPrecision: difference(ratio(post.TruePositives, post.TruePositives+post.FalsePositives), ratio(pre.TruePositives, pre.TruePositives+pre.FalsePositives)),
			DeltaRecall:    difference(ratio(post.TruePositives, post.TruePositives+post.FalseNegatives), ratio(pre.TruePositives, pre.TruePositives+pre.FalseNegatives)),
			DeltaTokens:    ratio(tokens, matched.Pairs),
		}
		out.Configs = append(out.Configs, result)
	}
	return out
}

func ratesFor(a archive, arm arm) RunRates {
	acc := newAccumulator(arm)
	for _, t := range a.Plan.tasks() {
		if t.arm == arm {
			acc.observe(t, a.Trials[t.key()])
		}
	}
	m := acc.metrics()
	return RunRates{Metrics: m, Completion: ratio(m.Completed, m.Planned), TokensPerCompletion: tokenRate(m, m.Completed), TokensPerTP: tokenRate(m, m.TruePositives)}
}

func tokenRate(m Metrics, den int) *float64 {
	if m.MissingUsage > 0 {
		return nil
	}
	return ratio(m.InputTokens+m.OutputTokens, den)
}

func difference(new, old *float64) *float64 {
	if new == nil || old == nil {
		return nil
	}
	v := *new - *old
	return &v
}

var ErrIncompatible = errors.New("incompatible studies: compare identical fixtures, configurations and repeat counts")

// Markdown returns a portable report without operator paths, image names,
// provider messages, credentials or individual claims.
func (h History) Markdown() string {
	var b strings.Builder
	write := func(s string, v ...any) { fmt.Fprintf(&b, s, v...) }
	write("# Argus benchmark comparison\n\n")
	write("Before `%s` · `%s` · `%s`  \nAfter `%s` · `%s` · `%s`\n\n", h.Before.PlanID, h.Before.Protocol, h.Before.Assessment, h.After.PlanID, h.After.Protocol, h.After.Assessment)
	write("Worker runtime before · %s  \nWorker runtime after · %s\n\n", runtimeLabel(h.Before.Runtime), runtimeLabel(h.After.Runtime))
	if len(h.Changes) > 0 {
		write("Changed settings include %s.\n\n", strings.Join(h.Changes, ", "))
	}
	if !h.Compatible {
		write("**Incompatible studies.** Fixtures, selected configurations and repeat counts must match. No deltas were calculated.\n")
		return b.String()
	}
	if !h.ControlsMatched {
		write("**Controls changed.** Interpret differences as descriptive. A prompt's contribution cannot be isolated. Check scoring semantics if the protocol changed.\n\n")
	}
	if !h.Complete {
		write("**Incomplete studies.** Read completion and recall floor first. Surviving reviews may have a different case mix.\n\n")
	}
	write("Fixture identity `%s`. All differences are after minus before. Lower latency and token use favor the candidate. A dash indicates missing evidence.\n\n", h.Before.Fixtures)
	selected := make([]arm, 0, len(h.Configs))
	for _, c := range h.Configs {
		selected = append(selected, c.Before.arm)
	}
	b.WriteString(panelNotes(selected))
	write("|Config|Run|Done|Failed|Precision|Recall|Recall floor|Median s|p95 s|Tokens / completion|Tokens / TP|Missing usage|\n")
	write("|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, c := range h.Configs {
		for i, v := range []RunRates{c.Before, c.After} {
			write("|%s|%s|%d/%d|%d|%s|%s|%s|%s|%s|%s|%s|%d|\n", c.ID, []string{"Before", "After"}[i], v.Completed, v.Planned, v.Failed, pct(v.Precision), pct(v.Recall), pct(v.RecallFloor), number(v.MedianSeconds), number(v.P95Seconds), number(v.TokensPerCompletion), number(v.TokensPerTP), v.MissingUsage)
		}
	}
	write("\n## Whole-run changes\n\n")
	write("|Config|Completion|Precision|Recall|Recall floor|Median s|Tokens / completion|Tokens / TP|\n")
	write("|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, c := range h.Configs {
		x := c.Delta
		write("|%s|%s|%s|%s|%s|%s|%s|%s|\n", c.ID, points(x.Completion), points(x.Precision), points(x.Recall), points(x.RecallFloor), number(x.MedianSeconds), number(x.TokensPerCompletion), number(x.TokensPerTP))
	}
	write("\n## Matched completed reviews\n\n")
	write("|Config|Pairs|Excluded|Families|Wins / ties / losses|Precision|Recall|Mean ΔF1|95%% interval|Mean Δseconds|Mean Δtokens|\n")
	write("|---|---:|---:|---:|---:|---:|---:|---:|---|---:|---:|\n")
	for _, c := range h.Configs {
		x := c.Paired
		interval := "—"
		if x.Low95 != nil {
			interval = points(x.Low95) + " to " + points(x.High95)
		}
		write("|%s|%d|%d|%d|%d / %d / %d|%s|%s|%s|%s|%s|%s|\n", c.ID, x.Pairs, x.Excluded, x.Clusters, x.Wins, x.Ties, x.Losses, points(x.DeltaPrecision), points(x.DeltaRecall), points(x.DeltaF1), interval, number(x.DeltaSeconds), number(x.DeltaTokens))
	}
	write("\nWhole-run token rates include retries. Pairs use the final completed attempts for the same case and round, excluding failures on either side. Precision and recall pool comments and labels. Mean F1 differences average per-case scores, with silent controls scoring 1. Intervals resample whole fixture families. Twins and repeats share a family. A small number of families can produce narrow intervals even when the difference is uncertain. Check each run's Markdown report for family-level error counts and upper limits.\n")
	return b.String()
}
