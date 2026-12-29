package bench

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func TestDiagnosticsOnlyNameIsolatedPairs(t *testing.T) {
	one := []expectation{testLabel("(?i)alpha")}
	two := []expectation{one[0], testLabel("beta")}
	two[1].Start, two[1].End = 4, 4
	right := finding("one", "Alpha", 2)
	sameLine := finding("two", "unrelated wording", 2)
	sameLine.Anchor.Quote = "alpha"
	sameLine.Trace = []review.Step{{Cite: review.Cite{Quote: "alpha"}}}
	otherFile := finding("other", "alpha", 2)
	otherFile.Anchor.File = "widget.py"
	unproven := finding("unproven", "alpha", 2)
	unproven.Status = "unproven"
	long := finding("long", "alpha beta", 2)
	long.Anchor.Quote = "first\nsecond\nthird\n"
	for _, tt := range []struct {
		name     string
		labels   []expectation
		comments []review.Finding
		want     diagnostics
	}{
		{"silent", one, nil, diagnostics{NeitherFN: 1}},
		{"unproven", one, []review.Finding{unproven}, diagnostics{NeitherFN: 1}},
		{"clean control", nil, nil, diagnostics{}},
		{"control alarm", nil, []review.Finding{right}, diagnostics{NeitherFP: 1}},
		{"wrong file", one, []review.Finding{otherFile}, diagnostics{NeitherFP: 1, NeitherFN: 1, Anchors: &anchorCounts{DifferentFile: 1}}},
		{"no signal", one, []review.Finding{finding("one", "other", 9)}, diagnostics{NeitherFP: 1, NeitherFN: 1}},
		{"quote alone", one, []review.Finding{sameLine}, diagnostics{LocationOnly: 1}},
		{"text", one, []review.Finding{finding("one", "Alpha", 8)}, diagnostics{TextOnly: 1, Anchors: &anchorCounts{LaterFar: 1}}},
		{"both isolated", two, []review.Finding{sameLine, finding("two", "beta", 8)}, diagnostics{TextOnly: 1, LocationOnly: 1, Anchors: &anchorCounts{LaterFar: 1}}},
		{"strict", one, []review.Finding{right}, diagnostics{}},
		{"published dedup", one, []review.Finding{right, right}, diagnostics{}},
		{"strict duplicate", one, []review.Finding{right, finding("two", "alpha", 2)}, diagnostics{}},
		{"claimed label", one, []review.Finding{right, sameLine}, diagnostics{AmbiguousFP: 1}},
		{"claimed comment", two, []review.Finding{long}, diagnostics{AmbiguousFN: 1}},
		{"competing comments", one, []review.Finding{sameLine, finding("three", "other", 2)}, diagnostics{AmbiguousFP: 2, AmbiguousFN: 1}},
		{"competing labels", two, []review.Finding{finding("one", "beta", 2)}, diagnostics{AmbiguousFP: 1, AmbiguousFN: 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, d := evaluate(fixture{Expected: tt.labels}, &review.Report{Findings: tt.comments})
			if tt.want.Anchors == nil {
				tt.want.Anchors = &anchorCounts{}
			}
			if !reflect.DeepEqual(d, tt.want) || !d.valid(s) {
				t.Fatalf("score %+v, got %+v, want %+v", s, d, tt.want)
			}
		})
	}
}

