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
	LocationOnly int           `json:"location_only"`
	TextOnly     int           `json:"text_only"`
	NeitherFP    int           `json:"neither_fp"`
	NeitherFN    int           `json:"neither_fn"`
	AmbiguousFP  int           `json:"ambiguous_fp"`
	AmbiguousFN  int           `json:"ambiguous_fn"`
	Anchors      *anchorCounts `json:"anchors,omitempty"`
}

// Missing counts must never appear as measured zeroes. Older attempts
// omit either the entire object or the nested anchor counts.
func (d *diagnostics) UnmarshalJSON(b []byte) error {
	if !reportShape(b, "diagnostics") {
		return errors.New("invalid benchmark diagnostics")
	}
	type counters diagnostics
	var value counters
	if err := json.Unmarshal(b, &value); err != nil {
		return err
	}
	*d = diagnostics(value)
	return nil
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
	if d.Anchors != nil && !d.Anchors.valid(d) {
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
	degree, label           int
	location, text          bool
	gap                     int
	otherDegree, otherLabel int
}

// Count all same-file possibilities before strict matching. A location-only
// or text-only pair is safe to name only if neither endpoint has another
// candidate, including candidates that a strict match already claimed.
type associations struct {
	predictions []candidate
	labels      []int
	otherLabels []int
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

// Count competing pattern matches even when another endpoint was already
// claimed. Only a globally isolated different-file pair may be counted.
func (a associations) differentFile(i, j int) {
	v := &a.predictions[i]
	v.otherDegree++
	v.otherLabel = j
	a.otherLabels[j]++
}

func (a associations) counts(s score) diagnostics {
	d := diagnostics{Anchors: &anchorCounts{}}
	for _, v := range a.predictions {
		switch {
		case v.degree == 0:
			d.NeitherFP++
			if v.otherDegree == 1 && a.labels[v.otherLabel] == 0 && a.otherLabels[v.otherLabel] == 1 {
				d.Anchors.DifferentFile++
			}
		case v.degree != 1 || a.labels[v.label] != 1:
			continue
		case v.location && !v.text:
			d.LocationOnly++
		case v.text && !v.location:
			d.TextOnly++
			d.Anchors.observe(v.gap)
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
	withAnchors                             int
	alignment                               anchorCounts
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
	if d.Anchors != nil {
		t.withAnchors++
		t.alignment.add(*d.Anchors)
	}
}

// This section is derived directly from successful attempts. Summary and
// comparison schemas, denominators and quality gates remain unchanged.
func (a archive) diagnosticReport() string {
	type group struct{ split, suite, arm string }
	rows := map[group]*diagnosticTotals{}
	available, withAnchors := false, false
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
		withAnchors = withAnchors || rows[k].withAnchors > 0
	}
	if !available {
		return ""
	}
	var b, anchorRows strings.Builder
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
				if withAnchors {
					fmt.Fprintf(&anchorRows, "|%s|%s|%s|%d/%d|", split, suite, arm.ID, r.withAnchors, r.completed)
					if r.withAnchors == 0 {
						anchorRows.WriteString(strings.Repeat("—|", 8) + "\n")
					} else {
						c := r.alignment
						fmt.Fprintf(&anchorRows, "%d|%d|%d|%d|%d|%d|%d|%d|\n", c.textOnly(), c.EarlierOne, c.EarlierNear, c.EarlierFar, c.LaterOne, c.LaterNear, c.LaterFar, c.DifferentFile)
					}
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
	if withAnchors {
		b.WriteString("\n## Citation distances\n\n")
		b.WriteString("|Split|Suite|Config|Measured / completed|Text only|Earlier 1|Earlier 2–3|Earlier 4+|Later 1|Later 2–3|Later 4+|Different file|\n")
		b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		b.WriteString(anchorRows.String())
		b.WriteString("\nThe six distance columns partition measured text-only pairs. Earlier and later refer to the citation relative to the expected range. Distance is the difference between the nearest line numbers. Adjacent ranges are one line apart. Different file counts mutually unique pattern hits with no same-file candidate on either side. Each remains in both Neither FP and Neither FN. A shared pattern cannot establish that the comment identified the expected issue.\n")
	}
	return b.String()
}
