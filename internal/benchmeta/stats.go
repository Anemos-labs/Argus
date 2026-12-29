package benchmeta

import (
	"math"
	"math/big"
	"slices"
	"sort"
)

// signP conditions on discordant families. Compute the binomial tail as
// integers and round once. Even 8 corpora of 128 families fit float64's
// positive exponent range for the smallest possible two-sided probability.
func signP(left, right int) *float64 {
	n := left + right
	if n == 0 {
		return nil
	}
	term, sum, k := big.NewInt(1), big.NewInt(1), new(big.Int)
	for i := 1; i <= min(left, right); i++ {
		term.Mul(term, k.SetInt64(int64(n-i+1)))
		term.Quo(term, k.SetInt64(int64(i)))
		sum.Add(sum, term)
	}
	den := new(big.Int).Lsh(big.NewInt(1), uint(n-1))
	p, _ := new(big.Rat).SetFrac(sum, den).Float64()
	p = min(1, p)
	return &p
}

// Holm controls family-wise error under arbitrary dependence. Entirely
// concordant pairs still count toward the number of planned comparisons.
func adjust(pairs []Pair) {
	var indexes []int
	for i, p := range pairs {
		if p.P != nil {
			indexes = append(indexes, i)
		}
	}
	sort.SliceStable(indexes, func(i, j int) bool {
		return *pairs[indexes[i]].P < *pairs[indexes[j]].P
	})
	var previous float64
	for rank, i := range indexes {
		p := min(1, max(previous, *pairs[i].P*float64(len(pairs)-rank)))
		pairs[i].HolmP = &p
		previous = p
	}
}

// A one-sided Hoeffding bound on average first-attempt reliability needs
// independence between families but permits different success probabilities.
func reliabilityLower95(successes, families int) float64 {
	n := float64(families)
	return max(0, float64(successes)/n-math.Sqrt(math.Log(20)/(2*n)))
}

// Interval describes a family-level median in seconds. A missing endpoint
// means even the full observed range falls short of 95% coverage.
type Interval struct {
	Median float64  `json:"median"`
	Low95  *float64 `json:"low_95"`
	High95 *float64 `json:"high_95"`
}

// Largest zero-based rank k for which twice P(Bin(n, .5) <= k) <= .05.
// Values exactly at the median only make this interval more conservative.
func rank95(n int) int {
	if n < 6 {
		return -1
	}
	return sort.Search(n/2+1, func(k int) bool { return *signP(k, n-k) > .05 }) - 1
}

func latency(values []float64, rank int) *Interval {
	slices.Sort(values)
	n := len(values)
	out := Interval{Median: (values[(n-1)/2] + values[n/2]) / 2}
	if rank >= 0 {
		lo, hi := values[rank], values[n-1-rank]
		out.Low95, out.High95 = &lo, &hi
	}
	return &out
}
