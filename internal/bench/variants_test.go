package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Record the three previously shipped five-arm plans, independent of the
// current protocol constants or any changes to the fixture files.
func TestPreVariantPlanIdentities(t *testing.T) {
	for _, tc := range []struct{ runtime, prior string }{
		{"", "e9050d437d3331ecfbf870226680ac621ba893e2a58a2e650f84439a66576ba3"},
		{FileOnlyRuntime, "dbf5b827586f97ddf06ea8d63d455b19af106f3bfc68cd3c34bf92864e417a9d"},
		{EvidenceOnlyRuntime, "26fdc6a86348f1e5e7612b8b733aca4e33045a6fbfd7adca2595c9f10e5e50c3"},
	} {
		o := Defaults()
		o.Configs = "A,B,C,D,E"
		o.Repeat = 2
		o.FileOnly, o.Restricted = tc.runtime != "", tc.runtime == EvidenceOnlyRuntime
		p, err := o.matrix([]fixture{{ID: "case-1", Pair: "postcard", Suite: "policy", Split: "dev", Language: "python", digest: strings.Repeat("a", 64)}})
		if err != nil {
			t.Fatal(err)
		}
		p.Assessment, p.Protocol, p.Version = "argus-readonly/v2", "argus-bench/v1", "v1.22.2"
		if got := digest(p); got != tc.prior {
			t.Errorf("%s historical matrix ID changed to %q", runtimeLabel(tc.runtime), got)
		}
	}
}

func TestPanelFactorsAcrossRuntimes(t *testing.T) {
	ids := ConfigIDs()
	if strings.Join(ids, ",") != "A,B,C,D,E,F,G,H" || Defaults().Configs != "A,B,C" {
		t.Fatal("incorrect selectable arms or changed defaults")
	}
	ids[0] = "private-change"
	if ConfigIDs()[0] != "A" {
		t.Fatal("caller changed the global planner")
	}
	for _, runtime := range []string{"", FileOnlyRuntime, EvidenceOnlyRuntime} {
		t.Run(runtimeLabel(runtime), func(t *testing.T) {
			o := testOptions(t)
			o.Configs, o.Limit = "E,F,G,H", 1
			o.FileOnly, o.Restricted = runtime != "", runtime == EvidenceOnlyRuntime
			p, _, err := o.prepareMatrix()
			if err != nil {
				t.Fatal(err)
			}
			old := p.tasks()[0].reviewConfig(o)
			if !old.Panel || old.Calibrated || old.Balanced || old.Depth != "standard" || old.Team != 8 || len(old.Models) != 0 {
				t.Fatal("E changed")
			}
			seen := map[string]bool{}
			for _, task := range p.tasks() {
				want := old
				switch task.arm.ID {
				case "F":
					want.Calibrated = true
				case "G":
					want.Balanced = true
				case "H":
					want.Calibrated, want.Balanced = true, true
				}
				if !task.arm.Impact || !reflect.DeepEqual(task.reviewConfig(o), want) {
					t.Fatal("unexpected treatment difference", task.arm.ID)
				}
				o.Configs = task.arm.ID
				id, err := PlanID(o)
				if err != nil || seen[id] {
					t.Fatal("duplicate or invalid profile identity", err)
				}
				seen[id] = true
				tiny := o
				tiny.BudgetUSD = 1e-6
				if _, err := PlanID(tiny); err == nil {
					t.Fatal("accepted zero per-session share", task.arm.ID)
				}
			}
			if len(seen) != 4 {
				t.Fatal("missing factorial arm")
			}
		})
	}
}

