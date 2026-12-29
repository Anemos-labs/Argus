package bench

// A unit is one case-round or one whole family. Each checkpoint has a
// single perfect/imperfect status for the unit. Missing evidence at any
// checkpoint takes priority over the statuses that were observed.
type stabilityUnit struct {
	missing   bool
	imperfect [maxStabilityInputs]bool
}

func (c *stabilityCounts) observe(u stabilityUnit, n int) {
	c.Total++
	if u.missing {
		c.NoObservation++
		return
	}
	for i := 2; i < n; i++ {
		if u.imperfect[i] != u.imperfect[1] {
			c.Mixed++
			return
		}
	}
	switch {
	case !u.imperfect[0] && !u.imperfect[1]:
		c.StablePerfect++
	case u.imperfect[0] && u.imperfect[1]:
		c.StableNonPerfect++
	case u.imperfect[0]:
		c.Gained++
	default:
		c.Lost++
	}
}

type stabilityFamily struct {
	stabilityUnit
	changed    bool
	gain, loss [maxStabilityInputs]bool
}

func (f *stabilityFamily) observe(u stabilityUnit, changed bool, n int) {
	f.missing = f.missing || u.missing
	f.changed = f.changed || changed
	for i := range n {
		f.imperfect[i] = f.imperfect[i] || u.imperfect[i]
		f.gain[i] = f.gain[i] || u.imperfect[0] && !u.imperfect[i]
		f.loss[i] = f.loss[i] || !u.imperfect[0] && u.imperfect[i]
	}
}

type stabilityDrift struct {
	Matched            int `json:"matched"`
	Changed            int `json:"any_counter_changed"`
	TP                 int `json:"true_positives_changed"`
	FP                 int `json:"false_positives_changed"`
	FN                 int `json:"false_negatives_changed"`
	Text               int `json:"text_matches_changed"`
	Duplicates         int `json:"duplicates_changed"`
	Unproven           int `json:"unproven_changed"`
	DiagnosticCoverage int `json:"diagnostics_measured"`
	Diagnostics        int `json:"diagnostics_changed"`
	AnchorCoverage     int `json:"anchors_measured"`
	Anchors            int `json:"anchors_changed"`
}

// One original case-round contributes at most one count per field. A
// variation that differs in several fields still contributes one to Changed.
func (d *stabilityDrift) observe(cells []attempt) bool {
	d.Matched++
	first := cells[0]
	changed := false
	var tp, fp, fn, text, duplicates, unproven bool
	haveDiagnostics := first.Diagnostics != nil
	haveAnchors := haveDiagnostics && first.Diagnostics.Anchors != nil
	var diagnosticChange, anchorChange bool
	for _, x := range cells[1:] {
		changed = changed || x.score != first.score
		tp = tp || x.TruePositives != first.TruePositives
		fp = fp || x.FalsePositives != first.FalsePositives
		fn = fn || x.FalseNegatives != first.FalseNegatives
		text = text || x.TextMatches != first.TextMatches
		duplicates = duplicates || x.Duplicates != first.Duplicates
		unproven = unproven || x.Unproven != first.Unproven
		haveDiagnostics = haveDiagnostics && x.Diagnostics != nil
		haveAnchors = haveAnchors && haveDiagnostics && x.Diagnostics.Anchors != nil
		if haveDiagnostics {
			left, right := *first.Diagnostics, *x.Diagnostics
			left.Anchors, right.Anchors = nil, nil
			diagnosticChange = diagnosticChange || left != right
		}
		if haveAnchors {
			anchorChange = anchorChange || *x.Diagnostics.Anchors != *first.Diagnostics.Anchors
		}
	}
	add := func(n *int, yes bool) {
		if yes {
			*n++
		}
	}
	add(&d.Changed, changed)
	add(&d.TP, tp)
	add(&d.FP, fp)
	add(&d.FN, fn)
	add(&d.Text, text)
	add(&d.Duplicates, duplicates)
	add(&d.Unproven, unproven)
	add(&d.DiagnosticCoverage, haveDiagnostics)
	add(&d.Diagnostics, haveDiagnostics && diagnosticChange)
	add(&d.AnchorCoverage, haveAnchors)
	add(&d.Anchors, haveAnchors && anchorChange)
	return changed
}

type stabilityCost struct {
	Measured int      `json:"measured_case_rounds"`
	Original *float64 `json:"original"`
	Variant  *float64 `json:"variant"`
	Delta    *float64 `json:"difference"`
}

type stabilitySum struct {
	measured    int
	base, total float64
}

// Every review includes its failed attempts. Within an all-variants row
// the transformed value is the arithmetic mean over the supplied variants.
func (c *stabilitySum) observe(values []float64) {
	c.measured++
	c.base += values[0]
	for _, x := range values[1:] {
		c.total += x
	}
}

func (c stabilitySum) finish(planned, variants int) stabilityCost {
	if c.measured != planned {
		return stabilityCost{Measured: c.measured}
	}
	before := c.base / float64(planned)
	after := c.total / float64(planned*variants)
	delta := after - before
	return stabilityCost{Measured: c.measured, Original: &before, Variant: &after, Delta: &delta}
}

func stabilityFor(runs []archive, a arm, input int) stabilityRow {
	p := runs[0].Plan
	n := len(runs)
	r := stabilityRow{Arm: a.ID, Input: input}
	families := map[string]*stabilityFamily{}
	var elapsed, usage stabilitySum
	for _, s := range p.Samples {
		f := families[s.Pair]
		if f == nil {
			f = &stabilityFamily{}
			families[s.Pair] = f
		}
		for round := 1; round <= p.Repeat; round++ {
			k := task{arm: a, sample: s, round: round}.key()
			var u stabilityUnit
			var cells [maxStabilityInputs]attempt
			var seconds, tokens [maxStabilityInputs]float64
			haveTime, haveUsage := true, true
			for i, run := range runs {
				rows := run.Trials[k]
				if len(rows) == 0 || rows[len(rows)-1].Failure != "" {
					u.missing = true
					break
				}
				x := rows[len(rows)-1]
				cells[i] = x
				u.imperfect[i] = x.FalsePositives != 0 || x.FalseNegatives != 0
				for _, attempt := range rows {
					haveTime = haveTime && attempt.Seconds > 0
					haveUsage = haveUsage && attempt.UsageKnown
					seconds[i] += attempt.Seconds
					tokens[i] += float64(attempt.InputTokens) + float64(attempt.OutputTokens)
				}
			}
			r.CaseRounds.observe(u, n)
			if u.missing {
				f.missing = true
				continue
			}
			f.observe(u, r.Drift.observe(cells[:n]), n)
			if haveTime {
				elapsed.observe(seconds[:n])
			}
			if haveUsage {
				usage.observe(tokens[:n])
			}
		}
	}
	for _, f := range families {
		r.Families.observe(f.stabilityUnit, n)
		if f.missing {
			continue
		}
		if f.changed {
			r.ChangedFamilies++
		}
		for i := 1; i < n; i++ {
			if f.gain[i] && f.loss[i] {
				r.OpposingFamilies++
				break
			}
		}
	}
	r.Seconds = elapsed.finish(r.CaseRounds.Total, n-1)
	r.Tokens = usage.finish(r.CaseRounds.Total, n-1)
	return r
}
