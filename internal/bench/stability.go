package bench

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

const maxStabilityInputs = 8

// ErrStabilityIncomplete accompanies a report with missing observations
// or unknown costs. Invalid inputs return no report at all.
var ErrStabilityIncomplete = errors.New("incomplete observations or resource measurements")

// StabilityReport retains only public controls, computed digests, ordinal
// input numbers and aggregate measurements. The first input is the original.
type StabilityReport struct {
	Assessment           string           `json:"assessment"`
	Protocol             string           `json:"protocol"`
	Version              string           `json:"sleipnir_version"`
	Model                string           `json:"model"`
	Effort               string           `json:"effort"`
	Runtime              string           `json:"runtime"`
	BudgetUSD            float64          `json:"budget_usd"`
	Timeout              time.Duration    `json:"timeout_ns"`
	Rounds               int              `json:"rounds"`
	Cases                int              `json:"cases"`
	Families             int              `json:"families"`
	Inputs               []stabilityInput `json:"inputs"`
	ObservationsComplete bool             `json:"observations_complete"`
	ResourcesComplete    bool             `json:"resources_complete"`
	Rows                 []stabilityRow   `json:"rows"`
	Notes                []string         `json:"interpretation"`
}

type stabilityInput struct {
	Index    int    `json:"index"`
	PlanID   string `json:"plan_id"`
	Fixtures string `json:"fixtures"`
	Changed  int    `json:"changed_case_digests"`
	Pending  int    `json:"pending"`
	Failed   int    `json:"failed"`
	Retries  int    `json:"retries"`
}

type stabilityRow struct {
	// Input zero compares the original with all variants simultaneously.
	Input            int             `json:"variant"`
	Arm              string          `json:"arm"`
	CaseRounds       stabilityCounts `json:"case_rounds"`
	Families         stabilityCounts `json:"families"`
	ChangedFamilies  int             `json:"families_with_count_drift"`
	OpposingFamilies int             `json:"families_with_opposing_flips"`
	Drift            stabilityDrift  `json:"case_round_drift"`
	Seconds          stabilityCost   `json:"seconds_per_review"`
	Tokens           stabilityCost   `json:"tokens_per_review"`
}

type stabilityCounts struct {
	Total            int `json:"total"`
	StablePerfect    int `json:"stable_perfect"`
	StableNonPerfect int `json:"stable_non_perfect"`
	Gained           int `json:"gained"`
	Lost             int `json:"lost"`
	Mixed            int `json:"mixed"`
	NoObservation    int `json:"no_observation"`
}

// Strip only the per-case digests and their aggregate. All controls,
// case metadata and scheduling order must still agree. This also covers
// new control fields if the plan schema grows.
func stabilityControls(p plan) string {
	p.Samples = slices.Clone(p.Samples)
	for i := range p.Samples {
		p.Samples[i].Digest = ""
	}
	p.Corpus = ""
	return digest(p)
}

func validateStabilityPlan(p plan) error {
	for _, a := range p.Arms {
		if !a.panel() {
			return errors.New("select only panel configurations E, F, G or H")
		}
	}
	families := map[string]int{}
	seen := map[string]bool{}
	for _, s := range p.Samples {
		if s.Split != "dev" {
			return errors.New("only development studies may be compared")
		}
		if seen[s.Digest] {
			return errors.New("duplicate fixture digest")
		}
		seen[s.Digest] = true
		families[s.Pair]++
	}
	for _, count := range families {
		// ReadFrozen has already checked the roles and matching strata.
		if count != 2 {
			return errors.New("each family requires its regression and control")
		}
	}
	return nil
}

func stabilityInventory(index int, a archive, original plan) (stabilityInput, error) {
	ident := a.Identity()
	item := stabilityInput{Index: index, PlanID: ident.PlanID, Fixtures: ident.Fixtures}
	for i, s := range a.Plan.Samples {
		if s.Digest != original.Samples[i].Digest {
			item.Changed++
		}
	}
	if index > 0 && item.Changed != len(a.Plan.Samples) {
		return stabilityInput{}, errors.New("each variant must change both twins of every selected family")
	}
	for _, t := range a.Plan.tasks() {
		rows := a.Trials[t.key()]
		if len(rows) == 0 {
			item.Pending++
			continue
		}
		item.Retries += len(rows) - 1
		if rows[len(rows)-1].Failure != "" {
			item.Failed++
		}
	}
	return item, nil
}

// Stability compares each dev variant to the original and, for three or
// more inputs, measures whether the same outcomes persist across all of them.
// It never reads fixtures, reviewer answers, credentials or live provider data.
func Stability(ctx context.Context, dirs ...string) (StabilityReport, error) {
	if len(dirs) < 2 || len(dirs) > maxStabilityInputs {
		return StabilityReport{}, fmt.Errorf("supply an original and 1 to %d variation output directories", maxStabilityInputs-1)
	}
	runs := make([]archive, len(dirs))
	inputs := make([]stabilityInput, len(dirs))
	seen := map[string]bool{}
	owners := map[string]string{}
	var controls string
	for i, dir := range dirs {
		a, err := ReadFrozen(ctx, dir)
		if err != nil {
			return StabilityReport{}, fmt.Errorf("input %d: %w", i, err)
		}
		if err := validateStabilityPlan(a.Plan); err != nil {
			return StabilityReport{}, fmt.Errorf("input %d: %w", i, err)
		}
		if i == 0 {
			controls = stabilityControls(a.Plan)
		} else if stabilityControls(a.Plan) != controls {
			return StabilityReport{}, fmt.Errorf("input %d has different controls, case metadata or order", i)
		}
		if seen[a.Plan.Corpus] {
			return StabilityReport{}, fmt.Errorf("input %d repeats a fixture set", i)
		}
		seen[a.Plan.Corpus] = true
		for _, s := range a.Plan.Samples {
			if id, ok := owners[s.Digest]; ok && id != s.ID {
				return StabilityReport{}, fmt.Errorf("input %d reassigns a fixture digest to a different case", i)
			}
			owners[s.Digest] = s.ID
		}
		runs[i] = a
		inputs[i], err = stabilityInventory(i, a, runs[0].Plan)
		if err != nil {
			return StabilityReport{}, fmt.Errorf("input %d: %w", i, err)
		}
	}
	p := runs[0].Plan
	r := StabilityReport{
		Assessment: p.Assessment, Protocol: p.Protocol, Version: p.Version, Model: p.Model, Effort: p.Effort, Runtime: runtimeLabel(p.runtime()),
		BudgetUSD: p.BudgetUSD, Timeout: p.Timeout, Rounds: p.Repeat, Cases: len(p.Samples), Families: len(p.Samples) / 2,
		Inputs: inputs, ObservationsComplete: true, ResourcesComplete: true, Notes: stabilityNotes(),
	}
	for i := range runs {
		if i == 0 && len(runs) == 2 {
			continue
		}
		group := runs
		if i > 0 {
			group = []archive{runs[0], runs[i]}
		}
		for _, a := range p.Arms {
			if err := ctx.Err(); err != nil {
				return StabilityReport{}, err
			}
			row := stabilityFor(group, a, i)
			r.Rows = append(r.Rows, row)
			r.ObservationsComplete = r.ObservationsComplete && row.CaseRounds.NoObservation == 0
			r.ResourcesComplete = r.ResourcesComplete && row.Seconds.Delta != nil && row.Tokens.Delta != nil
		}
	}
	if !r.ObservationsComplete || !r.ResourcesComplete {
		return r, ErrStabilityIncomplete
	}
	return r, nil
}