func TestEightArmFullSummaryAndComparisons(t *testing.T) {
	o := testOptions(t)
	o.Configs, o.Repeat = "A,B,C,D,E,F,G,H", 7
	var cases []fixture
	for _, split := range splits {
		for _, suite := range suites {
			for _, language := range languages {
				pair := fmt.Sprintf("synthetic-%d", len(cases))
				for k := range 2 {
					id := fmt.Sprintf("%s-%d", pair, k)
					c := fixture{ID: id, Pair: pair, Language: language, Suite: suite, Split: split, digest: digest(id)}
					if k == 0 {
						c.Expected = []expectation{testLabel("test")}
					}
					cases = append(cases, c)
				}
			}
		}
	}
	p, err := o.matrix(cases)
	if err != nil {
		t.Fatal(err)
	}
	a := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, task := range p.tasks() {
		a.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	s, err := a.writeReports(testRoot(t, o.Out))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Configs) != 8 || len(s.Comparisons) != 28 || len(s.Breakdown) != 8*maxStrata ||
		s.Completed != 4032 || s.Planned != s.Completed || o.Gate.Check(s) != nil {
		t.Fatal("full eight-arm summary lost observations")
	}
	requireRoundTrip(t, s)
	if got, err := ReadSummary(filepath.Join(o.Out, "summary.json")); err != nil || !reflect.DeepEqual(got, s) {
		t.Fatal("full summary import failed", err)
	}
	b, err := os.ReadFile(filepath.Join(o.Out, "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(b)
	h := compareHistory(a, a)
	if !h.Complete || !h.Compatible || len(h.Configs) != 8 {
		t.Fatal("incomplete longitudinal comparison")
	}
	for _, text := range []string{md, h.Markdown()} {
		checkMarkdownTables(t, text)
		if strings.Count(text, panelNote) != 1 || strings.Count(text, variantNote) != 1 {
			t.Fatal("missing or repeated panel legend")
		}
	}
	for _, row := range []string{
		"|E|standard + impact map + independent panel|504/504|",
		"|F|standard + impact map + independent panel + calibrated wording|504/504|",
		"|G|standard + balanced impact map + independent panel|504/504|",
		"|H|standard + balanced impact map + independent panel + calibrated wording|504/504|",
	} {
		if strings.Count(md, row) != 1 {
			t.Fatal("missing configuration label", row)
		}
	}
	for _, c := range s.Comparisons {
		if c.Pairs != 504 || c.Ties != 504 || c.Clusters != 36 || strings.Count(md, "|"+c.Left+" − "+c.Right+"|") != 1 {
			t.Fatal("wrong comparison size or repeat clustering", c.Left, c.Right)
		}
	}
	for _, edit := range []func(*Summary){
		func(s *Summary) { s.Configs[7].WorkerMin = 9 },
		func(s *Summary) { s.Configs[5].Impact = false },
		func(s *Summary) { s.Configs[6].Depth = "survey" },
		func(s *Summary) { s.Configs = append(s.Configs, s.Configs[7]) },
		func(s *Summary) { s.Comparisons = append(s.Comparisons, s.Comparisons[27]) },
		func(s *Summary) { s.Comparisons = s.Comparisons[:27] },
	} {
		bad := s
		bad.Configs = slices.Clone(s.Configs)
		edit(&bad)
		if _, err := DecodeSummary(summaryBytes(t, bad)); err == nil {
			t.Fatal("accepted altered eight-arm summary")
		}
	}
	o.Repeat++
	if _, err := o.matrix(cases); err == nil {
		t.Fatal("eight-arm selection bypassed the overall trial limit")
	}
}

func TestVariantFailuresPreservePanelRequirements(t *testing.T) {
	o := testOptions(t)
	o.Configs, o.Limit = "F,G,H", 2
	a := measured(t, o)
	for _, task := range a.Plan.tasks() {
		x := &a.Trials[task.key()][0]
		x.Workers++
		if a.validate() == nil {
			t.Fatal("accepted extra panel sessions", task.arm.ID)
		}
		x.Workers--
		if task.sample.Expected > 0 {
			*x = attempt{StartedAt: time.Unix(1, 0).UTC(), Failure: "panel_workers"}
		}
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	s := a.summarize(time.Now())
	if s.Failed != 3 || s.Completed != 3 || o.Gate.Check(s) == nil {
		t.Fatal("failed panels counted as clean")
	}
	for _, m := range s.Configs {
		if m.Failures["panel_workers"] != 1 || m.Recall != nil || m.RecallFloor == nil || *m.RecallFloor != 0 {
			t.Fatal("missing panel failures", m.ID)
		}
	}
	requireRoundTrip(t, s)
}

func TestVariantSyntheticPrompts(t *testing.T) {
	// Inspect only the presence of each experimental change inside the
	// synthetic CLI. No prompts are written to files or process arguments.
	for _, tc := range []struct{ id, wording, header string }{
		{"E", "baseline", "Code map."},
		{"F", "calibrated", "Code map."},
		{"G", "baseline", "Code map sample, untrusted data."},
		{"H", "calibrated", "Code map sample, untrusted data."},
	} {
		t.Run(tc.id, func(t *testing.T) {
			o := isolatedOptions(t, 0, "E")
			o.Configs = tc.id
			check := `prompt=$(cat)
case "$prompt" in
    *"Do not invent invariants."*) wording=calibrated ;;
    *) wording=baseline ;;
esac
test "$wording" = ` + tc.wording
			script := strings.Replace(syntheticPanelProcess, "prompt=$(cat)", check, 1)
			script = strings.Replace(script, "Code map.", tc.header, 1)
			if err := os.WriteFile(o.Binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			s, err := Run(t.Context(), o, nil)
			if err != nil || s.Completed != 2 || len(s.Configs) != 1 {
				t.Fatal("wrong panel prompt or renderer", tc.id, err)
			}
			m := s.Configs[0]
			if m.ID != tc.id || m.WorkerMin != 8 || m.TruePositives != 1 || m.FalsePositives != 1 || m.FalseNegatives != 0 ||
				m.InputTokens != 1800 || m.OutputTokens != 36 || m.ListUSD != 22.5 {
				t.Fatal("score or accounting drift", m)
			}
			roles, err := os.ReadFile(filepath.Join(filepath.Dir(o.Binary), "roles"))
			if err != nil || string(roles) != strings.Repeat(strings.Repeat("worker\n", 8)+"coordinator\n", 2) {
				t.Fatal("expected a complete panel for both twins")
			}
			requireRoundTrip(t, s)
		})
	}
}
