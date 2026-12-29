// Package benchmeta compares co-run review settings across disjoint
// synthetic corpora. It only reads frozen benchmark counters.
package benchmeta

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
)

const maxCorpora = 8

// Controls contains only validated public settings. Case, family and image
// identifiers are checked internally and never copied into reports.
type Controls struct {
	Arms       []string      `json:"arms"`
	Split      string        `json:"split"`
	Repeat     int           `json:"rounds"`
	Runtime    string        `json:"runtime"`
	Protocol   string        `json:"protocol"`
	Assessment string        `json:"assessment"`
	Model      string        `json:"model"`
	Effort     string        `json:"effort"`
	Release    string        `json:"sleipnir_version"`
	BudgetUSD  float64       `json:"budget_usd"`
	Timeout    time.Duration `json:"timeout_ns"`
}

func (c Controls) match(next Controls) error {
	switch {
	case !slices.Equal(c.Arms, next.Arms):
		return errors.New("different configurations or order")
	case c.Split != next.Split:
		return errors.New("different splits")
	case c.Runtime != next.Runtime:
		return errors.New("different worker runtimes")
	case c.Assessment != next.Assessment || c.Protocol != next.Protocol || c.Release != next.Release ||
		c.Model != next.Model || c.Effort != next.Effort:
		return errors.New("different assessment, protocol, release or model route")
	case c.Repeat != next.Repeat || c.Timeout != next.Timeout || c.BudgetUSD != next.BudgetUSD:
		return errors.New("different repeat counts, timeouts or budgets")
	}
	return nil
}

type cell struct {
	expected, attempts, unknownUsage, unknownTime, limitedMaps int
	completed                                                  bool
	tp, fp, fn                                                 int
	tokens                                                     int64
	seconds                                                    float64
}

// A family has one row per arm, containing both twins and all rounds.
type family [][]cell

type corpus struct {
	digest   string
	planID   string
	families []family
}

type studies struct {
	controls                                   Controls
	corpora                                    []corpus
	cases                                      map[string]bool
	pairs                                      map[string]bool
	digests                                    map[string]bool
	images                                     map[string]string
	pending, failed, missingUsage, missingTime bool
}

func (s *studies) load(ctx context.Context, dir string) error {
	a, err := bench.ReadFrozen(ctx, dir)
	if err != nil {
		return err
	}
	p := a.Plan
	if len(p.Arms) < 2 {
		return errors.New("each study must co-run at least two configurations")
	}
	identity := a.Identity()
	controls := Controls{
		Split: p.Samples[0].Split, Repeat: p.Repeat, Runtime: identity.Runtime,
		Protocol: p.Protocol, Assessment: p.Assessment, Model: p.Model, Effort: p.Effort,
		Release: p.Version, BudgetUSD: p.BudgetUSD, Timeout: p.Timeout,
	}
	if controls.Runtime == "" {
		controls.Runtime = "docker"
	}
	for _, arm := range p.Arms {
		controls.Arms = append(controls.Arms, arm.ID)
	}
	if len(s.corpora) == 0 {
		s.controls = controls
	} else if err := s.controls.match(controls); err != nil {
		return err
	}
	c := corpus{digest: identity.Fixtures, planID: identity.PlanID}
	index := map[string]int{}
	for _, sample := range p.Samples {
		if sample.Split != controls.Split {
			return errors.New("multiple splits in one study")
		}
		if s.cases[sample.ID] || s.digests[sample.Digest] {
			return errors.New("overlapping case identities or snapshot digests")
		}
		s.cases[sample.ID], s.digests[sample.Digest] = true, true
		if image, exists := s.images[sample.Language]; exists && image != sample.Image {
			return errors.New("different images for the same language")
		}
		s.images[sample.Language] = sample.Image
		idx, ok := index[sample.Pair]
		if !ok {
			if s.pairs[sample.Pair] {
				return errors.New("overlapping family identities")
			}
			s.pairs[sample.Pair] = true
			idx = len(c.families)
			index[sample.Pair] = idx
			c.families = append(c.families, make(family, len(p.Arms)))
		}
		for i, arm := range p.Arms {
			for round := 1; round <= p.Repeat; round++ {
				rows := a.Attempts(arm, sample, round)
				x := cell{expected: sample.Expected, attempts: len(rows)}
				for _, attempt := range rows {
					x.seconds += attempt.Seconds
					x.tokens += int64(attempt.InputTokens) + int64(attempt.OutputTokens)
					if !attempt.UsageKnown {
						x.unknownUsage++
						s.missingUsage = true
					}
					if attempt.Seconds == 0 {
						x.unknownTime++
						s.missingTime = true
					}
					if attempt.MapLimited {
						x.limitedMaps++
					}
				}
				switch {
				case len(rows) == 0:
					s.pending = true
				case rows[len(rows)-1].Failure != "":
					s.failed = true
				default:
					last := rows[len(rows)-1]
					x.completed = true
					x.tp, x.fp, x.fn = last.TruePositives, last.FalsePositives, last.FalseNegatives
				}
				c.families[idx][i] = append(c.families[idx][i], x)
			}
		}
	}
	for _, f := range c.families {
		// ReadFrozen validates distinct twin roles and matching strata if
		// both exist. It also accepts singletons for other use cases.
		if len(f[0]) != 2*p.Repeat {
			return errors.New("every regression requires its clean control and vice versa")
		}
	}
	s.corpora = append(s.corpora, c)
	return nil
}

// ErrIncomplete accompanies a descriptive report. Invalid or mismatched
// studies return no report, even if other inputs were usable.
var ErrIncomplete = errors.New("incomplete observations or unknown usage or duration, inference withheld")

// Compare requires one co-run checkpoint per corpus. Corpus order determines
// the report labels. No path, model answer or free-form metadata is emitted.
func Compare(ctx context.Context, dirs ...string) (Report, error) {
	if len(dirs) < 2 || len(dirs) > maxCorpora {
		return Report{}, fmt.Errorf("supply 2 to %d benchmark output directories", maxCorpora)
	}
	s := studies{
		cases: map[string]bool{}, pairs: map[string]bool{}, digests: map[string]bool{}, images: map[string]string{},
	}
	for i, dir := range dirs {
		if err := s.load(ctx, dir); err != nil {
			return Report{}, fmt.Errorf("input %d: %w", i+1, err)
		}
	}
	r := s.report()
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	if !r.Eligible {
		return r, ErrIncomplete
	}
	return r, nil
}
