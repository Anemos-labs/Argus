package benchmeta

import "fmt"

type Report struct {
	Controls Controls `json:"controls"`
	Eligible bool     `json:"inference_eligible"`
	Reasons  []string `json:"withheld_for"`
	Corpora  []Group  `json:"corpora"`
	Pooled   Group    `json:"pooled"`
	Notes    []string `json:"interpretation"`
}

type Group struct {
	Label    string `json:"label"`
	Fixtures string `json:"fixtures,omitempty"`
	PlanID   string `json:"plan_id,omitempty"`
	Families int    `json:"families"`
	Arms     []Arm  `json:"arms"`
	Pairs    []Pair `json:"pairs"`
}

type Arm struct {
	ID             string    `json:"id"`
	Planned        int       `json:"planned"`
	Completed      int       `json:"completed"`
	Failed         int       `json:"failed"`
	Pending        int       `json:"pending"`
	Attempts       int       `json:"attempts"`
	Retries        int       `json:"retries"`
	MissingUsage   int       `json:"missing_usage"`
	MissingTime    int       `json:"missing_duration"`
	LimitedMaps    int       `json:"limited_maps"`
	PlannedLabels  int       `json:"planned_labels"`
	TP             int       `json:"true_positives"`
	FP             int       `json:"false_positives"`
	FN             int       `json:"false_negatives"`
	Controls       int       `json:"completed_controls"`
	Alarms         int       `json:"control_alarms"`
	Precision      *float64  `json:"precision"`
	Recall         *float64  `json:"recall"`
	RecallFloor    *float64  `json:"recall_floor"`
	Complete       int       `json:"complete_families"`
	Passed         int       `json:"passing_families"`
	Undecided      int       `json:"undecided_families"`
	FirstPass      int       `json:"first_attempt_families"`
	FirstPassLow95 *float64  `json:"first_attempt_lower_95"`
	MeanTokens     *float64  `json:"tokens_per_review"`
	Seconds        *Interval `json:"family_seconds"`
	tokens         int64
}

type Pair struct {
	Left       string    `json:"left"`
	Right      string    `json:"right"`
	LeftOnly   int       `json:"left_only"`
	RightOnly  int       `json:"right_only"`
	BothPassed int       `json:"both_passed"`
	BothFailed int       `json:"both_failed"`
	Incomplete int       `json:"incomplete_families"`
	DeltaMin   float64   `json:"min_pass_rate_difference"`
	DeltaMax   float64   `json:"max_pass_rate_difference"`
	P          *float64  `json:"sign_p"`
	HolmP      *float64  `json:"holm_p"`
	Seconds    *Interval `json:"paired_seconds"`
}

type outcome struct {
	complete, pass bool
	seconds        float64
}

func (a *Arm) observe(cells []cell) outcome {
	o := outcome{complete: true}
	issue, retry := false, false
	for _, x := range cells {
		o.seconds += x.seconds
		a.Planned++
		a.PlannedLabels += x.expected
		a.Attempts += x.attempts
		a.Retries += max(0, x.attempts-1)
		retry = retry || x.attempts > 1
		a.MissingUsage += x.unknownUsage
		a.MissingTime += x.unknownTime
		a.LimitedMaps += x.limitedMaps
		a.tokens += x.tokens
		if !x.completed {
			o.complete = false
			if x.attempts == 0 {
				a.Pending++
			} else {
				a.Failed++
			}
			continue
		}
		a.Completed++
		a.TP += x.tp
		a.FP += x.fp
		a.FN += x.fn
		issue = issue || x.fp+x.fn > 0
		if x.expected == 0 {
			a.Controls++
			if x.fp > 0 {
				a.Alarms++
			}
		}
	}
	o.seconds /= float64(len(cells))
	o.pass = o.complete && !issue
	if o.complete {
		a.Complete++
		if o.pass {
			a.Passed++
		}
		if !retry {
			a.FirstPass++
		}
	} else if !issue {
		// A reported FP or FN already precludes a family pass, even if
		// another review is pending. Otherwise either outcome is possible.
		a.Undecided++
	}
	return o
}

