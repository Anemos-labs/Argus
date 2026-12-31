package bench

import (
	"math"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

// Use the same plan identity the preview actually exposes.
func PlanID(o Options) (string, error) {
	preview, err := Preview(o)
	return preview.PlanID, err
}

func testOptions(t *testing.T) Options {
	t.Helper()
	o := Defaults()
	o.Corpus = "../../benchmarks/fixtures"
	o.Out = t.TempDir()
	o.Work = t.TempDir()
	o.Configs = "A,B"
	o.Limit = 4
	return o
}

func newTestArchive(t *testing.T, o Options) archive {
	t.Helper()
	p, _, err := o.prepareMatrix()
	if err != nil {
		t.Fatal(err)
	}
	return archive{Plan: p, Trials: map[string][]attempt{}}
}

func goodAttempt(t task) attempt {
	return attempt{
		score: score{TruePositives: t.sample.Expected, TextMatches: t.sample.Expected},
		Stats: harness.Stats{
			Plan: true, CostUSD: 0, ListUSD: .25, Steps: 4, Workers: t.arm.Team, InputTokens: 400, OutputTokens: 100,
		},
		StartedAt: time.Unix(1, 0).UTC(), UsageKnown: true, Seconds: 2,
	}
}

func ptrEquals(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s is unexpectedly null", name)
	}
	if math.Abs(*got-want) > 1e-10 {
		t.Errorf("%s = %.7f, want %.7f", name, *got, want)
	}
}

