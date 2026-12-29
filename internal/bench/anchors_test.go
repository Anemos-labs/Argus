package bench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

// Independent reference: visit all pairs of lines, including interior
// overlaps. The production code only needs the two closest endpoints.
func referenceGap(first, last, start, end int) int {
	best := 1 << 20
	for i := first; i <= last; i++ {
		for j := start; j <= end; j++ {
			if max(i-j, j-i) < max(best, -best) {
				best = i - j
			}
		}
	}
	return best
}

func referenceBucket(d *anchorCounts, gap int) {
	switch {
	case gap < -3:
		d.EarlierFar++
	case gap < -1:
		d.EarlierNear++
	case gap == -1:
		d.EarlierOne++
	case gap == 1:
		d.LaterOne++
	case gap > 3:
		d.LaterFar++
	case gap > 1:
		d.LaterNear++
	}
}

func TestAnchorDistancesForEveryInclusiveRange(t *testing.T) {
	e := testLabel("alpha")
	for first := 1; first <= 11; first++ {
		for last := first; last <= 11; last++ {
			f := finding("single", "alpha", first)
			f.Anchor.Quote = strings.Repeat("line\n", last-first+1)
			rep := &review.Report{Findings: []review.Finding{f}}
			for start := 1; start <= 11; start++ {
				for end := start; end <= 11; end++ {
					e.Start, e.End = start, end
					gap := referenceGap(first, last, start, end)
					want := score{TextMatches: 1, FalsePositives: 1, FalseNegatives: 1}
					if gap == 0 {
						want = score{TextMatches: 1, TruePositives: 1}
					}
					var counts anchorCounts
					referenceBucket(&counts, gap)
					got, d := evaluate(fixture{Expected: []expectation{e}}, rep)
					if got != want || !d.valid(got) || d.Anchors == nil || *d.Anchors != counts {
						t.Fatalf("citation %d–%d and label %d–%d produced score %+v and counts %+v", first, last, start, end, got, d.Anchors)
					}
				}
			}
		}
	}
}

// Exhaust the two-prediction assignments to two labels or no label.
func assignmentCount(edges [2][2]bool) int {
	best := 0
	for i := range 3 {
		for j := range 3 {
			if i < 2 && (i == j || !edges[0][i]) || j < 2 && !edges[1][j] {
				continue
			}
			n := 0
			if i < 2 {
				n++
			}
			if j < 2 {
				n++
			}
			best = max(best, n)
		}
	}
	return best
}

func TestAnchorIsolationAcrossFilesAndLabels(t *testing.T) {
	labels := []expectation{testLabel("alpha"), testLabel("beta")}
	labels[0].Start, labels[0].End = 3, 4
	labels[1].Path, labels[1].Start, labels[1].End = "second.py", 8, 10
	paths := []string{labels[0].Path, labels[1].Path, "other.py"}
	words := [4]string{"ordinary", "alpha", "beta", "alpha beta"}
	lines := []int{1, 3, 6, 9, 14}
	for files := range 9 {
		for loc := range 25 {
			for text := range 16 {
				var findings []review.Finding
				var strict, weak, same, anySignal, other [2][2]bool
				var gaps [2][2]int
				for i := range 2 {
					line := lines[[2]int{loc % 5, loc / 5}[i]]
					mask := (text >> (2 * i)) & 3
					f := finding([]string{"one", "two"}[i], words[mask], line)
					f.Anchor.File = paths[[2]int{files % 3, files / 3}[i]]
					// Source text must never create a diagnosis match.
					f.Anchor.Quote = strings.Repeat("alpha beta\n", 2+i)
					findings = append(findings, f)
					for j, e := range labels {
						hit := mask&(1<<j) != 0
						gaps[i][j] = referenceGap(line, line+1+i, e.Start, e.End)
						if f.Anchor.File == e.Path {
							weak[i][j] = hit
							strict[i][j] = hit && gaps[i][j] == 0
							same[i][j] = hit || gaps[i][j] == 0
						} else {
							other[i][j] = hit
						}
						anySignal[i][j] = same[i][j] || other[i][j]
					}
				}
				tp := assignmentCount(strict)
				want := score{TruePositives: tp, FalsePositives: 2 - tp, FalseNegatives: 2 - tp, TextMatches: assignmentCount(weak)}
				var counts anchorCounts
				for i := range 2 {
					if strict[i][0] || strict[i][1] {
						want.Duplicates++
					}
					for j := range 2 {
						// Directly check the other comment and other label
						// for a competing association on either endpoint.
						if weak[i][j] && !same[1-i][j] && !same[i][1-j] {
							referenceBucket(&counts, gaps[i][j])
						}
						if other[i][j] && !anySignal[1-i][j] && !anySignal[i][1-j] {
							counts.DifferentFile++
						}
					}
				}
				want.Duplicates -= tp
				got, d := evaluate(fixture{Expected: labels}, &review.Report{Findings: findings})
				if got != want || !d.valid(got) || d.Anchors == nil || *d.Anchors != counts {
					t.Fatalf("files %d, ranges %d, words %d: got %+v %+v, want %+v %+v", files, loc, text, got, d.Anchors, want, counts)
				}
			}
		}
	}
}

