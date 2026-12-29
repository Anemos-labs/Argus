package bench

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

// Summary is the redacted report served by the console. Ratios are fractions.
// Nil means a metric has no denominator and must not be rendered as zero.
type Summary struct {
	Runtime     string       `json:"runtime,omitempty"`
	Assessment  string       `json:"assessment"`
	Protocol    string       `json:"protocol"`
	Model       string       `json:"model"`
	Effort      string       `json:"effort"`
	Version     string       `json:"sleipnir_version"`
	GeneratedAt time.Time    `json:"generated_at"`
	Corpus      string       `json:"corpus"`
	PlanID      string       `json:"plan_id"`
	Planned     int          `json:"planned"`
	Completed   int          `json:"completed"`
	Failed      int          `json:"failed"`
	Retries     int          `json:"retries"`
	Configs     []Metrics    `json:"configs"`
	Breakdown   []Breakdown  `json:"breakdown"`
	Comparisons []Comparison `json:"comparisons"`
}

// Metrics reports quality over completed trials. RecallFloor includes missed
// labels on both failed and unstarted trials. Charges include all attempts.
type Metrics struct {
	arm
	score
	Planned             int            `json:"planned"`
	Attempts            int            `json:"attempts"`
	Completed           int            `json:"completed"`
	Failed              int            `json:"failed"`
	Retries             int            `json:"retries"`
	PlannedLabels       int            `json:"planned_labels"`
	ControlCases        int            `json:"control_cases"`
	FalseAlarms         int            `json:"false_alarms"`
	CompleteTwins       int            `json:"complete_twins"`
	PassingTwins        int            `json:"passing_twins"`
	Precision           *float64       `json:"precision"`
	Recall              *float64       `json:"recall"`
	RecallFloor         *float64       `json:"recall_floor"`
	F1                  *float64       `json:"f1"`
	LocationAccuracy    *float64       `json:"location_accuracy"`
	CleanFalseAlarmRate *float64       `json:"clean_false_alarm_rate"`
	TwinPassRate        *float64       `json:"twin_pass_rate"`
	MedianSeconds       *float64       `json:"median_seconds"`
	P95Seconds          *float64       `json:"p95_seconds"`
	CostUSD             float64        `json:"cost_usd"`
	ListUSD             float64        `json:"list_usd"`
	MissingUsage        int            `json:"missing_usage"`
	LimitedMaps         int            `json:"limited_maps,omitempty"`
	InputTokens         int            `json:"input_tokens"`
	OutputTokens        int            `json:"output_tokens"`
	WorkerMin           int            `json:"worker_min"`
	Failures            map[string]int `json:"failures"`
}

// Breakdown separates development and holdout scores by suite and language.
type Breakdown struct {
	Split    string `json:"split"`
	Suite    string `json:"suite"`
	Language string `json:"language"`
	Metrics
}

// Comparison only pairs completed observations of the same fixture and round.
// Wins, losses and positive differences are from Left's perspective.
type Comparison struct {
	Left         string   `json:"left"`
	Right        string   `json:"right"`
	Pairs        int      `json:"pairs"`
	Excluded     int      `json:"excluded"`
	Clusters     int      `json:"clusters"`
	Wins         int      `json:"wins"`
	Ties         int      `json:"ties"`
	Losses       int      `json:"losses"`
	DeltaF1      *float64 `json:"delta_f1"`
	DeltaSeconds *float64 `json:"delta_seconds"`
	Low95        *float64 `json:"low_95"`
	High95       *float64 `json:"high_95"`
}