func ratio(num, den int) *float64 {
	if den == 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

func summarize(c corpus, label string, arms []string, eligible, pooled bool) Group {
	n := len(c.families)
	g := Group{Label: label, Fixtures: c.digest, PlanID: c.planID, Families: n}
	rank := rank95(n)
	outcomes := make([][]outcome, len(arms))
	for i, arm := range arms {
		m := Arm{ID: arm}
		times := make([]float64, n)
		outcomes[i] = make([]outcome, n)
		for j, f := range c.families {
			outcomes[i][j] = m.observe(f[i])
			times[j] = outcomes[i][j].seconds
		}
		m.Precision, m.Recall = ratio(m.TP, m.TP+m.FP), ratio(m.TP, m.TP+m.FN)
		m.RecallFloor = ratio(m.TP, m.PlannedLabels)
		if eligible {
			lower := reliabilityLower95(m.FirstPass, n)
			tokens := float64(m.tokens) / float64(m.Completed)
			m.FirstPassLow95, m.MeanTokens = &lower, &tokens
			m.Seconds = latency(times, rank)
		}
		g.Arms = append(g.Arms, m)
	}
	for i, l := range g.Arms {
		for j := i + 1; j < len(g.Arms); j++ {
			r := g.Arms[j]
			p := Pair{Left: l.ID, Right: r.ID}
			seconds := make([]float64, n)
			for k, x := range outcomes[i] {
				y := outcomes[j][k]
				switch {
				case !x.complete || !y.complete:
					p.Incomplete++
				case x.pass && y.pass:
					p.BothPassed++
				case x.pass:
					p.LeftOnly++
				case y.pass:
					p.RightOnly++
				default:
					p.BothFailed++
				}
				seconds[k] = x.seconds - y.seconds
			}
			p.DeltaMin = float64(l.Passed-r.Passed-r.Undecided) / float64(n)
			p.DeltaMax = float64(l.Passed+l.Undecided-r.Passed) / float64(n)
			if eligible {
				p.Seconds = latency(seconds, rank)
				if pooled {
					p.P = signP(p.LeftOnly, p.RightOnly)
				}
			}
			g.Pairs = append(g.Pairs, p)
		}
	}
	if eligible && pooled {
		adjust(g.Pairs)
	}
	return g
}

func (s studies) report() Report {
	r := Report{Controls: s.controls, Reasons: []string{}, Notes: []string{
		"Each regression and clean control form one family. Passing requires every review in every round to complete without an actionable false positive or missed label. A recovered retry can pass.",
		"Counts and precision or recall use completed reviews. The recall floor includes all planned labels. Pass-rate differences use every selected family, with bounds for unresolved outcomes. Larger corpora contribute more families.",
		"First-attempt reliability measures families whose reviews all completed without retries. The illustrative one-sided 95% Hoeffding lower limit assumes independent families.",
		"Elapsed time includes recorded retries. A family contributes its mean seconds per review. Paired times use the median of within-family differences. The 95% order-statistic limits need at least six independent families with a common median.",
		"Only pooled comparisons use the exact two-sided sign test, conditional on discordant families with independent, equally likely directions under the null. All ties leave the test undefined. Holm correction covers every planned pooled pair in this report.",
		"Intervals are pointwise. The correction cannot cover repeated looks or selection of corpora and settings. Distinct recorded identities cannot establish independence. Synthetic results do not establish production performance or an overall winner.",
	}}
	if s.pending {
		r.Reasons = append(r.Reasons, "pending reviews")
	}
	if s.failed {
		r.Reasons = append(r.Reasons, "failed reviews")
	}
	if s.missingUsage {
		r.Reasons = append(r.Reasons, "unknown attempt usage")
	}
	if s.missingTime {
		r.Reasons = append(r.Reasons, "unknown attempt duration")
	}
	r.Eligible = len(r.Reasons) == 0
	var pooled corpus
	for i, c := range s.corpora {
		pooled.families = append(pooled.families, c.families...)
		r.Corpora = append(r.Corpora, summarize(c, fmt.Sprintf("Study %d", i+1), r.Controls.Arms, r.Eligible, false))
	}
	r.Pooled = summarize(pooled, "Pooled", r.Controls.Arms, r.Eligible, true)
	return r
}
