package bench

import (
	"regexp"
	"testing"

	"github.com/anemos-labs/argus/internal/review"
)

func finding(id, claim string, line int) review.Finding {
	return review.Finding{
		ID: id, Claim: claim, Title: "Functional review", Status: "confirmed", Category: id,
		Confirms: 2, Severity: "medium",
		Anchor: &review.Cite{File: "wall.py", Line: line, Quote: "label"},
	}
}

func testLabel(term string) expectation {
	return expectation{Path: "wall.py", Start: 2, End: 2, re: regexp.MustCompile(term)}
}

func TestActionableScoring(t *testing.T) {
	c := fixture{Expected: []expectation{testLabel("pending")}}
	pending := finding("a", "includes pending cards", 2)
	duplicate := finding("b", "pending entries become visible", 2)
	wrongFile := finding("c", "pending cards", 2)
	wrongFile.Anchor.File = "unrelated.py"
	wrongLine := finding("d", "pending cards", 3)
	substring := finding("e", "unrelated change", 2)
	substring.Anchor.Quote = "pending"
	substring.Trace = []review.Step{{Cite: review.Cite{Quote: "pending"}}}
	unverified := finding("f", "pending cards", 2)
	unverified.Confirms = 0
	unproven := finding("g", "pending cards", 2)
	unproven.Status = "unproven"
	rejected := finding("h", "pending cards", 2)
	rejected.Status = "rejected"
	multiline := finding("i", "pending cards", 1)
	multiline.Anchor.Quote = "first\nsecond\n"
	for _, tt := range []struct {
		name     string
		findings []review.Finding
		want     score
	}{
		{"silence", nil, score{FalseNegatives: 1}},
		{"direct", []review.Finding{pending}, score{TruePositives: 1, TextMatches: 1}},
		{"semantic duplicate", []review.Finding{pending, duplicate}, score{TruePositives: 1, TextMatches: 1, FalsePositives: 1, Duplicates: 1}},
		{"published dedup", []review.Finding{pending, pending}, score{TruePositives: 1, TextMatches: 1}},
		{"wrong file", []review.Finding{wrongFile}, score{FalsePositives: 1, FalseNegatives: 1}},
		{"wrong line", []review.Finding{wrongLine}, score{FalsePositives: 1, FalseNegatives: 1, TextMatches: 1}},
		{"quote alone", []review.Finding{substring}, score{FalsePositives: 1, FalseNegatives: 1}},
		{"not actionable", []review.Finding{unverified, rejected, unproven}, score{FalseNegatives: 1, Unproven: 1}},
		{"multiline", []review.Finding{multiline}, score{TruePositives: 1, TextMatches: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := evaluate(c, &review.Report{Findings: tt.findings})
			if got != tt.want || !got.valid(1) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	if got, _ := evaluate(fixture{}, &review.Report{Findings: []review.Finding{pending}}); got.FalsePositives != 1 || got.utility() != 0 {
		t.Fatal(got)
	}
	if (score{}).utility() != 1 {
		t.Fatal("clean silent control must pass")
	}
}

func TestOneToOneMaximizesMatches(t *testing.T) {
	c := fixture{Expected: []expectation{testLabel("alpha"), testLabel("beta")}}
	wide, narrow := finding("broad", "alpha and beta", 2), finding("narrow", "alpha", 2)
	for _, order := range [][]review.Finding{{wide, narrow}, {narrow, wide}} {
		got, _ := evaluate(c, &review.Report{Findings: order})
		if got.TruePositives != 2 || got.FalsePositives != 0 || got.FalseNegatives != 0 {
			t.Errorf("greedy matching lost a diagnosis: %+v", got)
		}
	}
	got, _ := evaluate(c, &review.Report{Findings: []review.Finding{wide}})
	if got.TruePositives != 1 || got.FalseNegatives != 1 {
		t.Fatal("one finding satisfied two labels")
	}
}

func TestMaximumAgainstExhaustiveOracle(t *testing.T) {
	// Every bipartite graph on 3x3 vertices, compared with direct enumeration.
	for bits := range 1 << 9 {
		edges := make([][]int, 3)
		for i := range 3 {
			for j := range 3 {
				if bits&(1<<(3*i+j)) != 0 {
					edges[i] = append(edges[i], j)
				}
			}
		}
		var oracle func(int, int) int
		oracle = func(i, used int) int {
			if i == len(edges) {
				return 0
			}
			best := oracle(i+1, used)
			for _, dest := range edges[i] {
				if used&(1<<dest) == 0 {
					best = max(best, 1+oracle(i+1, used|(1<<dest)))
				}
			}
			return best
		}
		if got, want := maximum(edges, 3), oracle(0, 0); got != want {
			t.Fatalf("%d: got %d want %d", bits, got, want)
		}
	}
}

func TestRejectIncompleteOrStaleEvidence(t *testing.T) {
	c := fixture{head: snapshot{"wall.py": []byte("first\nlabel\nlast\n")}}
	report := func() *review.Report {
		rep := &review.Report{Base: "base", Commit: "head", Depth: "standard", Phase: "done",
			Counts:   review.Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1, Leads: 1, Confirmed: 1},
			Findings: []review.Finding{finding("a", "claim", 2)}}
		rep.Changes = append(rep.Changes, struct {
			File  string   `json:"file"`
			Lines [][2]int `json:"lines"`
		}{"wall.py", [][2]int{{2, 2}}})
		return rep
	}
	check := func(r *review.Report) error { return completedReport(c, r, "base", "head", "standard") }
	if err := check(report()); err != nil {
		t.Fatal(err)
	}
	if check(nil) == nil {
		t.Fatal("missing report passed")
	}
	for name, mutate := range map[string]func(*review.Report){
		"wrong base":          func(r *review.Report) { r.Base = "other" },
		"wrong head":          func(r *review.Report) { r.Commit = "other" },
		"wrong depth":         func(r *review.Report) { r.Depth = "deep" },
		"partial":             func(r *review.Report) { r.Phase = "partial" },
		"no shards":           func(r *review.Report) { r.Counts.Shards = 0 },
		"missing coverage":    func(r *review.Report) { r.Counts.Mapped = 0 },
		"missing cross check": func(r *review.Report) { r.Counts.Hunted = 0 },
		"open":                func(r *review.Report) { r.Counts.Open = 1 },
		"missing findings":    func(r *review.Report) { r.Findings = nil },
		"no confirmation":     func(r *review.Report) { r.Findings[0].Confirms = 0 },
		"out of bounds":       func(r *review.Report) { r.Findings[0].Anchor.Line = 999 },
		"wrong quote":         func(r *review.Report) { r.Findings[0].Anchor.Quote = "other" },
		"missing diff":        func(r *review.Report) { r.Changes = nil },
		"invalid count":       func(r *review.Report) { r.Counts.Confirmed = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			r := report()
			mutate(r)
			if check(r) == nil {
				t.Fatal("malformed evidence accepted")
			}
		})
	}
}

// This calibrates the matcher against its own manifests. These are synthetic
// score-unit tests only, independent of application and model performance.
func TestMatcherCalibrationOnEveryLabel(t *testing.T) {
	cases, err := loadCorpus("../../benchmarks/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	labels := 0
	for _, c := range cases {
		silent, _ := evaluate(c, &review.Report{})
		if silent.FalseNegatives != len(c.Expected) || silent.TruePositives != 0 || silent.FalsePositives != 0 {
			t.Errorf("%s: silence mis-scored", c.ID)
		}
		var oracle, generic review.Report
		for _, e := range c.Expected {
			labels++
			f := finding(e.Category, e.Description, e.Start)
			f.Anchor.File = e.Path
			f.Anchor.Quote = e.Description
			oracle.Findings = append(oracle.Findings, f)
			f.Claim = "This change should have a test."
			generic.Findings = append(generic.Findings, f)
		}
		if got, _ := evaluate(c, &oracle); got.TruePositives != len(c.Expected) || got.FalseNegatives+got.FalsePositives != 0 {
			t.Errorf("%s: label description rejected, %+v", c.ID, got)
		}
		if got, _ := evaluate(c, &generic); got.TruePositives != 0 || got.FalsePositives != len(c.Expected) {
			t.Errorf("%s: weak claim credited, %+v", c.ID, got)
		}
	}
	if labels < 13 {
		t.Fatal("incomplete calibration corpus")
	}
}