func ratio(num, den int) *float64 {
	if den == 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

type twinKey struct {
	pair  string
	round int
}
type accumulator struct {
	m         Metrics
	durations []float64
	twins     map[twinKey][]bool
}

func newAccumulator(a arm) *accumulator {
	return &accumulator{m: Metrics{arm: a, Failures: map[string]int{}}, twins: map[twinKey][]bool{}}
}

func (acc *accumulator) observe(t task, attempts []attempt) {
	m := &acc.m
	m.Planned++
	m.PlannedLabels += t.sample.Expected
	if len(attempts) == 0 {
		return
	}
	m.Retries += len(attempts) - 1
	m.Attempts += len(attempts)
	for _, a := range attempts {
		m.CostUSD += a.CostUSD
		m.ListUSD += a.ListUSD
		m.InputTokens += a.InputTokens
		m.OutputTokens += a.OutputTokens
		if a.MapLimited {
			m.LimitedMaps++
		}
		if !a.UsageKnown {
			m.MissingUsage++
		}
		if a.Failure != "" {
			m.Failures[a.Failure]++
		}
	}
	a := attempts[len(attempts)-1]
	if a.Failure != "" {
		m.Failed++
		return
	}
	if m.Completed == 0 || a.Workers < m.WorkerMin {
		m.WorkerMin = a.Workers
	}
	m.Completed++
	acc.durations = append(acc.durations, a.Seconds)
	m.score = m.score.add(a.score)
	if t.sample.Expected == 0 {
		m.ControlCases++
		if a.FalsePositives > 0 {
			m.FalseAlarms++
		}
	}
	key := twinKey{t.sample.Pair, t.round}
	acc.twins[key] = append(acc.twins[key], a.FalsePositives == 0 && a.FalseNegatives == 0)
}

func (acc *accumulator) metrics() Metrics {
	m := acc.m
	for _, p := range acc.twins {
		if len(p) != 2 {
			continue
		}
		m.CompleteTwins++
		if p[0] && p[1] {
			m.PassingTwins++
		}
	}
	m.rates()
	if n := len(acc.durations); n > 0 {
		slices.Sort(acc.durations)
		median := (acc.durations[(n-1)/2] + acc.durations[n/2]) / 2
		p95 := acc.durations[int(math.Ceil(.95*float64(n)))-1]
		m.MedianSeconds, m.P95Seconds = &median, &p95
	}
	return m
}

func (m *Metrics) rates() {
	tp, fp, fn := m.TruePositives, m.FalsePositives, m.FalseNegatives
	m.Precision = ratio(tp, tp+fp)
	m.Recall = ratio(tp, tp+fn)
	m.RecallFloor = ratio(tp, m.PlannedLabels)
	m.F1 = ratio(2*tp, 2*tp+fp+fn)
	m.LocationAccuracy = ratio(tp, m.TextMatches)
	m.CleanFalseAlarmRate = ratio(m.FalseAlarms, m.ControlCases)
	m.TwinPassRate = ratio(m.PassingTwins, m.CompleteTwins)
}

type stratum struct{ split, suite, language string }

func (a archive) summarize(now time.Time) Summary {
	p := a.Plan
	s := Summary{
		Runtime: p.runtime(), Assessment: p.Assessment, Protocol: p.Protocol, Model: p.Model, Effort: p.Effort, Version: p.Version,
		Corpus: p.Corpus, PlanID: digest(p), GeneratedAt: now.UTC(),
		Comparisons: []Comparison{},
	}
	tasks := p.tasks()
	s.Planned = len(tasks)
	for _, arm := range p.Arms {
		acc := newAccumulator(arm)
		by := map[stratum]*accumulator{}
		var order []stratum
		for _, t := range tasks {
			if t.arm != arm {
				continue
			}
			trials := a.Trials[t.key()]
			acc.observe(t, trials)
			k := stratum{t.sample.Split, t.sample.Suite, t.sample.Language}
			if by[k] == nil {
				by[k] = newAccumulator(arm)
				order = append(order, k)
			}
			by[k].observe(t, trials)
		}
		m := acc.metrics()
		s.Configs = append(s.Configs, m)
		s.Completed += m.Completed
		s.Failed += m.Failed
		s.Retries += m.Retries
		for _, k := range order {
			s.Breakdown = append(s.Breakdown, Breakdown{k.split, k.suite, k.language, by[k].metrics()})
		}
	}
	for i, l := range p.Arms {
		for _, r := range p.Arms[i+1:] {
			s.Comparisons = append(s.Comparisons, comparePairs(a, a, l, r, nil))
		}
	}
	return s
}

func comparePairs(a, b archive, l, r arm, visit func(left, right attempt)) Comparison {
	c := Comparison{Left: l.ID, Right: r.ID}
	var total, seconds float64
	idx := map[string]int{}
	var clusters []cluster
	for _, item := range a.Plan.Samples {
		for n := 1; n <= a.Plan.Repeat; n++ {
			left, okL := a.completed(task{l, item, n})
			right, okR := b.completed(task{r, item, n})
			if !okL || !okR {
				c.Excluded++
				continue
			}
			if visit != nil {
				visit(left, right)
			}
			d := left.utility() - right.utility()
			switch {
			case d > 0:
				c.Wins++
			case d < 0:
				c.Losses++
			default:
				c.Ties++
			}
			c.Pairs++
			total += d
			seconds += left.Seconds - right.Seconds
			i, ok := idx[item.Pair]
			if !ok {
				i = len(clusters)
				idx[item.Pair] = i
				clusters = append(clusters, cluster{})
			}
			clusters[i].sum += d
			clusters[i].n++
		}
	}
	c.Clusters = len(clusters)
	if c.Pairs > 0 {
		d := total / float64(c.Pairs)
		t := seconds / float64(c.Pairs)
		c.DeltaF1, c.DeltaSeconds = &d, &t
	}
	if len(clusters) > 1 {
		lo, hi := bootstrap(clusters)
		c.Low95, c.High95 = &lo, &hi
	}
	return c
}

type cluster struct {
	sum float64
	n   int
}

// Resample whole fixture families. Repeats and positive/control twins must
// never count as independent benchmark families in a confidence interval.
func bootstrap(groups []cluster) (float64, float64) {
	rng := rand.New(rand.NewPCG(63, 8))
	var out [2000]float64
	for i := range out {
		var sample cluster
		for range groups {
			v := groups[rng.IntN(len(groups))]
			sample.n += v.n
			sample.sum += v.sum
		}
		out[i] = sample.sum / float64(sample.n)
	}
	slices.Sort(out[:])
	return out[49], out[1949]
}

// Check refuses to certify incomplete data or an enabled but undefined metric.
func (g Gate) Check(s Summary) error {
	if s.Planned == 0 || s.Completed != s.Planned || s.Failed > 0 || len(s.Configs) == 0 {
		return errors.New("incomplete matrix: failed or unstarted trials cannot pass")
	}
	if g.MaxRetries >= 0 && s.Retries > g.MaxRetries {
		return fmt.Errorf("matrix used %d retries, maximum %d", s.Retries, g.MaxRetries)
	}
	for _, m := range s.Configs {
		for _, check := range []struct {
			name      string
			threshold float64
			value     *float64
			max       bool
		}{
			{"precision", g.MinPrecision, m.Precision, false}, {"recall", g.MinRecall, m.Recall, false},
			{"F1", g.MinF1, m.F1, false}, {"clean false-alarm rate", g.MaxControlFPR, m.CleanFalseAlarmRate, true},
			{"twin pass rate", g.MinTwinPass, m.TwinPassRate, false},
			{"p95 seconds", g.MaxP95Seconds, m.P95Seconds, true},
			{"tokens per completion", g.MaxTokensPerCompletion, tokenRate(m, m.Completed), true},
		} {
			if check.threshold < 0 {
				continue
			}
			if check.value == nil {
				return fmt.Errorf("%s: insufficient evidence for %s gate", m.ID, check.name)
			}
			if check.max && *check.value > check.threshold || !check.max && *check.value < check.threshold {
				return fmt.Errorf("%s: %s measured %.6g, outside threshold %.6g", m.ID, check.name, *check.value, check.threshold)
			}
		}
	}
	return nil
}
