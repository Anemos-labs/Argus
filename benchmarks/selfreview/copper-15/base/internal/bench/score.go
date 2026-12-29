package bench

import (
	"github.com/anemos-labs/argus/internal/review"
	"strings"
)

type score struct {
	TruePositives  int `json:"true_positives"`
	FalsePositives int `json:"false_positives"`
	FalseNegatives int `json:"false_negatives"`
	TextMatches    int `json:"text_matches"`
	Duplicates     int `json:"duplicates"`
	Unproven       int `json:"unproven"`
}

func (s score) utility() float64 {
	denom := 2*s.TruePositives + s.FalsePositives + s.FalseNegatives
	if denom == 0 {
		return 1
	}
	return float64(2*s.TruePositives) / float64(denom)
}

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

func evaluate(c fixture, rep *review.Report) score {
	inline := rep.Inline()
	strict := make([][]int, len(inline))
	weak := make([][]int, len(inline))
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
			if at.File != e.Path || !e.re.MatchString(body) {
				continue
			}
			weak[i] = append(weak[i], j)
			if at.Line <= e.End && end >= e.Start {
				strict[i] = append(strict[i], j)
			}
		}
		if len(strict[i]) > 0 {
			candidates++
		}
	}
	tp := maximum(strict, len(c.Expected))
	return score{
		TruePositives:  tp,
		FalsePositives: len(inline) - tp,
		FalseNegatives: len(c.Expected) - tp,
		TextMatches:    maximum(weak, len(c.Expected)),
		Duplicates:     candidates - tp,
		Unproven:       len(rep.Unproven()),
	}
}