func TestAnchorCheckpointCompatibilityAndPanelAnnotations(t *testing.T) {
	o := Defaults()
	o.Configs, o.Repeat, o.FileOnly, o.Restricted = "E,F,G,H", 2, true, true
	p, err := o.matrix([]fixture{
		{ID: "one", Pair: "pair", Suite: "policy", Split: "dev", Language: "go", digest: digest("one"), Expected: []expectation{testLabel("alpha")}},
		{ID: "two", Pair: "pair", Suite: "policy", Split: "dev", Language: "go", digest: digest("two")},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, task := range p.tasks() {
		x := goodAttempt(task)
		x.Diagnostics = &diagnostics{}
		var trials []attempt
		if task.sample.Expected > 0 {
			x.score = score{FalsePositives: 1, FalseNegatives: 1, TextMatches: 1}
			x.Diagnostics.TextOnly = 1
			if task.arm.ID == "G" {
				x.TextMatches = 0
				x.Diagnostics = &diagnostics{NeitherFP: 1, NeitherFN: 1}
			}
			if task.arm.ID == "H" && task.round == 1 {
				n := 7
				trials = append(trials,
					attempt{StartedAt: x.StartedAt, Failure: "panel_workers", Rejected: &panelRejection{Reason: "invalid_anchor", Usable: &n}},
					attempt{StartedAt: x.StartedAt, Failure: "panel_session", PanelStop: &panelStop{Role: "worker", Stage: "result", Reason: "unfinished"}},
				)
			}
		}
		a.Trials[task.key()] = append(trials, x)
	}
	read := func(dir, name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	dir := freeze(t, a)
	old, err := ReadFrozen(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := read(dir, "results.json")
	if !bytes.Equal(raw, read(freeze(t, old), "results.json")) || bytes.Contains(raw, []byte(`"anchors"`)) || strings.Contains(old.diagnosticReport(), "Citation distances") {
		t.Fatal("legacy diagnostics changed")
	}
	for _, task := range p.tasks() {
		if task.arm.ID == "E" || task.arm.ID == "F" && task.round == 1 && task.sample.Expected > 0 {
			continue
		}
		x, _ := a.completed(task)
		counts := &anchorCounts{}
		if task.sample.Expected > 0 {
			switch task.arm.ID {
			case "F":
				counts.EarlierOne++
			case "G":
				counts.DifferentFile++
			case "H":
				counts.LaterNear++
			}
		}
		x.Diagnostics.Anchors = counts
	}
	mixedDir := freeze(t, a)
	newer, err := ReadFrozen(t.Context(), mixedDir)
	if err != nil || !reflect.DeepEqual(newer, a) {
		t.Fatal("mixed checkpoint roundtrip", err)
	}
	at := time.Unix(1, 0).UTC()
	if !bytes.Equal(summaryBytes(t, old.summarize(at)), summaryBytes(t, newer.summarize(at))) ||
		!reflect.DeepEqual(compareHistory(old, old), compareHistory(old, newer)) {
		t.Fatal("anchor statistics changed public scores or comparisons")
	}
	s, err := newer.writeReports(testRoot(t, mixedDir))
	if err != nil || s.Retries != 2 || s.Completed != 16 {
		t.Fatal("retry or completion count changed", err)
	}
	requireRoundTrip(t, s)
	if bytes.Contains(read(mixedDir, "summary.json"), []byte(`"anchors"`)) {
		t.Fatal("private data escaped into the dashboard")
	}
	report := string(read(mixedDir, "report.md"))
	checkMarkdownTables(t, report)
	for _, row := range []string{
		"|dev|policy|E|0/4|" + strings.Repeat("—|", 8),
		"|dev|policy|F|3/4|1|1|0|0|0|0|0|0|",
		"|dev|policy|G|4/4|0|0|0|0|0|0|0|2|",
		"|dev|policy|H|4/4|2|0|0|0|0|2|0|0|",
		"|H|invalid_anchor|7/8|1|", "|H|worker|result|unfinished|1|",
	} {
		if strings.Count(report, row) != 1 {
			t.Fatal("missing or repeated row", row)
		}
	}
	for _, rows := range newer.Trials {
		if len(rows) > 1 {
			rows[0].Diagnostics = &diagnostics{Anchors: &anchorCounts{}}
			if newer.validateCounters() == nil {
				t.Fatal("accepted diagnostic counts for a failed attempt")
			}
			return
		}
	}
	t.Fatal("retry fixture missing")
}

func TestAnchorShapeAndCounterValidation(t *testing.T) {
	const old = `{"location_only":0,"text_only":1,"neither_fp":0,"neither_fn":0,"ambiguous_fp":0,"ambiguous_fn":0}`
	d := diagnostics{Anchors: &anchorCounts{EarlierOne: 1}}
	if err := json.Unmarshal([]byte(old), &d); err != nil || d.Anchors != nil {
		t.Fatal("reused value retained a prior measurement")
	}
	if raw, err := json.Marshal(d); err != nil || string(raw) != old {
		t.Fatal("old diagnostic wire format changed")
	}
	d.Anchors = &anchorCounts{EarlierOne: 1}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []string{
		"", `"earlier_1":null,`, `"earlier_1":"1",`, `"earlier_1":true,`,
		`"earlier_1":1,"earlier_1":1,`, `"Earlier_1":1,`, `"earlier_1":1,"claim":"private",`,
	} {
		invalid := strings.Replace(string(raw), `"earlier_1":1,`, replacement, 1)
		if json.Unmarshal([]byte(invalid), &diagnostics{}) == nil {
			t.Fatal("invalid anchor schema accepted")
		}
	}
	for _, invalid := range []string{"null", "[]", "{}", "false"} {
		b := strings.TrimSuffix(old, "}") + `,"anchors":` + invalid + "}"
		if json.Unmarshal([]byte(b), &diagnostics{}) == nil {
			t.Fatal("empty or malformed object accepted")
		}
	}
	s := score{FalsePositives: 1, FalseNegatives: 1, TextMatches: 1}
	for _, c := range []anchorCounts{
		{}, {EarlierOne: 2, LaterOne: -1}, {LaterFar: maxFindings + 1}, {EarlierOne: 1, LaterOne: 1}, {LaterNear: 1, DifferentFile: 1},
	} {
		d.Anchors = &c
		if d.valid(s) {
			t.Fatal("impossible distance counts accepted", c)
		}
	}
}

func BenchmarkAnchorMatchBound(b *testing.B) {
	var c fixture
	var rep review.Report
	for i := range 16 {
		e := testLabel("expected")
		e.Path = fmt.Sprintf("file-%d", i)
		c.Expected = append(c.Expected, e)
	}
	for i := range maxFindings {
		rep.Findings = append(rep.Findings, finding(fmt.Sprintf("comment-%d", i), "expected", 1))
	}
	b.ReportAllocs()
	for b.Loop() {
		s, d := evaluate(c, &rep)
		if s.FalsePositives != maxFindings || s.FalseNegatives != 16 || d.Anchors.DifferentFile != 0 || !d.valid(s) {
			b.Fatal("ambiguous cross-file matches counted")
		}
	}
}
