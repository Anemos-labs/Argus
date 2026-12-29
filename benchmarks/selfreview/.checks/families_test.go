package bench

import (
	"strings"
	"testing"
)

func TestExamples(t *testing.T) {
	var o oracle
	defer o.finish()
	// Exhaust every sequence up to five observations with three outcomes:
	// pending, successful and clean, or successful with an error to report.
	type totals struct{ complete, affected bool }
	for length := 1; length <= 5; length++ {
		possibilities := 1
		for range length {
			possibilities *= 3
		}
		for encoded := range possibilities {
			seen, errors := 0, 0
			observations := familySet{}
			rest := encoded
			for range length {
				state := rest % 3
				rest /= 3
				if state != 0 {
					seen++
				}
				if state == 2 {
					errors++
				}
				observations.observe("one", state != 0, state == 2)
			}
			n, k := observations.counts()
			if n > 1 || k > n {
				t.Fatal("counted one family more than once")
			}
			got := totals{n == 1, k == 1}
			want := totals{seen == length, seen == length && errors > 0}
			alt := totals{seen > 0, errors > 0}
			o.compare(t, "observation sequence", got, want, alt)
		}
	}
	// Exercise the caller, including a pending repeat and a successful retry.
	a := archive{Plan: plan{Repeat: 2, Arms: []arm{{ID: "B"}}, Samples: []sample{
		{ID: "x-change", Pair: "x", Expected: 1}, {ID: "x-control", Pair: "x"},
		{ID: "y-change", Pair: "y", Expected: 1}, {ID: "y-control", Pair: "y"},
	}}, Trials: map[string][]attempt{}}
	for _, job := range a.Plan.tasks() {
		history := []attempt{{}}
		switch {
		case job.sample.ID == "x-change" && job.round == 1:
			history[0].FalseNegatives = 1
		case job.sample.ID == "x-change" && job.round == 2:
			continue
		case job.sample.ID == "y-control" && job.round == 1:
			history = []attempt{{Failure: "timeout"}, {score: score{FalsePositives: 1}}}
		}
		a.Trials[job.key()] = history
	}
	var counts []string
	for line := range strings.Lines(a.familyReport()) {
		if strings.HasPrefix(line, "|B|") {
			cells := strings.Split(line, "|")
			counts = append(counts, cells[3]+" "+cells[4])
		}
	}
	o.compare(t, "combined, positive and control denominators", counts,
		[]string{"1/2 1/1", "1/2 0/1", "2/2 1/2"},
		[]string{"2/2 2/2", "2/2 1/2", "2/2 1/2"})
}