func TestDiagnosticsPreserveScoresForAllTwoByTwoGraphs(t *testing.T) {
	// Each prediction can share either, both or neither condition with
	// each label. Enumerate all 4^4 assignments and both input orders.
	alpha, beta := testLabel("alpha"), testLabel("beta")
	beta.Start, beta.End = 4, 4
	comment := func(id string, bits int) review.Finding {
		text := [4]string{"other", "alpha", "beta", "alpha beta"}[bits>>2]
		f := finding(id, text, [4]int{8, 2, 4, 2}[bits&3])
		if bits&3 == 3 {
			f.Anchor.Quote = "first\nsecond\nthird"
		}
		return f
	}
	// Independent oracle for the conventional one-to-one maxima. A
	// complete matching can take exactly one of the two diagonals.
	best := func(a, b int) int {
		switch {
		case a&1 != 0 && b&2 != 0 || a&2 != 0 && b&1 != 0:
			return 2
		case a|b != 0:
			return 1
		}
		return 0
	}
	for bits := range 256 {
		left, right := bits&15, bits>>4
		a, b := comment("first", left), comment("second", right)
		textA, textB := left>>2, right>>2
		strictA, strictB := left&textA, right&textB
		tp := best(strictA, strictB)
		want := score{TruePositives: tp, FalsePositives: 2 - tp, FalseNegatives: 2 - tp,
			TextMatches: best(textA, textB), Duplicates: best(strictA, 0) + best(strictB, 0) - tp}
		var first diagnostics
		for i, labels := range [][]expectation{{alpha, beta}, {beta, alpha}} {
			for j, comments := range [][]review.Finding{{a, b}, {b, a}} {
				s, d := evaluate(fixture{Expected: labels}, &review.Report{Findings: comments})
				if s != want || !d.valid(s) {
					t.Fatalf("graph %08b: score %+v, want %+v, diagnostic counts %+v", bits, s, want, d)
				}
				if i+j == 0 {
					first = d
				} else if !reflect.DeepEqual(d, first) {
					t.Fatalf("graph %08b: order changed counts from %+v to %+v", bits, first, d)
				}
			}
		}
	}
}

