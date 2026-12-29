package bench

import (
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestUpper95InvertsBinomial(t *testing.T) {
	if upper95(0, 0) != nil || upper95(-1, 1) != nil || upper95(2, 1) != nil || upper95(0, maxCases+1) != nil {
		t.Fatal("invalid family counts have no estimate")
	}
	ptrEquals(t, "one clean family", upper95(0, 1), .95)
	ptrEquals(t, "one of two", upper95(1, 2), math.Sqrt(.95))
	ptrEquals(t, "all affected", upper95(2, 2), 1)
	if pct(upper95(0, 8)) != "31.2%" || *upper95(0, 28) < .10 || *upper95(0, 29) > .10 {
		t.Fatal("unexpected zero-event endpoints")
	}
	// Rebuild the CDF independently by adding one Bernoulli trial at a
	// time. Include the largest supported family count and extreme tails.
	for _, n := range []int{1, 2, 4, 8, 29, 59, 128, maxCases} {
		prev := 0.0
		for k := range n {
			p := *upper95(k, n)
			if math.IsNaN(p) || p <= prev || p <= float64(k)/float64(n) || p >= 1 {
				t.Fatalf("nonmonotonic upper endpoint for %d/%d: %g", k, n, p)
			}
			prev = p
			mass := make([]float64, n+1)
			mass[0] = 1
			for m := 1; m <= n; m++ {
				for i := m; i > 0; i-- {
					mass[i] = (1-p)*mass[i] + p*mass[i-1]
				}
				mass[0] *= 1 - p
			}
			total := 0.0
			for _, x := range mass[:k+1] {
				total += x
			}
			if math.Abs(total-.05) > 1e-10 {
				t.Fatalf("upper limit for %d/%d gives CDF %.13f", k, n, total)
			}
		}
	}
}

func TestFamilyReportCountsOnceAcrossBothTwinsAndRounds(t *testing.T) {
	o := testOptions(t)
	o.Repeat = 20
	a := measured(t, o)
	pair := a.Plan.Samples[0].Pair
	for _, task := range a.Plan.tasks() {
		if task.arm.ID != "A" || task.sample.Pair != pair {
			continue
		}
		x := goodAttempt(task)
		x.score = score{FalseNegatives: task.sample.Expected, FalsePositives: 1}
		a.Trials[task.key()] = []attempt{{StartedAt: time.Now(), Failure: "workers"}, x}
	}
	root := testRoot(t, o.Out)
	s, err := a.writeReports(root)
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile(filepath.Join(o.Out, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []string{"Any false positive or miss", "Miss on a regression", "False alarm on a control"} {
		for _, expect := range []string{"|A|" + outcome + "|2/2|1/2|97.5%|", "|B|" + outcome + "|2/2|0/2|77.6%|"} {
			if strings.Count(string(report), expect) != 1 {
				t.Fatal("families counted incorrectly", expect)
			}
		}
	}
	if s.Completed != 160 || s.Retries != 40 || s.Configs[0].FalseAlarms != 20 {
		t.Fatal("original per-trial metrics changed")
	}
	saved, err := ReadSummary(filepath.Join(o.Out, "summary.json"))
	if err != nil || !reflect.DeepEqual(s, saved) {
		t.Fatal("report changed summary schema", err)
	}
}

func TestFamilyReportIncompleteAndMultiLabel(t *testing.T) {
	o := testOptions(t)
	o.Split = "all"
	o.Cases = "reed-21"
	o.Configs = "D"
	o.Repeat = 3
	a := measured(t, o)
	for _, task := range a.Plan.tasks() {
		if task.sample.Expected != 2 {
			t.Fatal("test requires two labels in a single regression")
		}
		a.Trials[task.key()][0].score = score{FalseNegatives: 2}
	}
	report := a.familyReport()
	if !strings.Contains(report, "|D|Miss on a regression|1/1|1/1|100.0%|") ||
		!strings.Contains(report, "|D|False alarm on a control|0/0|—|—|") {
		t.Fatal("multi-label case inflated family count", report)
	}
	key := a.Plan.tasks()[0].key()
	for _, status := range []string{"pending", "timeout"} {
		if status == "pending" {
			delete(a.Trials, key)
		} else {
			a.Trials[key] = []attempt{{StartedAt: time.Now(), Failure: status}}
		}
		report = a.familyReport()
		if !strings.Contains(report, "|D|Miss on a regression|0/1|—|—|") {
			t.Fatal("incomplete family counted as evidence", status)
		}
	}
}

func TestFamilyReportIncompleteTwin(t *testing.T) {
	o := testOptions(t)
	o.Configs = "B"
	o.Limit = 2
	a := measured(t, o)
	for _, task := range a.Plan.tasks() {
		if task.sample.Expected > 0 {
			delete(a.Trials, task.key())
		}
	}
	report := a.familyReport()
	for _, expect := range []string{
		"|B|Any false positive or miss|0/1|—|—|",
		"|B|Miss on a regression|0/1|—|—|",
		"|B|False alarm on a control|1/1|0/1|95.0%|",
	} {
		if !strings.Contains(report, expect) {
			t.Fatal("incorrect eligible families", expect)
		}
	}
}
