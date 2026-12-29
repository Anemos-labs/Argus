package bench

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// diagnostics partitions unmatched predictions and labels. An isolated pair
// contributes one FP and one FN. Duplicates are already stored in score.
// Only integer totals survive evaluation. A nil diagnostics pointer means
// these counts were unavailable, including for pre-diagnostic checkpoints.
type diagnostics struct {
	LocationOnly int `json:"location_only"`
	TextOnly     int `json:"text_only"`
	NeitherFP    int `json:"neither_fp"`
	NeitherFN    int `json:"neither_fn"`
	AmbiguousFP  int `json:"ambiguous_fp"`
	AmbiguousFN  int `json:"ambiguous_fn"`
}

// Missing counts must never appear as measured zeroes. Older attempts
// omit the entire object. New ones supply exactly the six integer fields.
func (d *diagnostics) UnmarshalJSON(b []byte) error {
	if !reportShape(b, "diagnostics") {
		return errors.New("invalid benchmark diagnostics")
	}
	type counters diagnostics
	return json.Unmarshal(b, (*counters)(d))
}

func (d diagnostics) valid(s score) bool {
	if min(d.LocationOnly, d.TextOnly, d.NeitherFP, d.NeitherFN, d.AmbiguousFP, d.AmbiguousFN) < 0 ||
		max(d.LocationOnly, d.TextOnly, d.NeitherFP, d.NeitherFN, d.AmbiguousFP, d.AmbiguousFN) > maxFindings {
		return false
	}
	pairs := d.LocationOnly + d.TextOnly
	if pairs+d.NeitherFP+d.AmbiguousFP+s.Duplicates != s.FalsePositives ||
		pairs+d.NeitherFN+d.AmbiguousFN != s.FalseNegatives {
		return false
	}
	// Every isolated text-only pair necessarily increases the weak optimum.
	// Only remaining connected endpoints can contribute additional matches.
	extra := s.TextMatches - s.TruePositives - d.TextOnly
	if extra < 0 || extra > min(d.AmbiguousFN, d.AmbiguousFP+s.Duplicates) {
		return false
	}
	// Without a strict match no duplicate or already claimed candidate is
	// possible. Two single endpoints would form an isolated pair.
	if s.TruePositives == 0 {
		n := d.AmbiguousFP + d.AmbiguousFN
		return s.Duplicates == 0 && (n == 0 || (n >= 3 && d.AmbiguousFP > 0 && d.AmbiguousFN > 0))
	}
	return true
}

type candidate struct {
	degree, label  int
	location, text bool
}

// Count all same-file possibilities before strict matching. A location-only
// or text-only pair is safe to name only if neither endpoint has another
// candidate, including candidates that a strict match already claimed.
type associations struct {
	predictions []candidate
	labels      []int
}

func (a associations) record(i, j int, location, text bool) {
	if !location && !text {
		return
	}
	v := &a.predictions[i]
	v.degree++
	v.label, v.location, v.text = j, location, text
	a.labels[j]++
}

func (a associations) counts(s score) diagnostics {
	var d diagnostics
	for _, v := range a.predictions {
		switch {
		case v.degree == 0:
			d.NeitherFP++
		case v.degree != 1 || a.labels[v.label] != 1:
			continue
		case v.location && !v.text:
			d.LocationOnly++
		case v.text && !v.location:
			d.TextOnly++
		}
	}
	for _, degree := range a.labels {
		if degree == 0 {
			d.NeitherFN++
		}
	}
	// The residual counts are invariant to tie-breaking among optimal
	// matchings. An unmatched strict candidate stays a duplicate FP.
	pairs := d.LocationOnly + d.TextOnly
	d.AmbiguousFP = s.FalsePositives - s.Duplicates - pairs - d.NeitherFP
	d.AmbiguousFN = s.FalseNegatives - pairs - d.NeitherFN
	return d
}

type diagnosticTotals struct {
	diagnostics
	completed, measured, fp, fn, duplicates int
}

func (t *diagnosticTotals) observe(a attempt) {
	t.completed++
	d := a.Diagnostics
	if d == nil {
		return
	}
	t.measured++
	t.fp += a.FalsePositives
	t.fn += a.FalseNegatives
	t.duplicates += a.Duplicates
	t.LocationOnly += d.LocationOnly
	t.TextOnly += d.TextOnly
	t.NeitherFP += d.NeitherFP
	t.NeitherFN += d.NeitherFN
	t.AmbiguousFP += d.AmbiguousFP
	t.AmbiguousFN += d.AmbiguousFN
}

// This section is derived directly from successful attempts. Summary and
// comparison schemas, denominators and quality gates remain unchanged.
func (a archive) diagnosticReport() string {
	type group struct{ split, suite, arm string }
	rows := map[group]*diagnosticTotals{}
	available := false
	for _, task := range a.Plan.tasks() {
		x, ok := a.completed(task)
		if !ok {
			continue
		}
		k := group{task.sample.Split, task.sample.Suite, task.arm.ID}
		if rows[k] == nil {
			rows[k] = new(diagnosticTotals)
		}
		rows[k].observe(x)
		available = available || x.Diagnostics != nil
	}
	if !available {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Unmatched comments and labels\n\n")
	b.WriteString("|Split|Suite|Config|Measured / completed|FP|FN|Location only|Text only|Duplicates|Neither FP|Neither FN|Ambiguous FP|Ambiguous FN|\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, split := range splits {
		for _, suite := range suites {
			for _, arm := range a.Plan.Arms {
				r := rows[group{split, suite, arm.ID}]
				if r == nil {
					continue
				}
				fmt.Fprintf(&b, "|%s|%s|%s|%d/%d|", split, suite, arm.ID, r.measured, r.completed)
				if r.measured == 0 {
					b.WriteString(strings.Repeat("—|", 9) + "\n")
					continue
				}
				fmt.Fprintf(&b, "%d|%d|%d|%d|%d|%d|%d|%d|%d|\n", r.fp, r.fn, r.LocationOnly, r.TextOnly, r.duplicates, r.NeitherFP, r.NeitherFN, r.AmbiguousFP, r.AmbiguousFN)
			}
		}
	}
	b.WriteString("\nCounts cover completed reviews with diagnostics. Each location-only or text-only pair adds one FP and one FN. Both endpoints must have a single same-file candidate across the two checks. Duplicates count as FP. Neither means no candidate shared a line range or diagnosis pattern. Ambiguous counts include competing or already claimed candidates. A shared location alone cannot establish that the review identified the intended issue.\n")
	return b.String()
}
