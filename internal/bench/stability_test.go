package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Build invented checkpoints directly. No generator, source files or
// benchmark corpus are needed to test the analysis.
func fakeStability(t *testing.T, seed, families, rounds int, configs string) archive {
	t.Helper()
	o := Defaults()
	o.Configs, o.Repeat, o.Image = configs, rounds, "private-image:1"
	var cases []fixture
	for i := range families * 2 {
		c := fixture{ID: fmt.Sprintf("private-case-%d", i), Pair: fmt.Sprintf("private-pair-%d", i/2),
			Split: "dev", Suite: "correctness", Language: "python", digest: digest([2]int{seed, i})}
		if i%2 == 0 {
			c.Expected = []expectation{testLabel("synthetic")}
		}
		cases = append(cases, c)
	}
	p, err := o.matrix(cases)
	if err != nil {
		t.Fatal(err)
	}
	a := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, t := range p.tasks() {
		a.Trials[t.key()] = []attempt{goodAttempt(t)}
	}
	return a
}

func stabilityKey(a archive, id string, i, round int) string {
	return task{arm: arm{ID: id}, sample: a.Plan.Samples[i], round: round}.key()
}

func stabilityAttempt(a archive, id string, i, round int) *attempt {
	rows := a.Trials[stabilityKey(a, id, i, round)]
	return &rows[len(rows)-1]
}

// Enumerate all 9,837 sequences of perfect, imperfect and missing
// observations across two through eight checkpoints.
func TestStabilityExhaustiveOutcomes(t *testing.T) {
	combinations := 3
	for n := 2; n <= maxStabilityInputs; n++ {
		combinations *= 3
		for code := range combinations {
			u := stabilityUnit{}
			missing, variantPasses := 0, 0
			digits := code
			for i := range n {
				state := digits % 3
				digits /= 3
				u.imperfect[i] = state == 1
				if state == 2 {
					missing++
				}
				if i > 0 && state == 0 {
					variantPasses++
				}
			}
			u.missing = missing > 0
			want := stabilityCounts{Total: 1}
			switch {
			case missing > 0:
				want.NoObservation = 1
			case variantPasses == 0 && code%3 == 0:
				want.Lost = 1
			case variantPasses == 0:
				want.StableNonPerfect = 1
			case variantPasses == n-1 && code%3 == 0:
				want.StablePerfect = 1
			case variantPasses == n-1:
				want.Gained = 1
			default:
				want.Mixed = 1
			}
			var got stabilityCounts
			got.observe(u, n)
			if got != want {
				t.Fatalf("n=%d state=%d got %+v want %+v", n, code, got, want)
			}
		}
	}
}

