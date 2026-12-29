package benchmeta

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/benchmeta/testdata/synthetic"
)

func TestPairedTwinQualityAndElapsedTime(t *testing.T) {
	first := synthetic.New("left", 2, 2, "A", "B")
	second := synthetic.New("right", 4, 2, "A", "B")
	first.Samples[0].Expected = 2
	for _, m := range []synthetic.Matrix{first, second} {
		for i, sample := range m.Samples {
			for round := 1; round <= 2; round++ {
				for _, arm := range []string{"A", "B"} {
					row := m.Trial(arm, i, round)
					row["seconds"] = map[string]int{"A": 1, "B": 3}[arm]
					row["true_positives"], row["text_matches"] = sample.Expected, sample.Expected
				}
			}
		}
	}
	for round := 1; round <= 2; round++ {
		first.Miss("B", 1, round)
		for family := range 4 {
			second.Miss("B", family, round)
		}
	}
	first.Trial("A", 1, 2)["false_positives"] = 1
	key := first.Key("A", 3, 1)
	failed := maps.Clone(first.Trials[key][0])
	failed["failure"], failed["seconds"] = "timeout", 4
	first.Trials[key] = append([]synthetic.Row{failed}, first.Trials[key]...)
	r, err := Compare(t.Context(), first.Write(t), second.Write(t))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Eligible || r.Pooled.Families != 6 || len(r.Pooled.Pairs) != 1 || len(r.Corpora) != 2 {
		t.Fatal("unexpected pooled dimensions")
	}
	a, b := r.Pooled.Arms[0], r.Pooled.Arms[1]
	if a.Planned != 24 || a.Completed != 24 || a.Attempts != 25 || a.Retries != 1 || a.FirstPass != 5 ||
		a.Passed != 5 || a.Undecided != 0 || a.TP != 14 || a.FP != 1 || a.FN != 0 || a.Controls != 12 || a.Alarms != 1 {
		t.Fatalf("unexpected A metrics %+v", a)
	}
	near(t, a.Precision, 14.0/15)
	near(t, a.Recall, 1)
	near(t, a.FirstPassLow95, 5.0/6-math.Sqrt(math.Log(20)/12))
	near(t, a.MeanTokens, 2500.0/24)
	near(t, &a.Seconds.Median, 1)
	near(t, a.Seconds.Low95, 1)
	near(t, a.Seconds.High95, 2)
	if b.TP != 4 || b.FN != 10 || b.Passed != 1 || b.FirstPass != 6 {
		t.Fatalf("unexpected B metrics %+v", b)
	}
	near(t, b.Recall, 4.0/14)
	p := r.Pooled.Pairs[0]
	if p.LeftOnly != 5 || p.RightOnly != 1 || p.BothFailed+p.BothPassed+p.Incomplete != 0 {
		t.Fatalf("repeated rounds became new families %+v", p)
	}
	near(t, &p.DeltaMin, 4.0/6)
	near(t, &p.DeltaMax, 4.0/6)
	near(t, p.P, 14.0/64)
	near(t, p.HolmP, 14.0/64)
	near(t, &p.Seconds.Median, -2)
	near(t, p.Seconds.Low95, -2)
	near(t, p.Seconds.High95, -1)
	if r.Corpora[0].Pairs[0].DeltaMin != 0 || r.Corpora[1].Pairs[0].DeltaMin != 1 {
		t.Fatal("corpus-level tradeoffs disappeared")
	}
	for _, g := range r.Corpora {
		if g.Pairs[0].P != nil || g.Pairs[0].HolmP != nil || g.Pairs[0].Seconds.Low95 != nil {
			t.Fatal("unplanned corpus inference")
		}
	}
}