func TestMetricsPairedComparisonsAndGates(t *testing.T) {
	o := testOptions(t)
	a := newTestArchive(t, o)
	i := 0
	for _, task := range a.Plan.tasks() {
		x := goodAttempt(task)
		if task.arm.ID == "B" {
			// Two positive misses and two false alarms. Silent predictions
			// on a failed run would never be allowed into this comparison.
			x.score = score{FalseNegatives: task.sample.Expected}
			if task.sample.Expected == 0 {
				x.FalsePositives = 1
			}
			i++
			x.Seconds = float64(i)
		}
		a.Trials[task.key()] = []attempt{x}
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	s := a.summarize(time.Now())
	if s.Completed != 8 || s.Planned != 8 || s.Failed != 0 || len(s.Configs) != 2 || len(s.Comparisons) != 1 {
		t.Fatalf("unexpected matrix %+v", s)
	}
	perfect, poor := s.Configs[0], s.Configs[1]
	ptrEquals(t, "precision", perfect.Precision, 1)
	ptrEquals(t, "recall", perfect.Recall, 1)
	ptrEquals(t, "F1", perfect.F1, 1)
	ptrEquals(t, "twin pass", perfect.TwinPassRate, 1)
	ptrEquals(t, "negative alarm rate", poor.CleanFalseAlarmRate, 1)
	ptrEquals(t, "poor twin pass", poor.TwinPassRate, 0)
	ptrEquals(t, "median", poor.MedianSeconds, 2.5)
	ptrEquals(t, "p95", poor.P95Seconds, 4)
	if poor.LocationAccuracy != nil || poor.ListUSD != 1 || poor.CostUSD != 0 || poor.InputTokens != 1600 || poor.OutputTokens != 400 {
		t.Fatal("incorrect resource attribution")
	}
	c := s.Comparisons[0]
	if c.Clusters != 2 || c.Pairs != 4 || c.Wins != 4 || c.Ties+c.Losses+c.Excluded != 0 {
		t.Fatal(c)
	}
	ptrEquals(t, "paired mean", c.DeltaF1, 1)
	ptrEquals(t, "paired latency", c.DeltaSeconds, -.5)
	ptrEquals(t, "lower", c.Low95, 1)
	ptrEquals(t, "upper", c.High95, 1)
	if err := o.Gate.Check(s); err != nil {
		t.Fatal(err)
	}
	o.Gate.MinF1 = .5
	if err := o.Gate.Check(s); err == nil {
		t.Fatal("low F1 passed")
	}
	o.Gate = Defaults().Gate
	o.Gate.MaxControlFPR = 0
	if err := o.Gate.Check(s); err == nil {
		t.Fatal("false alarm gate passed")
	}
}

func TestMissingFailuresAndRepeatedFamilies(t *testing.T) {
	o := testOptions(t)
	o.Repeat = 2
	a := newTestArchive(t, o)
	omitted, failed := false, false
	for _, task := range a.Plan.tasks() {
		if task.arm.ID == "B" && task.sample.Expected != 0 {
			if !omitted {
				omitted = true
				continue
			}
			if !failed {
				failed = true
				a.Trials[task.key()] = []attempt{{StartedAt: time.Unix(1, 0).UTC(), Failure: "workers"}}
				continue
			}
		}
		a.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	s := a.summarize(time.Now())
	if s.Completed != 14 || s.Failed != 1 || s.Planned != 16 || s.Configs[1].MissingUsage != 1 {
		t.Fatal("failure accounting")
	}
	c := s.Comparisons[0]
	if c.Pairs != 6 || c.Ties != 6 || c.Excluded != 2 || c.Clusters != 2 {
		t.Fatalf("repeats must cluster by family: %+v", c)
	}
	ptrEquals(t, "completed recall", s.Configs[1].Recall, 1)
	ptrEquals(t, "recall floor", s.Configs[1].RecallFloor, .5)
	if err := o.Gate.Check(s); err == nil {
		t.Fatal("incomplete matrix passed")
	}
	if len(a.pending(false)) != 1 || len(a.pending(true)) != 2 {
		t.Fatal("retry selection changed")
	}
}

func TestNoPredictionsNoPrecisionAndMissingControlGate(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A"
	o.Limit = 2
	a := newTestArchive(t, o)
	for _, task := range a.Plan.tasks() {
		x := goodAttempt(task)
		x.score = score{FalseNegatives: task.sample.Expected}
		a.Trials[task.key()] = []attempt{x}
	}
	s := a.summarize(time.Now())
	if s.Configs[0].Precision != nil {
		t.Fatal("undefined precision must be null")
	}
	ptrEquals(t, "F1", s.Configs[0].F1, 0)
	ptrEquals(t, "clean alarm rate", s.Configs[0].CleanFalseAlarmRate, 0)
	o.Gate.MinPrecision = 0
	if err := o.Gate.Check(s); err == nil {
		t.Fatal("undefined precision passed gate")
	}
	o.Limit = 1
	o.Gate = Defaults().Gate
	o.Gate.MaxControlFPR = 1
	a = newTestArchive(t, o)
	task := a.Plan.tasks()[0]
	a.Trials[task.key()] = []attempt{goodAttempt(task)}
	if err := o.Gate.Check(a.summarize(time.Now())); err == nil {
		t.Fatal("missing controls passed")
	}
}

func TestBootstrapIsStableAndDoesNotAssumeIndependentRepeats(t *testing.T) {
	groups := []cluster{{2, 2}, {-3, 3}, {0, 5}}
	lo, hi := bootstrap(groups)
	againLo, againHi := bootstrap(groups)
	if lo != againLo || hi != againHi || lo >= 0 || hi <= 0 || lo < -1 || hi > 1 {
		t.Fatalf("invalid or unstable bounds %v %v", lo, hi)
	}
}

func TestMatrixIdentityAndSelection(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A,B,C,D"
	o.Repeat = 2
	original, err := PlanID(o)
	if err != nil {
		t.Fatal(err)
	}
	p, selected, err := o.prepareMatrix()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.tasks()) != 32 || len(selected) != 4 || p.tasks()[0].arm.ID != "A" || p.tasks()[4].arm.ID != "B" || p.tasks()[16].arm.ID != "B" {
		t.Fatal("unbalanced schedule")
	}
	if p.Model != "chatgpt/gpt-6.3-astra" || p.Effort != "medium" || p.Arms[3].Depth != p.Arms[1].Depth || !p.Arms[3].Impact {
		t.Fatal("uncontrolled model or context")
	}
	for _, a := range p.Arms {
		if a.Team != 8 {
			t.Fatal("mixed team size")
		}
	}
	o.Parallel = 3
	o.WallTimeout = time.Minute
	resume, err := PlanID(o)
	if err != nil || resume != original {
		t.Fatal("execution options changed matrix")
	}
	o.Timeout += time.Second
	changed, err := PlanID(o)
	if err != nil || changed == original {
		t.Fatal("timeout did not change matrix")
	}
	o.Cases = "not-selected"
	if _, err := PlanID(o); err == nil {
		t.Fatal("unknown case accepted")
	}
	o.Cases = ""
	o.Configs = "B,B"
	if _, err := PlanID(o); err == nil {
		t.Fatal("duplicate treatment accepted")
	}
	o.Configs = "D"
	o.Split = "holdout"
	o.Limit = 0
	p, _, err = o.prepareMatrix()
	if err != nil || len(p.Samples) != 8 {
		t.Fatal("invalid holdout set")
	}
	for _, item := range p.Samples {
		if item.Split != "holdout" {
			t.Fatal("development leak")
		}
	}
}

func TestInvalidOptions(t *testing.T) {
	for _, mutate := range []func(*Options){
		func(o *Options) { o.Parallel = 0 }, func(o *Options) { o.Parallel = 4 },
		func(o *Options) { o.Timeout = 0 }, func(o *Options) { o.WallTimeout = 25 * time.Hour },
		func(o *Options) { o.BudgetUSD = math.NaN() }, func(o *Options) { o.BudgetUSD = math.Inf(1) },
		func(o *Options) { o.Gate.MaxControlFPR = 1.1 }, func(o *Options) { o.Repeat = 100 },
		func(o *Options) { o.Live = true; o.Report = true }, func(o *Options) { o.RetryFailed = true },
		func(o *Options) { o.Split = "bogus" }, func(o *Options) { o.Image = "not an image" },
	} {
		o := Defaults()
		mutate(&o)
		if err := o.validate(); err == nil {
			t.Fatalf("invalid options accepted: %+v", o)
		}
	}
}

func TestResourceGatesIncludeFailedAttemptCosts(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A"
	o.Limit = 2
	a := measured(t, o)
	g := o.Gate
	g.MinTwinPass = 1
	g.MaxP95Seconds = 2
	g.MaxTokensPerCompletion = 500
	g.MaxRetries = 0
	if err := g.Check(a.summarize(time.Now())); err != nil {
		t.Fatal("exact boundary should pass", err)
	}
	g.MaxP95Seconds = 1.99
	if err := g.Check(a.summarize(time.Now())); err == nil {
		t.Fatal("latency regression passed")
	}
	g.MaxP95Seconds = 2
	task := a.Plan.tasks()[0]
	x := goodAttempt(task)
	x.score = score{}
	x.Failure = "workers"
	x.Workers = 1
	key := task.key()
	a.Trials[key] = append([]attempt{x}, a.Trials[key]...)
	g.MaxTokensPerCompletion = 750
	if err := g.Check(a.summarize(time.Now())); err == nil {
		t.Fatal("retries ignored")
	}
	g.MaxRetries = 1
	if err := g.Check(a.summarize(time.Now())); err != nil {
		t.Fatal(err)
	}
	g.MaxTokensPerCompletion = 749
	if err := g.Check(a.summarize(time.Now())); err == nil {
		t.Fatal("failed attempt usage ignored")
	}
	g.MaxTokensPerCompletion = 9999
	a.Trials[key][0].UsageKnown = false
	if err := g.Check(a.summarize(time.Now())); err == nil {
		t.Fatal("unknown cost treated as zero")
	}
	g.MaxTokensPerCompletion = -1
	a.Trials[key][1].FalsePositives = 1
	if err := g.Check(a.summarize(time.Now())); err == nil {
		t.Fatal("failed twin passed")
	}
}

func TestResourceGatesDoNotChangePlan(t *testing.T) {
	o := testOptions(t)
	id, err := PlanID(o)
	if err != nil {
		t.Fatal(err)
	}
	o.Gate.MaxTokensPerCompletion = 1200
	if err := o.validate(); err == nil {
		t.Fatal("dry run accepted resource gate")
	}
	o.Live = true
	check, err := PlanID(o)
	if err != nil || id != check {
		t.Fatal("resource threshold changed review identity")
	}
	o.Gate.MaxTokensPerCompletion = math.Inf(1)
	if err := o.validate(); err == nil {
		t.Fatal("unbounded threshold accepted")
	}
}