func TestStabilityFamiliesAndMissing(t *testing.T) {
	base := fakeStability(t, 0, 6, 2, "E,H")
	one := fakeStability(t, 1, 6, 2, "E,H")
	two := fakeStability(t, 2, 6, 2, "E,H")
	// Family zero stays perfect. In family one the missed regression is
	// replaced by a control alarm, in a different round of variant one.
	miss := score{FalseNegatives: 1}
	alarm := score{FalsePositives: 1}
	stabilityAttempt(base, "E", 2, 1).score = miss
	stabilityAttempt(one, "E", 3, 2).score = alarm
	stabilityAttempt(two, "E", 2, 1).score = miss
	stabilityAttempt(base, "E", 5, 1).score = alarm
	stabilityAttempt(one, "E", 6, 1).score = miss
	stabilityAttempt(two, "E", 6, 1).score = miss
	stabilityAttempt(two, "E", 9, 2).score = alarm
	delete(two.Trials, stabilityKey(two, "E", 10, 1))
	r, err := Stability(t.Context(), freeze(t, base), freeze(t, one), freeze(t, two))
	if !errors.Is(err, ErrStabilityIncomplete) || r.ObservationsComplete || r.ResourcesComplete ||
		len(r.Rows) != 6 || r.Inputs[2].Pending != 1 || r.Families != 6 || r.Cases != 12 || r.Rounds != 2 {
		t.Fatal("incomplete study escaped", err)
	}
	all := r.Rows[0]
	want := stabilityCounts{Total: 6, StablePerfect: 1, StableNonPerfect: 1, Gained: 1, Lost: 1, Mixed: 1, NoObservation: 1}
	if all.Arm != "E" || all.Input != 0 || all.Families != want || all.OpposingFamilies != 1 || all.ChangedFamilies != 4 {
		t.Fatalf("incorrect family partition %+v", all)
	}
	if all.CaseRounds != (stabilityCounts{Total: 24, StablePerfect: 18, Gained: 1, Lost: 1, Mixed: 3, NoObservation: 1}) {
		t.Fatal("case-round mismatches", all.CaseRounds)
	}
	if all.Drift != (stabilityDrift{Matched: 23, Changed: 5, TP: 2, FP: 3, FN: 2, Text: 2}) {
		t.Fatal("incorrect matched drift", all.Drift)
	}
	if all.Seconds.Measured != 23 || all.Tokens.Measured != 23 || all.Seconds.Delta != nil || all.Tokens.Variant != nil {
		t.Fatal("estimated resources from survivors")
	}
	if h := r.Rows[1]; h.Arm != "H" || h.Families.StablePerfect != 6 || h.Drift.Matched != 24 || h.Seconds.Delta == nil {
		t.Fatal("another panel lost observations", h)
	}
	if x := r.Rows[2]; x.Input != 1 || x.Families != (stabilityCounts{Total: 6, StablePerfect: 3, StableNonPerfect: 1, Gained: 1, Lost: 1}) ||
		x.Drift.Matched != 24 || x.Seconds.Delta == nil || x.Tokens.Delta == nil {
		t.Fatal("unrelated missing variant affected a fully paired row", x)
	}
	if x := r.Rows[4]; x.Input != 2 || x.Families.NoObservation != 1 || x.Families.Mixed != 0 || x.OpposingFamilies != 0 {
		t.Fatal("incorrect individual variation", x)
	}
	text := r.Markdown()
	if !strings.Contains(text, "Incomplete reviews") || !strings.Contains(text, "|All|E|6|1|1|1|1|1|1|") || !strings.Contains(text, "23/24|—|—|—") {
		t.Fatal("missing completion or uncertainty information")
	}
}

func TestStabilityCounterDriftAndDiagnosticCoverage(t *testing.T) {
	base := fakeStability(t, 0, 3, 1, "F")
	variant := fakeStability(t, 1, 3, 1, "F")
	for _, a := range []archive{base, variant} {
		x := stabilityAttempt(a, "F", 0, 1)
		x.score = score{FalsePositives: 1, FalseNegatives: 1, TextMatches: 1}
		x.Diagnostics = &diagnostics{TextOnly: 1, Anchors: &anchorCounts{EarlierOne: 1}}
		y := stabilityAttempt(a, "F", 2, 1)
		y.score = score{FalsePositives: 1, FalseNegatives: 1}
		y.Diagnostics = &diagnostics{LocationOnly: 1, Anchors: &anchorCounts{}}
		stabilityAttempt(a, "F", 3, 1).Diagnostics = &diagnostics{}
		stabilityAttempt(a, "F", 4, 1).FalsePositives = 1
	}
	stabilityAttempt(variant, "F", 0, 1).Diagnostics.Anchors = &anchorCounts{LaterFar: 1}
	stabilityAttempt(variant, "F", 2, 1).Diagnostics = &diagnostics{NeitherFN: 1, NeitherFP: 1, Anchors: &anchorCounts{DifferentFile: 1}}
	stabilityAttempt(variant, "F", 3, 1).Diagnostics.Anchors = &anchorCounts{}
	stabilityAttempt(base, "F", 4, 1).Duplicates = 1
	stabilityAttempt(variant, "F", 5, 1).Unproven = 1
	r, err := Stability(t.Context(), freeze(t, base), freeze(t, variant))
	if err != nil || len(r.Rows) != 1 {
		t.Fatal(err)
	}
	row := r.Rows[0]
	want := stabilityDrift{Matched: 6, Changed: 2, Duplicates: 1, Unproven: 1, DiagnosticCoverage: 3, Diagnostics: 1, AnchorCoverage: 2, Anchors: 2}
	if row.Drift != want || row.Families.StableNonPerfect != 3 || row.ChangedFamilies != 1 || row.OpposingFamilies != 0 {
		t.Fatalf("measurements changed scoring or lacked coverage %+v", row)
	}
}