func TestFiveArmsAndRedactedOutput(t *testing.T) {
	arms := []string{"A", "B", "C", "D", "E"}
	var dirs []string
	for _, name := range []string{"first", "second"} {
		m := synthetic.New(name, 5, 1, arms...)
		for i := range 5 {
			m.Miss("B", i, 1)
			m.Miss("C", i, 1)
		}
		dirs = append(dirs, m.Write(t))
	}
	r, err := Compare(t.Context(), dirs...)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Pooled.Pairs) != 10 {
		t.Fatal("expected ten pairs")
	}
	for _, p := range r.Pooled.Pairs {
		if p.LeftOnly+p.RightOnly == 0 {
			if p.BothFailed+p.BothPassed != 10 || p.P != nil || p.HolmP != nil {
				t.Fatal(p)
			}
			continue
		}
		near(t, p.P, 1.0/512)
		near(t, p.HolmP, 10.0/512)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	text := r.Markdown()
	for _, bad := range []string{"private-", dirs[0], dirs[1], "%!", `"winner"`, "2026-01-01"} {
		if strings.Contains(text+string(raw), bad) {
			t.Fatal("unexpected output", bad)
		}
	}
	if strings.Count(text, "|Pooled|A − B|") != 1 || !strings.Contains(text, "Holm correction") {
		t.Fatal("missing comparison or caveats")
	}
	columns, rows := 0, 0
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "|") {
			if rows != 0 && rows < 3 {
				t.Fatal("empty GFM table")
			}
			columns, rows = 0, 0
			continue
		}
		parts := strings.Split(strings.Trim(line, "|"), "|")
		if rows == 0 {
			columns = len(parts)
		}
		if len(parts) != columns || !strings.HasSuffix(line, "|") {
			t.Fatal("malformed table", line)
		}
		if rows == 1 {
			for _, part := range parts {
				if strings.Trim(part, ":") != "---" {
					t.Fatal("bad separator", line)
				}
			}
		}
		rows++
	}
}

func TestIncompleteStudiesRetainAllFamilies(t *testing.T) {
	m := synthetic.New("one", 3, 1, "A", "B")
	control := synthetic.New("two", 2, 1, "A", "B")
	delete(m.Trials, m.Key("A", 0, 1))
	m.Miss("A", 1, 1)
	delete(m.Trials, m.Key("A", 3, 1))
	x := m.Trial("B", 5, 1)
	x["failure"], x["seconds"], x["usage_known"] = "interrupted", 0, false
	r, err := Compare(t.Context(), m.Write(t), control.Write(t))
	if !errors.Is(err, ErrIncomplete) || r.Eligible || len(r.Reasons) != 4 || !strings.Contains(r.Markdown(), "Descriptive counts only") {
		t.Fatal("incomplete report", err)
	}
	a, b := r.Pooled.Arms[0], r.Pooled.Arms[1]
	if a.Pending != 2 || a.Complete != 3 || a.Passed != 3 || a.Undecided != 1 || b.Failed != 1 || b.MissingTime != 1 || b.MissingUsage != 1 || b.Undecided != 1 {
		t.Fatal(a, b)
	}
	near(t, a.RecallFloor, 3.0/5)
	near(t, a.Recall, 3.0/4)
	p := r.Pooled.Pairs[0]
	if p.Incomplete != 3 || p.BothPassed != 2 || p.P != nil || p.HolmP != nil || p.Seconds != nil {
		t.Fatal("inferred from survivors", p)
	}
	near(t, &p.DeltaMin, -2.0/5)
	near(t, &p.DeltaMax, 0)
	for _, g := range append(r.Corpora, r.Pooled) {
		for _, a := range g.Arms {
			if a.FirstPassLow95 != nil || a.Seconds != nil || a.MeanTokens != nil {
				t.Fatal("estimated incomplete study")
			}
		}
	}
}

