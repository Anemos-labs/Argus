package bench

import (
	"errors"
	"strings"

	"github.com/anemos-labs/argus/internal/review"
)

// score only stores aggregate counts. No generated prose, source snippets or
// generated payloads are retained in the benchmark archive.
type score struct {
	TruePositives  int `json:"true_positives"`
	FalsePositives int `json:"false_positives"`
	FalseNegatives int `json:"false_negatives"`
	TextMatches    int `json:"text_matches"`
	Duplicates     int `json:"duplicates"`
	Unproven       int `json:"unproven"`
}

func (s score) add(other score) score {
	return score{
		TruePositives:  s.TruePositives + other.TruePositives,
		FalsePositives: s.FalsePositives + other.FalsePositives,
		FalseNegatives: s.FalseNegatives + other.FalseNegatives,
		TextMatches:    s.TextMatches + other.TextMatches,
		Duplicates:     s.Duplicates + other.Duplicates,
		Unproven:       s.Unproven + other.Unproven,
	}
}

func (s score) valid(expected int) bool {
	return s.TruePositives >= 0 && s.FalsePositives >= 0 && s.FalseNegatives >= 0 &&
		s.TruePositives+s.FalseNegatives == expected && s.TruePositives <= expected && s.FalseNegatives <= expected &&
		s.TextMatches >= s.TruePositives && s.TextMatches <= expected &&
		s.Duplicates >= 0 && s.Duplicates <= s.FalsePositives &&
		s.Unproven >= 0 && s.Unproven <= maxFindings && s.FalsePositives <= maxFindings &&
		s.TextMatches <= s.TruePositives+s.FalsePositives &&
		s.TruePositives+s.FalsePositives+s.Unproven <= maxFindings
}

// For a single clean control, a silent review is a pass and any actionable
// comment is a false alarm. Aggregate micro-F1 still has no value on 0/0.
func (s score) utility() float64 {
	denom := 2*s.TruePositives + s.FalsePositives + s.FalseNegatives
	if denom == 0 {
		return 1
	}
	return float64(2*s.TruePositives) / float64(denom)
}

// maximum matches predictions to labels one-to-one. An augmenting path avoids
// an order-dependent loss when one finding fits two labels and another fits
// just one. Extra reports for a matched label stay in the FP denominator.
func maximum(edges [][]int, labels int) int {
	owner := make([]int, labels)
	// A generation counter shares one visited array across all predictions.
	visited := make([]int, labels)
	var augment func(pred, generation int) bool
	augment = func(pred, generation int) bool {
		for _, label := range edges[pred] {
			if visited[label] == generation {
				continue
			}
			visited[label] = generation
			if owner[label] == 0 || augment(owner[label]-1, generation) {
				owner[label] = pred + 1
				return true
			}
		}
		return false
	}
	n := 0
	for i := range edges {
		if augment(i, i+1) {
			n++
		}
	}
	return n
}

func evaluate(c fixture, rep *review.Report) (score, diagnostics) {
	inline := rep.Inline()
	strict := make([][]int, len(inline))
	weak := make([][]int, len(inline))
	signals := associations{
		predictions: make([]candidate, len(inline)),
		labels:      make([]int, len(c.Expected)),
		otherLabels: make([]int, len(c.Expected)),
	}
	candidates := 0
	for i, f := range inline {
		// Exclude quoted source and generated payloads. Merely copying a line
		// containing a label keyword is not evidence that it was diagnosed.
		words := []string{f.Title, f.Claim, f.Fix}
		for _, step := range f.Trace {
			words = append(words, step.Note)
		}
		body := strings.Join(strings.Fields(strings.Join(words, " ")), " ")
		at := f.Anchor
		end := at.Line + strings.Count(strings.TrimRight(at.Quote, "\n"), "\n")
		for j, e := range c.Expected {
			// Evaluate each pattern once per comment. Different-file hits
			// never enter either matching graph used for scoring.
			text := e.re.MatchString(body)
			if at.File != e.Path {
				if text {
					signals.differentFile(i, j)
				}
				continue
			}
			location := at.Line <= e.End && end >= e.Start
			signals.record(i, j, location, text)
			if !text {
				continue
			}
			weak[i] = append(weak[i], j)
			if location {
				strict[i] = append(strict[i], j)
			} else {
				signals.predictions[i].gap = nearestGap(at.Line, end, e.Start, e.End)
			}
		}
		if len(strict[i]) > 0 {
			candidates++
		}
	}
	tp := maximum(strict, len(c.Expected))
	s := score{
		TruePositives:  tp,
		FalsePositives: len(inline) - tp,
		FalseNegatives: len(c.Expected) - tp,
		TextMatches:    maximum(weak, len(c.Expected)),
		Duplicates:     candidates - tp,
		Unproven:       len(rep.Unproven()),
	}
	return s, signals.counts(s)
}

// completedReport refuses stale, incomplete and inconsistent reports. An
// unsuccessful attempt must never improve measured precision or specificity.
func completedReport(c fixture, rep *review.Report, base, head, depth string) error {
	if rep == nil || rep.Base != base || rep.Commit != head || rep.Depth != depth {
		return errors.New("report_identity")
	}
	count := rep.Counts
	if rep.Phase != "done" || count.Shards < 1 || count.Files < 1 || count.Open != 0 ||
		count.Mapped != count.Shards || count.Hunted != count.Shards {
		return errors.New("incomplete_report")
	}
	if len(rep.Findings) > maxFindings || count.Leads != len(rep.Findings) || count.Unproven != len(rep.Unproven()) {
		return errors.New("inconsistent_report")
	}
	confirmed := 0
	ids := make(map[string]bool)
	for _, f := range rep.Findings {
		if f.ID == "" || ids[f.ID] {
			return errors.New("inconsistent_report")
		}
		ids[f.ID] = true
		switch f.Status {
		case "confirmed":
			confirmed++
			if len((&review.Report{Findings: []review.Finding{f}}).Inline()) != 1 || f.Anchor == nil || f.Anchor.Line <= 0 || strings.TrimSpace(f.Anchor.Quote) == "" || strings.TrimSpace(f.Claim) == "" {
				return errors.New("invalid_anchor")
			}
			from := f.Anchor.Line
			to := from + strings.Count(strings.TrimRight(f.Anchor.Quote, "\n"), "\n")
			lines := strings.Split(strings.TrimSuffix(string(c.head[f.Anchor.File]), "\n"), "\n")
			if to < from || to > len(lines) || !strings.Contains(normalize(strings.Join(lines[from-1:to], "\n")), normalize(f.Anchor.Quote)) {
				return errors.New("invalid_anchor")
			}
			touches := false
			for _, change := range rep.Changes {
				if change.File != f.Anchor.File {
					continue
				}
				for _, r := range change.Lines {
					if from <= r[1] && to >= r[0] {
						touches = true
					}
				}
			}
			if !touches {
				return errors.New("invalid_anchor")
			}
		case "rejected", "unproven", "disputed", "deferred":
		default:
			return errors.New("inconsistent_report")
		}
	}
	if count.Confirmed != confirmed {
		return errors.New("inconsistent_report")
	}
	return nil
}

func normalize(s string) string { return strings.Join(strings.Fields(s), "") }