func TestStabilityPairedResourceAccounting(t *testing.T) {
	for _, mode := range []string{"complete", "missing usage", "missing duration", "failed"} {
		t.Run(mode, func(t *testing.T) {
			base := fakeStability(t, 0, 1, 1, "G")
			one := fakeStability(t, 1, 1, 1, "G")
			two := fakeStability(t, 2, 1, 1, "G")
			k := stabilityKey(base, "G", 0, 1)
			prior := base.Trials[k][0]
			prior.score = score{}
			prior.Failure = "timeout"
			prior.InputTokens, prior.OutputTokens = 80, 20
			for i := range 2 {
				x, y := stabilityAttempt(one, "G", i, 1), stabilityAttempt(two, "G", i, 1)
				x.Seconds, x.InputTokens = 6, 700
				y.Seconds, y.InputTokens = 4, 500
			}
			switch mode {
			case "missing usage":
				prior.UsageKnown = false
			case "missing duration":
				prior.Seconds = 0
			case "failed":
				two.Trials[k] = []attempt{prior}
			}
			base.Trials[k] = append([]attempt{prior}, base.Trials[k]...)
			r, err := Stability(t.Context(), freeze(t, base), freeze(t, one), freeze(t, two))
			if (mode == "complete") != (err == nil) || err != nil && !errors.Is(err, ErrStabilityIncomplete) || r.Inputs[0].Retries != 1 {
				t.Fatal("incorrect exit condition", err)
			}
			row := r.Rows[0]
			if mode == "failed" {
				if row.Families.NoObservation != 1 || row.CaseRounds.NoObservation != 1 || r.Inputs[2].Failed != 1 ||
					row.Tokens.Delta != nil || row.Seconds.Delta != nil || r.ObservationsComplete {
					t.Fatal("failure was scored")
				}
				return
			}
			if !r.ObservationsComplete || r.ResourcesComplete != (mode == "complete") || row.Families.StablePerfect != 1 {
				t.Fatal("measurement completeness was confused with score coverage")
			}
			if mode == "missing duration" {
				if row.Seconds.Measured != 1 || row.Seconds.Delta != nil {
					t.Fatal("unknown duration became zero")
				}
			} else {
				ptrEquals(t, "base time", row.Seconds.Original, 3)
				ptrEquals(t, "variant time", row.Seconds.Variant, 5)
				ptrEquals(t, "paired time", row.Seconds.Delta, 2)
				ptrEquals(t, "individual time", r.Rows[1].Seconds.Delta, 3)
			}
			if mode == "missing usage" {
				if row.Tokens.Measured != 1 || row.Tokens.Delta != nil {
					t.Fatal("unknown usage became zero")
				}
			} else {
				ptrEquals(t, "base tokens", row.Tokens.Original, 550)
				ptrEquals(t, "variant tokens", row.Tokens.Variant, 700)
				ptrEquals(t, "paired tokens", row.Tokens.Delta, 150)
				ptrEquals(t, "individual tokens", r.Rows[2].Tokens.Delta, 50)
			}
		})
	}
}

