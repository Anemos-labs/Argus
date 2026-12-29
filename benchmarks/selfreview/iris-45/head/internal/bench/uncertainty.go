package bench

import (
	"fmt"
	"math"
	"strings"
)

// upper95 inverts P(X <= events) = 0.05 for a binomial variable with n
// independent observations. The result is one-sided, including the endpoint
// 1 if all families have an error. The benchmark has at most maxCases families.
func upper95(events, n int) *float64 {
	if n < 1 || n > maxCases || events < 0 || events > n {
		return nil
	}
	hi := 1.0
	switch events {
	case n:
		return &hi
	case 0:
		v := -math.Expm1(math.Log(.05) / float64(n))
		return &v
	}
	// The upper endpoint is above the observed fraction. In that range
	// terms decrease as we walk down from the last included probability.
	choose := 1.0
	for i := 1; i <= events; i++ {
		choose *= float64(n-i+1) / float64(i)
	}
	lo := float64(events) / float64(n)
	for range 55 {
		p := (lo + hi) / 2
		mass := choose * math.Pow(p, float64(events)) * math.Pow(1-p, float64(n-events))
		sum := mass
		for i := events; i > 0; i-- {
			mass *= (float64(i) / float64(n-i+1)) * ((1 - p) / p)
			sum += mass
		}
		if sum > .05 {
			lo = p
		} else {
			hi = p
		}
	}
	return &hi
}

type familyResult struct {
	missing, affected bool
}

type familySet map[string]familyResult

func (f familySet) observe(pair string, done, affected bool) {
	current := familyResult{missing: !done, affected: affected}
	if prior, ok := f[pair]; ok {
		current = merge(prior, current)
	}
	f[pair] = current
}

func (f familySet) counts() (complete, affected int) {
	for _, x := range f {
		if !x.missing {
			complete++
			if x.affected {
				affected++
			}
		}
	}
	return complete, affected
}

// Each underlying family contributes one observation. A selected positive may have
// several labels. Its control, repeats and any retries still belong to the
// same underlying change. A failed or pending cell keeps the relevant family
// out of the denominator until every selected round for that outcome is done.
func (a archive) familyReport() string {
	var b strings.Builder
	b.WriteString("## How much evidence is there?\n\n")
	b.WriteString("|Config|Outcome|Complete / selected families|Affected families|Illustrative 95% upper limit|\n")
	b.WriteString("|---|---|---:|---:|---:|\n")
	tasks := a.Plan.tasks()
	for _, arm := range a.Plan.Arms {
		all, misses, alarms := familySet{}, familySet{}, familySet{}
		for _, t := range tasks {
			if t.arm != arm {
				continue
			}
			x, done := a.completed(t)
			pair := t.sample.Pair
			all.observe(pair, done, x.FalsePositives > 0 || x.FalseNegatives > 0)
			if t.sample.Expected == 0 {
				alarms.observe(pair, done, x.FalsePositives > 0)
			} else {
				misses.observe(pair, done, x.FalseNegatives > 0)
			}
		}
		row := func(label string, f familySet) {
			n, k := f.counts()
			count := "—"
			if n > 0 {
				count = fmt.Sprintf("%d/%d", k, n)
			}
			fmt.Fprintf(&b, "|%s|%s|%d/%d|%s|%s|\n", arm.ID, label, n, len(f), count, pct(upper95(k, n)))
		}
		row("Any false positive or miss", all)
		row("Miss on a regression", misses)
		row("False alarm on a control", alarms)
	}
	rounds := "one review round"
	if a.Plan.Repeat > 1 {
		rounds = fmt.Sprintf("%d review rounds", a.Plan.Repeat)
	}
	fmt.Fprintf(&b, "\nThe plan includes %s per case. Each fixture family counts once per row across all rounds. A family qualifies when every selected review for that outcome completes. A single error in any round marks it affected. The rows overlap. Compare runs with the same selections and number of rounds.\n\n", rounds)
	b.WriteString("The one-sided 95% binomial limit illustrates sampling uncertainty if families were independent draws with a common error probability. Observing zero errors in eight such families still gives an upper limit of 31.2%. These hand-built cases cannot establish a production error rate.\n\n")
	return b.String()
}
