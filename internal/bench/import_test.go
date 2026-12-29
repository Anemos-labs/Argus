package bench

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func summaryBytes(t testing.TB, s Summary) []byte {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func requireRoundTrip(t *testing.T, s Summary) {
	t.Helper()
	for i := 0; i < 2; i++ {
		got, err := DecodeSummary(summaryBytes(t, s))
		if err != nil || !reflect.DeepEqual(got, s) {
			t.Fatalf("summary round trip %d failed: %v", i+1, err)
		}
		s = got
	}
}

func TestDecodeSummaryRoundTrips(t *testing.T) {
	for _, arms := range []string{"B", "A,B", "A,B,C,D", "A,B,C,D,E", "E,F,G,H", "A,B,C,D,E,F,G,H"} {
		t.Run(arms, func(t *testing.T) {
			o := testOptions(t)
			o.Configs = arms
			o.Limit = 0
			o.Split = "all"
			o.Repeat = 2
			s, err := Preview(o)
			if err != nil {
				t.Fatal(err)
			}
			requireRoundTrip(t, s)
			a := measured(t, o)
			requireRoundTrip(t, a.summarize(time.Now()))
			for i, task := range a.Plan.tasks() {
				row := task.key()
				failed := attempt{StartedAt: time.Unix(1, 0), Failure: "workers", Seconds: 1.2}
				switch i % 9 {
				case 0:
					delete(a.Trials, row)
				case 1:
					a.Trials[row] = []attempt{failed}
				case 2:
					a.Trials[row] = []attempt{failed, failed, a.Trials[row][0]}
				case 3:
					a.Trials[row][0].score = score{FalsePositives: 1, FalseNegatives: task.sample.Expected}
				}
			}
			requireRoundTrip(t, a.summarize(time.Now()))
		})
	}
}

func TestHistoricalReportRecovery(t *testing.T) {
	o := testOptions(t)
	a := measured(t, o)
	a.Plan.Assessment = "argus-readonly/v0"
	a.Plan.Protocol = "argus-bench/v0"
	a.Plan.Version = "v1.0.1"
	o.Out = freeze(t, a)
	o.Report = true
	o.Binary = "unavailable"
	s, err := Run(t.Context(), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Assessment != a.Plan.Assessment || s.Version != a.Plan.Version || s.Protocol != a.Plan.Protocol || s.PlanID != digest(a.Plan) {
		t.Fatal("historical identity changed")
	}
	d, err := ReadSummary(filepath.Join(o.Out, "summary.json"))
	if err != nil || !reflect.DeepEqual(d, s) {
		t.Fatal("failed to read recovered historical report", err)
	}
	requireRoundTrip(t, s)
	o.Report = false
	o.Live = true
	if _, err := Run(t.Context(), o, nil); err == nil || !strings.Contains(err.Error(), "runtime changed") {
		t.Fatalf("old matrix must not resume under changed controls: %v", err)
	}
}

func TestDecodeSummaryRejectsMalformedObjects(t *testing.T) {
	o := testOptions(t)
	o.Configs = "B"
	a := measured(t, o)
	for _, task := range a.Plan.tasks() {
		a.Trials[task.key()] = []attempt{{Failure: "workers", StartedAt: time.Now()}, goodAttempt(task)}
	}
	raw := summaryBytes(t, a.summarize(time.Now()))
	if _, err := DecodeSummary(raw); err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]string{
		"unknown scalar":       {`"assessment":`, `"private_marker":1,"assessment":`},
		"unknown nested":       {`"control_cases":`, `"private_marker":1,"control_cases":`},
		"alias":                {`"planned":`, `"Planned":`},
		"escaped duplicate":    {`"planned":`, `"\\u0070lanned":1,"planned":`},
		"duplicate nested key": {`"depth":`, `"depth":"survey","depth":`},
		"duplicate failure":    {`"workers":`, `"workers":1,"workers":`},
		"unknown failure":      {`"workers":`, `"private_marker":`},
		"missing comparisons":  {`,"comparisons":[]`, ""},
		"null comparisons":     {`"comparisons":[]`, `"comparisons":null`},
		"missing nested":       {`"duplicates":0,`, ""},
		"null nonpointer":      {`"duplicates":0`, `"duplicates":null`},
		"invalid scalar":       {`"duplicates":0`, `"duplicates":{}`},
		"overflow":             {`"cost_usd":0`, `"cost_usd":1e900`},
		"timezone":             {`Z"`, `+24:00"`},
		"misplaced array":      {`"planned":`, `"planned":[],"planned":`},
		"wrong type":           {`"failed":0`, `"failed":"private_marker"`},
	} {
		t.Run(name, func(t *testing.T) {
			invalid := bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1)
			if bytes.Equal(raw, invalid) {
				t.Fatal("test did not modify input")
			}
			got, err := DecodeSummary(invalid)
			if err == nil || strings.Contains(err.Error(), "private_marker") || !reflect.DeepEqual(got, Summary{}) {
				t.Fatal("invalid input either accepted or echoed")
			}
		})
	}
	for _, invalid := range [][]byte{nil, []byte("null"), []byte("{}"), []byte{0xff}, bytes.Repeat([]byte{' '}, maxSummaryBytes+1), append(raw, []byte("{}")...)} {
		if _, err := DecodeSummary(invalid); err == nil {
			t.Fatal("malformed input accepted")
		}
	}
}