func TestStabilityControlsAndSafety(t *testing.T) {
	makeRun := func(seed int) archive { return fakeStability(t, seed, 1, 1, "E,H") }
	base := makeRun(0)
	dir := freeze(t, base)
	for name, modify := range map[string]func(*archive){
		"identical":         func(a *archive) { *a = base },
		"prior digest":      func(a *archive) { a.Plan.Samples[0].Digest = base.Plan.Samples[0].Digest },
		"duplicate digest":  func(a *archive) { a.Plan.Samples[0].Digest = a.Plan.Samples[1].Digest },
		"reassigned digest": func(a *archive) { a.Plan.Samples[0].Digest = base.Plan.Samples[1].Digest },
		"unmatched control": func(a *archive) { a.Plan.Samples = a.Plan.Samples[:1]; clear(a.Trials) },
		"order":             func(a *archive) { slices.Reverse(a.Plan.Samples) },
		"arm order":         func(a *archive) { slices.Reverse(a.Plan.Arms) },
		"arm membership":    func(a *archive) { *a = fakeStability(t, 2, 1, 1, "E") },
		"nonpanel":          func(a *archive) { *a = fakeStability(t, 2, 1, 1, "D,E") },
		"case":              func(a *archive) { a.Plan.Samples[0].ID = "new-case"; clear(a.Trials) },
		"family": func(a *archive) {
			for i := range a.Plan.Samples {
				a.Plan.Samples[i].Pair = "other"
			}
		},
		"split": func(a *archive) {
			for i := range a.Plan.Samples {
				a.Plan.Samples[i].Split = "holdout"
			}
		},
		"language": func(a *archive) {
			for i := range a.Plan.Samples {
				a.Plan.Samples[i].Language = "go"
			}
		},
		"suite": func(a *archive) {
			for i := range a.Plan.Samples {
				a.Plan.Samples[i].Suite = "policy"
			}
		},
		"labels":     func(a *archive) { a.Plan.Samples[0].Expected++; clear(a.Trials) },
		"image":      func(a *archive) { a.Plan.Samples[1].Image = "private-image:2" },
		"assessment": func(a *archive) { a.Plan.Assessment = "argus-readonly/v999" },
		"protocol":   func(a *archive) { a.Plan.Protocol = "argus-bench/v999" },
		"model":      func(a *archive) { a.Plan.Model = "private-model" },
		"effort":     func(a *archive) { a.Plan.Effort = "other" },
		"release":    func(a *archive) { a.Plan.Version = "v0.0.1" },
		"budget":     func(a *archive) { a.Plan.BudgetUSD++ },
		"timeout":    func(a *archive) { a.Plan.Timeout += time.Second },
		"rounds":     func(a *archive) { a.Plan.Repeat++ },
		"runtime": func(a *archive) {
			a.Plan.Restricted, a.Plan.FileOnly = true, true
			for i := range a.Plan.Samples {
				a.Plan.Samples[i].Image = ""
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			other := makeRun(1)
			modify(&other)
			other.Plan.Corpus = digest(other.Plan.Samples)
			path := freeze(t, other)
			got, err := Stability(t.Context(), dir, path)
			if err == nil || errors.Is(err, ErrStabilityIncomplete) || !reflect.DeepEqual(got, StabilityReport{}) ||
				strings.Contains(err.Error(), "private-") || strings.Contains(err.Error(), path) {
				t.Fatal("incompatible data accepted or echoed", err)
			}
		})
	}
	other := freeze(t, makeRun(1))
	for _, dirs := range [][]string{{dir}, make([]string, 9), {dir, other, other}} {
		if _, err := Stability(t.Context(), dirs...); err == nil {
			t.Fatal("invalid inputs accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Stability(ctx, dir, other); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	lock, err := lockDirectory(testRoot(t, other))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Stability(t.Context(), dir, other); err == nil {
		t.Fatal("active study was read")
	}
}

func TestStabilityBoundedRedactedReports(t *testing.T) {
	var dirs []string
	for i := range maxStabilityInputs {
		a := fakeStability(t, i, 8, 3, "E,F,G,H")
		a.Plan.FileOnly, a.Plan.Restricted = true, true
		for j := range a.Plan.Samples {
			a.Plan.Samples[j].Image = ""
		}
		a.Plan.Corpus = digest(a.Plan.Samples)
		dirs = append(dirs, freeze(t, a))
	}
	read := func() []byte {
		b, err := os.ReadFile(filepath.Join(dirs[0], "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := read()
	r, err := Stability(t.Context(), dirs...)
	if err != nil || len(r.Rows) != 32 || len(r.Inputs) != 8 || r.Runtime != EvidenceOnlyRuntime {
		t.Fatal("incorrect matrix size", err)
	}
	if !bytes.Equal(before, read()) {
		t.Fatal("modified benchmark counters")
	}
	for _, row := range r.Rows {
		if row.Families.StablePerfect != 8 || row.CaseRounds.StablePerfect != 48 || row.Drift.Matched != 48 || row.Drift.Changed != 0 {
			t.Fatal("variations or repeats became extra families")
		}
	}
	b, err := json.MarshalIndent(r, "", "  ")
	md := r.Markdown()
	if err != nil || len(b) > 128<<10 || len(md) > 40<<10 {
		t.Fatal("report not bounded")
	}
	var decoded StabilityReport
	if json.Unmarshal(b, &decoded) != nil || !reflect.DeepEqual(r, decoded) || decoded.Markdown() != md {
		t.Fatal("JSON and Markdown reports disagree")
	}
	for _, bad := range append(dirs, "private-", "%!", `"winner"`, `"p_value"`) {
		if strings.Contains(md+string(b), bad) {
			t.Fatal("unsafe or broken report")
		}
	}
	width, rows, tables := 0, 0, 0
	for _, line := range strings.Split(md, "\n") {
		if !strings.HasPrefix(line, "|") {
			if rows != 0 && rows < 3 {
				t.Fatal("empty table")
			}
			width, rows = 0, 0
			continue
		}
		cols := strings.Split(strings.Trim(line, "|"), "|")
		if rows == 0 {
			width = len(cols)
			tables++
		}
		if width != len(cols) || !strings.HasSuffix(line, "|") {
			t.Fatal("table width", line)
		}
		if rows == 1 {
			for _, col := range cols {
				if strings.Trim(col, ":") != "---" {
					t.Fatal("separator", line)
				}
			}
		}
		rows++
	}
	if tables != 5 {
		t.Fatal("missing table")
	}
}

func TestStabilityVariantOrderAndSharedTransform(t *testing.T) {
	base, one, two := fakeStability(t, 0, 2, 2, "G"), fakeStability(t, 1, 2, 2, "G"), fakeStability(t, 2, 2, 2, "G")
	// Two position seeds may apply the same offset to one family. Both
	// remain distinct studies and the original family still counts once.
	for i := range 2 {
		two.Plan.Samples[i].Digest = one.Plan.Samples[i].Digest
	}
	two.Plan.Corpus = digest(two.Plan.Samples)
	stabilityAttempt(base, "G", 0, 1).score = score{FalseNegatives: 1}
	stabilityAttempt(one, "G", 2, 2).score = score{FalseNegatives: 1}
	stabilityAttempt(two, "G", 1, 1).score = score{FalsePositives: 1}
	stabilityAttempt(two, "G", 2, 1).Seconds = 7
	root, left, right := freeze(t, base), freeze(t, one), freeze(t, two)
	a, err := Stability(t.Context(), root, left, right)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Stability(t.Context(), root, right, left)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Rows[0], b.Rows[0]) || a.Rows[0].Families.Mixed != 2 ||
		a.Rows[0].CaseRounds.Total != 8 || a.Rows[0].OpposingFamilies != 1 {
		t.Fatal("variant order or shared transforms distorted the combined result")
	}
}
