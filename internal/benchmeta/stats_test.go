package benchmeta

import (
	"math"
	"math/bits"
	"testing"
)

func near(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil || math.IsNaN(*got) || math.Abs(*got-want) > 1e-12 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestExactSignAgainstEnumeratedDirections(t *testing.T) {
	if signP(0, 0) != nil {
		t.Fatal("ties alone cannot support an inference")
	}
	for n := 1; n <= 12; n++ {
		for left := 0; left <= n; left++ {
			right := n - left
			var count int
			for x := range 1 << n {
				k := bits.OnesCount(uint(x))
				if min(k, n-k) <= min(left, right) {
					count++
				}
			}
			near(t, signP(left, right), float64(count)/float64(uint(1)<<n))
		}
	}
	if p := signP(1024, 0); p == nil || *p != math.Ldexp(1, -1023) {
		t.Fatal("smallest valid probability underflowed")
	}
}

func TestHolmCountsEveryPlannedComparison(t *testing.T) {
	input := []float64{.2, .02, .01, .02, .9}
	var pairs []Pair
	for _, v := range input {
		pairs = append(pairs, Pair{P: &v})
	}
	pairs = append(pairs, Pair{})
	adjust(pairs)
	for i, want := range []float64{.6, .1, .06, .1, 1} {
		near(t, pairs[i].HolmP, want)
		near(t, pairs[i].P, input[i])
	}
	if pairs[5].HolmP != nil {
		t.Fatal("imputed p for no discordance")
	}
}

func TestLatencyAndReliabilityBounds(t *testing.T) {
	for n, want := range map[int]int{0: -1, 1: -1, 5: -1, 6: 0, 8: 0, 9: 1, 10: 1, 20: 5} {
		if rank95(n) != want {
			t.Fatalf("n=%d got %d, want %d", n, rank95(n), want)
		}
	}
	short := latency([]float64{3, 1, 2}, rank95(3))
	if short.Median != 2 || short.Low95 != nil || short.High95 != nil {
		t.Fatal(short)
	}
	x := latency([]float64{-5, 5, 0, -2, -1, -4, 3, 1, 2, 4}, rank95(10))
	near(t, &x.Median, .5)
	near(t, x.Low95, -4)
	near(t, x.High95, 4)
	if reliabilityLower95(0, 10) != 0 || reliabilityLower95(1, 1) != 0 ||
		reliabilityLower95(5, 10) >= reliabilityLower95(10, 10) ||
		reliabilityLower95(10, 10) >= reliabilityLower95(100, 100) {
		t.Fatal("incorrect Hoeffding limits")
	}
}