func TestDecodeSummaryRejectsInconsistentMetrics(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A,B,C"
	a := measured(t, o)
	for name, edit := range map[string]func(*Summary){
		"version":                     func(s *Summary) { s.Version = "v1.2.3-private_marker" },
		"assessment":                  func(s *Summary) { s.Assessment = "argus-readonly/private_marker" },
		"protocol":                    func(s *Summary) { s.Protocol = "private_marker" },
		"effort":                      func(s *Summary) { s.Effort = "private_marker" },
		"route":                       func(s *Summary) { s.Model = "private_marker" },
		"suite":                       func(s *Summary) { s.Breakdown[0].Suite = "private_marker" },
		"split":                       func(s *Summary) { s.Breakdown[0].Split = "private_marker" },
		"missing cohort":              func(s *Summary) { s.Breakdown = s.Breakdown[1:] },
		"duplicate cohort":            func(s *Summary) { s.Breakdown[1] = s.Breakdown[0] },
		"mismatched trial count":      func(s *Summary) { s.Breakdown[0].Planned++ },
		"mismatched charges":          func(s *Summary) { s.Breakdown[0].ListUSD++ },
		"mismatched tokens":           func(s *Summary) { s.Breakdown[0].InputTokens++ },
		"false failure count":         func(s *Summary) { s.Breakdown[0].Failures["workers"] = 1 },
		"low worker minimum":          func(s *Summary) { s.Breakdown[0].WorkerMin = 1 },
		"missing usage":               func(s *Summary) { s.Breakdown[0].MissingUsage = 1 },
		"impossible twin":             func(s *Summary) { s.Breakdown[0].CompleteTwins++ },
		"negative timing":             func(s *Summary) { *s.Breakdown[0].MedianSeconds = -1 },
		"large timing":                func(s *Summary) { *s.Breakdown[0].P95Seconds = 90000 },
		"negative cost":               func(s *Summary) { s.Breakdown[0].CostUSD = -1 },
		"invalid limits":              func(s *Summary) { s.Configs[0].Attempts = 1000000000 },
		"false failure total":         func(s *Summary) { s.Failed++ },
		"duplicate comparison":        func(s *Summary) { s.Comparisons[1] = s.Comparisons[0] },
		"invalid comparison interval": func(s *Summary) { *s.Comparisons[0].High95 = -1 },
		"extreme time delta":          func(s *Summary) { *s.Comparisons[0].DeltaSeconds = 999999 },
		"missing comparisons":         func(s *Summary) { s.Comparisons = []Comparison{} },
		"too many arms":               func(s *Summary) { s.Configs = append(s.Configs, s.Configs...) },
		"negative deltas":             func(s *Summary) { *s.Comparisons[0].DeltaF1 = -2 },
	} {
		t.Run(name, func(t *testing.T) {
			s := a.summarize(time.Now())
			edit(&s)
			if _, err := DecodeSummary(summaryBytes(t, s)); err == nil || strings.Contains(err.Error(), "private_marker") {
				t.Fatal("inconsistent input either accepted or echoed")
			}
		})
	}
}

func FuzzDecodeSummary(f *testing.F) {
	o := Defaults()
	o.Configs = "D"
	o.Corpus = "../../benchmarks/fixtures"
	o.Limit = 1
	s, err := Preview(o)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(summaryBytes(f, s))
	f.Add([]byte(`{"configs":[],"breakdown":[]}`))
	f.Add([]byte(`{"configs":[{"failures":{"workers":2,"workers":1}}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if s, err := DecodeSummary(b); err == nil {
			requireRoundTrip(t, s)
		}
	})
}

func TestDecodeSummaryPolicyChallenge(t *testing.T) {
	o := testOptions(t)
	o.Corpus = "../../benchmarks/challenge"
	o.Configs = "A,B,C,D"
	o.Split = "holdout"
	o.Limit = 0
	a := measured(t, o)
	requireRoundTrip(t, a.summarize(time.Now()))
}

func TestSummaryAndCounterConsistency(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A,B"
	a := measured(t, o)
	s := a.summarize(time.Now())
	*s.Comparisons[0].DeltaF1 = 0.1
	if _, err := DecodeSummary(summaryBytes(t, s)); err == nil {
		t.Fatal("gains from tied cases accepted")
	}
	for name, alter := range map[string]func(*archive){
		"extra twin":     func(a *archive) { a.Plan.Samples[2].Pair = a.Plan.Samples[0].Pair },
		"unrelated twin": func(a *archive) { a.Plan.Samples[0].Split = "holdout" },
		"bad release":    func(a *archive) { a.Plan.Version = "v1.2.3-suffix" },
		"oversized team": func(a *archive) { a.Trials[a.Plan.tasks()[0].key()][0].Workers = 1001 },
		"unknown usage": func(a *archive) {
			key := a.Plan.tasks()[0].key()
			a.Trials[key] = append([]attempt{{StartedAt: time.Now(), Failure: "workers", UsageKnown: true}}, a.Trials[key]...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := measured(t, o)
			alter(&a)
			a.Plan.Corpus = digest(a.Plan.Samples)
			if a.validateCounters() == nil {
				t.Fatal("invalid counters accepted")
			}
		})
	}
}