func TestRecoveredRetryWithMissingEvidence(t *testing.T) {
	for _, field := range []string{"usage_known", "seconds"} {
		t.Run(field, func(t *testing.T) {
			m := synthetic.New("first", 1, 1, "A", "B")
			other := synthetic.New("second", 1, 1, "A", "B")
			key := m.Key("A", 1, 1)
			prior := maps.Clone(m.Trials[key][0])
			prior["failure"] = "timeout"
			if field == "seconds" {
				prior[field] = 0
			} else {
				prior[field] = false
			}
			m.Trials[key] = append([]synthetic.Row{prior}, m.Trials[key]...)
			r, err := Compare(t.Context(), m.Write(t), other.Write(t))
			if !errors.Is(err, ErrIncomplete) || r.Eligible || len(r.Reasons) != 1 {
				t.Fatal("unknown retry resources did not withhold inference", err)
			}
			a := r.Pooled.Arms[0]
			if a.Passed != 2 || a.FirstPass != 1 || a.Failed != 0 || a.MissingTime+a.MissingUsage != 1 || a.MeanTokens != nil || a.Seconds != nil {
				t.Fatal(a)
			}
		})
	}
}

func TestEvidenceOnlyAndHistoricalCounters(t *testing.T) {
	var dirs []string
	for _, name := range []string{"first", "second"} {
		m := synthetic.New(name, 1, 1, "D", "E")
		m.Plan["file_only"], m.Plan["restricted"] = true, true
		m.Plan["assessment"], m.Plan["sleipnir_version"] = "argus-readonly/v1", "v1.0.1"
		for i := range m.Samples {
			m.Samples[i].Image = ""
		}
		m.Trial("D", 1, 1)["map_limited"] = true
		if name == "second" {
			m.Trial("E", 0, 1)["diagnostics"] = synthetic.Row{
				"location_only": 0, "text_only": 0, "neither_fp": 0, "neither_fn": 0, "ambiguous_fp": 0, "ambiguous_fn": 0,
			}
		}
		dirs = append(dirs, m.Write(t))
	}
	r, err := Compare(t.Context(), dirs...)
	if err != nil || !r.Eligible || r.Controls.Runtime != "evidence-only" || r.Pooled.Arms[0].LimitedMaps != 2 ||
		r.Pooled.Arms[1].LimitedMaps != 0 || r.Pooled.Pairs[0].BothPassed != 2 {
		t.Fatal("evidence-only compatibility", err)
	}
}

func TestPairedMedianUsesWithinFamilyDifferences(t *testing.T) {
	var c corpus
	for _, v := range [][2]float64{{4, 10}, {6, 1}, {12, 12}} {
		twins := func(seconds float64) []cell {
			return []cell{{completed: true, attempts: 1, seconds: seconds, expected: 1, tp: 1}, {completed: true, attempts: 1, seconds: seconds}}
		}
		c.families = append(c.families, family{twins(v[0]), twins(v[1])})
	}
	group := summarize(c, "Pooled", []string{"A", "B"}, true, true)
	if group.Arms[0].Seconds.Median != 6 || group.Arms[1].Seconds.Median != 10 || group.Pairs[0].Seconds.Median != 0 {
		t.Fatal("unpaired medians used in paired comparison")
	}
}

func TestMaximumFamilyCount(t *testing.T) {
	if testing.Short() {
		t.Skip("large artificial counter archives")
	}
	var dirs []string
	for i := range maxCorpora {
		m := synthetic.New(string(rune('a'+i)), 128, 1, "A", "B")
		for family := range 128 {
			m.Miss("B", family, 1)
		}
		dirs = append(dirs, m.Write(t))
	}
	r, err := Compare(t.Context(), dirs...)
	if err != nil {
		t.Fatal(err)
	}
	p := r.Pooled.Pairs[0]
	if r.Pooled.Families != 1024 || p.LeftOnly != 1024 || p.P == nil || *p.P != math.Ldexp(1, -1023) || p.Seconds.Low95 == nil {
		t.Fatal("maximum family count lost precision", p)
	}
}