func TestDiagnosticCheckpointCompatibility(t *testing.T) {
	o := testOptions(t)
	o.Configs = "B,E"
	cases := []fixture{
		{ID: "one", Pair: "first", Suite: "correctness", Split: "dev", Language: "python", Expected: []expectation{testLabel("alpha")}},
		{ID: "two", Pair: "first", Suite: "correctness", Split: "dev", Language: "python"},
		{ID: "three", Pair: "second", Suite: "correctness", Split: "dev", Language: "go"},
		{ID: "four", Pair: "third", Suite: "policy", Split: "holdout", Language: "go", Expected: []expectation{testLabel("beta")}},
	}
	for i := range cases {
		cases[i].digest = digest(cases[i].ID)
	}
	p, err := o.matrix(cases)
	if err != nil {
		t.Fatal(err)
	}
	a := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, task := range p.tasks() {
		x := goodAttempt(task)
		x.score = score{FalsePositives: 1, FalseNegatives: task.sample.Expected}
		if task.sample.Split == "holdout" {
			x.TextMatches = 1
		}
		a.Trials[task.key()] = []attempt{x}
	}
	checkpoint := func(dir string) []byte {
		raw, err := os.ReadFile(filepath.Join(dir, "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	oldDir := freeze(t, a)
	legacy, err := loadArchive(testRoot(t, oldDir))
	if err != nil {
		t.Fatal(err)
	}
	raw := checkpoint(oldDir)
	if bytes.Contains(raw, []byte("diagnostics")) || !bytes.Equal(raw, checkpoint(freeze(t, legacy))) || legacy.diagnosticReport() != "" {
		t.Fatal("legacy checkpoint was changed or retroactively classified")
	}
	for _, task := range p.tasks() {
		if task.arm.ID == "B" {
			a.Trials[task.key()][0].Diagnostics = map[string]*diagnostics{
				"one": {LocationOnly: 1}, "two": {NeitherFP: 1}, "four": {TextOnly: 1},
			}[task.sample.ID]
		}
	}
	o.Out, o.Report = freeze(t, a), true
	updated, err := loadArchive(testRoot(t, o.Out))
	if err != nil || !reflect.DeepEqual(a, updated) {
		t.Fatal("mixed checkpoint round trip", err)
	}
	s, err := Run(t.Context(), o, nil)
	if err != nil {
		t.Fatal(err)
	}
	requireRoundTrip(t, s)
	at := time.Unix(2, 0).UTC()
	before, after := legacy.summarize(at), updated.summarize(at)
	if !bytes.Equal(summaryBytes(t, before), summaryBytes(t, after)) ||
		!reflect.DeepEqual(compareHistory(legacy, legacy), compareHistory(legacy, updated)) {
		t.Fatal("diagnostic counts changed the summary or historical comparison")
	}
	o.Gate.MinPrecision = .01
	if o.Gate.Check(before) == nil || o.Gate.Check(after) == nil {
		t.Fatal("diagnostic counts bypassed the quality threshold")
	}
	b, err := os.ReadFile(filepath.Join(o.Out, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	report := string(b)
	checkMarkdownTables(t, report)
	for _, row := range []string{
		"|dev|correctness|B|2/3|2|1|1|0|0|1|0|0|0|",
		"|dev|correctness|E|0/3|" + strings.Repeat("—|", 9),
		"|holdout|policy|B|1/1|1|1|0|1|0|0|0|0|0|",
		"|holdout|policy|E|0/1|" + strings.Repeat("—|", 9),
	} {
		if strings.Count(report, row) != 1 {
			t.Error("missing or repeated diagnostic group", row)
		}
	}
}

func TestDiagnosticCheckpointRejectsImpossibleCounts(t *testing.T) {
	a := measured(t, testOptions(t))
	type invalid struct {
		name string
		s    score
		d    diagnostics
	}
	oneEach := score{FalsePositives: 1, FalseNegatives: 1}
	for _, task := range a.Plan.tasks() {
		if task.sample.Expected != 1 {
			continue
		}
		x := &a.Trials[task.key()][0]
		for _, tc := range []invalid{
			{"negative", oneEach, diagnostics{NeitherFP: -1, NeitherFN: 1, AmbiguousFP: 2}},
			{"oversized", oneEach, diagnostics{TextOnly: maxFindings + 1}},
			{"missing FP", oneEach, diagnostics{NeitherFN: 1}},
			{"missing FN", oneEach, diagnostics{NeitherFP: 1}},
			{"missing text match", oneEach, diagnostics{TextOnly: 1}},
			{"extra text match", score{FalsePositives: 1, FalseNegatives: 1, TextMatches: 1}, diagnostics{LocationOnly: 1}},
			{"isolated ambiguity", oneEach, diagnostics{AmbiguousFP: 1, AmbiguousFN: 1}},
			{"silence", score{FalseNegatives: 1}, diagnostics{AmbiguousFN: 1}},
			{"duplicate without match", score{FalsePositives: 1, FalseNegatives: 1, Duplicates: 1}, diagnostics{NeitherFN: 1}},
		} {
			x.score, x.Diagnostics = tc.s, &tc.d
			if a.validate() == nil {
				t.Error("accepted invalid diagnostics", tc.name)
			}
		}
		x.score, x.Failure, x.Diagnostics = score{}, "timeout", &diagnostics{}
		if a.validate() == nil {
			t.Fatal("failed trial may not contribute diagnostics")
		}
		raw, err := json.Marshal(x.Diagnostics)
		var fields map[string]int
		if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 6 {
			t.Fatal("expected exactly six integer counters")
		}
		for _, bad := range []string{
			`{}`, `{"claim":"unexpected"}`,
			strings.Replace(string(raw), `"text_only":0`, `"text_only":null`, 1),
			strings.Replace(string(raw), `"text_only":0`, `"text_only":"zero"`, 1),
			strings.Replace(string(raw), `"text_only":0`, `"Text_Only":0`, 1),
			strings.Replace(string(raw), `"text_only":0`, `"text_only":0,"text_only":1`, 1),
			strings.Replace(string(raw), `"text_only":0`, `"text_only":0,"claim":"unexpected"`, 1),
		} {
			if decode([]byte(`{"diagnostics":`+bad+`}`), &attempt{}) == nil {
				t.Fatal("accepted malformed diagnostic metadata", bad)
			}
		}
		return
	}
	t.Fatal("expected one single-label fixture")
}
