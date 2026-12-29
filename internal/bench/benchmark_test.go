package bench

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

// These benchmarks measure the evaluator's own overhead on synthetic data.
// No reviewer is invoked. Keep fixture loading and preparation off the clock.
func BenchmarkEvaluate(b *testing.B) {
	all, err := loadCorpus("../../benchmarks/fixtures")
	if err != nil {
		b.Fatal(err)
	}
	var c fixture
	for _, v := range all {
		if len(v.Expected) == 2 {
			c = v
			break
		}
	}
	if len(c.Expected) != 2 {
		b.Fatal("requires a two-label fixture")
	}
	for _, n := range []int{2, 24, 128} {
		b.Run(fmt.Sprintf("%d-comments", n), func(b *testing.B) {
			rep := &review.Report{}
			for i := range n {
				e := c.Expected[i%2]
				f := finding(fmt.Sprintf("diagnosis-%d", i), e.Description, e.Start)
				f.Anchor.File = e.Path
				rep.Findings = append(rep.Findings, f)
			}
			b.ReportAllocs()
			for b.Loop() {
				s, _ := evaluate(c, rep)
				if s.TruePositives != 2 || s.FalsePositives != n-2 {
					b.Fatal("score changed")
				}
			}
		})
	}
}

func BenchmarkSummarize(b *testing.B) {
	for _, rounds := range []int{1, 5} {
		o := Defaults()
		o.Corpus = "../../benchmarks/fixtures"
		o.Split = "all"
		o.Configs = "A,B,C,D"
		o.Repeat = rounds
		p, _, err := o.prepareMatrix()
		if err != nil {
			b.Fatal(err)
		}
		a := archive{Plan: p, Trials: map[string][]attempt{}}
		for i, t := range p.tasks() {
			x := goodAttempt(t)
			if i%7 == 0 {
				x.score = score{FalsePositives: 1, FalseNegatives: t.sample.Expected}
			}
			a.Trials[t.key()] = []attempt{x}
		}
		b.Run(fmt.Sprintf("%d-trials", len(a.Trials)), func(b *testing.B) {
			encoded, err := json.MarshalIndent(a, "", "  ")
			if err != nil {
				b.Fatal(err)
			}
			now := time.Unix(1, 0)
			b.ReportAllocs()
			for b.Loop() {
				s := a.summarize(now)
				if s.Completed != len(a.Trials) || len(s.Comparisons) != 6 {
					b.Fatal("measurement lost a trial")
				}
			}
			b.ReportMetric(float64(len(encoded)), "B/checkpoint")
		})
	}
}

// BenchmarkDecodeSummary includes duplicate-key checks, schema validation,
// strict JSON decoding and recomputing aggregate counters for history imports.
func BenchmarkDecodeSummary(b *testing.B) {
	o := Defaults()
	o.Corpus = "../../benchmarks/fixtures"
	o.Split = "all"
	o.Configs = "A,B,C,D"
	p, _, err := o.prepareMatrix()
	if err != nil {
		b.Fatal(err)
	}
	a := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, task := range p.tasks() {
		a.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	raw := summaryBytes(b, a.summarize(time.Unix(1, 0)))
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		s, err := DecodeSummary(raw)
		if err != nil || s.Completed != len(a.Trials) {
			b.Fatal("invalid import", err)
		}
	}
}