func TestRejectUnknownOrIncompatibleExperiments(t *testing.T) {
	first := synthetic.New("one", 1, 1, "A", "B")
	baseline := first.Write(t)
	for _, tc := range []struct {
		name   string
		change func(*synthetic.Matrix)
	}{
		{"same corpus", func(m *synthetic.Matrix) { *m = first }},
		{"duplicate case", func(m *synthetic.Matrix) {
			id := first.Samples[0].ID
			for _, arm := range []string{"A", "B"} {
				old := m.Key(arm, 0, 1)
				m.Trials[arm+"/"+id+"/1"] = m.Trials[old]
				delete(m.Trials, old)
			}
			m.Samples[0].ID = id
		}},
		{"overlapping digest", func(m *synthetic.Matrix) { m.Samples[0].Digest = first.Samples[1].Digest }},
		{"overlapping family", func(m *synthetic.Matrix) {
			for i := range m.Samples {
				m.Samples[i].Pair = first.Samples[0].Pair
			}
		}},
		{"missing twin", func(m *synthetic.Matrix) {
			for _, arm := range []string{"A", "B"} {
				delete(m.Trials, m.Key(arm, 1, 1))
			}
			m.Samples = m.Samples[:1]
		}},
		{"missing arm", func(m *synthetic.Matrix) { *m = synthetic.New("two", 1, 1, "A") }},
		{"other arm", func(m *synthetic.Matrix) { *m = synthetic.New("two", 1, 1, "A", "C") }},
		{"different order", func(m *synthetic.Matrix) { *m = synthetic.New("two", 1, 1, "B", "A") }},
		{"different rounds", func(m *synthetic.Matrix) { *m = synthetic.New("two", 1, 2, "A", "B") }},
		{"budget", func(m *synthetic.Matrix) { m.Plan["budget_usd"] = 3 }},
		{"timeout", func(m *synthetic.Matrix) { m.Plan["timeout_ns"] = time.Minute }},
		{"protocol", func(m *synthetic.Matrix) { m.Plan["protocol"] = "argus-bench/v999" }},
		{"assessment", func(m *synthetic.Matrix) { m.Plan["assessment"] = "argus-readonly/v1" }},
		{"release", func(m *synthetic.Matrix) { m.Plan["sleipnir_version"] = "v0.0.1" }},
		{"model", func(m *synthetic.Matrix) { m.Plan["model"] = "private-model" }},
		{"effort", func(m *synthetic.Matrix) { m.Plan["effort"] = "high" }},
		{"runtime", func(m *synthetic.Matrix) {
			m.Plan["file_only"] = true
			for i := range m.Samples {
				m.Samples[i].Image = ""
			}
		}},
		{"image", func(m *synthetic.Matrix) { m.Samples[1].Image = "private-image:2" }},
		{"split", func(m *synthetic.Matrix) {
			for i := range m.Samples {
				m.Samples[i].Split = "dev"
			}
		}},
		{"mixed split", func(m *synthetic.Matrix) {
			*m = synthetic.New("two", 2, 1, "A", "B")
			m.Samples[2].Split, m.Samples[3].Split = "dev", "dev"
		}},
		{"untrusted text", func(m *synthetic.Matrix) { m.Plan["comment"] = "private-model-answer" }},
		{"bad score", func(m *synthetic.Matrix) { m.Trial("A", 0, 1)["false_negatives"] = 1 }},
		{"bad latency", func(m *synthetic.Matrix) { m.Trial("A", 0, 1)["seconds"] = -.0001 }},
		{"missing counters", func(m *synthetic.Matrix) { delete(m.Trial("A", 1, 1), "false_positives") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := synthetic.New("two", 1, 1, "A", "B")
			tc.change(&m)
			dir := m.Write(t)
			r, err := Compare(t.Context(), baseline, dir)
			if err == nil || errors.Is(err, ErrIncomplete) || len(r.Corpora) > 0 ||
				strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "private-") {
				t.Fatal("invalid study accepted or leaked input", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Compare(ctx, baseline, baseline); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	for _, dirs := range [][]string{{baseline}, make([]string, maxCorpora+1)} {
		if _, err := Compare(t.Context(), dirs...); err == nil {
			t.Fatal("ignored corpus limit")
		}
	}
}
