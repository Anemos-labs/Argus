package review

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestCutoffInOneRoundKeepsOtherReadersAndChargesAllTurns(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"first", "second", "both", "verification", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			var out Outcome
			cfg := Config{Depth: "deep", Team: 16, Budget: 4, FileOnly: true, Models: []string{"heimdallm/example/a"}}.forReview(&out)
			rn := Runner{Cfg: cfg}
			var work []batchPass
			for _, file := range []string{"cart.go", "tax.go"} {
				work = append(work, batchPass{diff: changes.Diff{Files: []changes.File{{Path: file}}}, evidence: file})
			}
			calls := 0
			launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
				calls++
				n := len(goals)
				usage := harness.Stats{CostUSD: .125, ProviderTurns: n, Workers: n}
				if calls <= 2 && mode == "both" || calls == 1 && (mode == "first" || mode == "mismatch") || calls == 2 && mode == "second" || calls == 3 && mode == "verification" {
					usage.Cutoffs, usage.Workers, usage.Error = n, 0, true
					if mode == "mismatch" {
						usage.Cutoffs--
					}
					return nil, usage, harness.ErrBatchCutoff
				}
				answers := make([]string, n)
				for i, g := range goals {
					if strings.HasSuffix(g, compactFinal) != (calls == 4) {
						t.Error("wrong recovery prompt")
					}
					if strings.Contains(g, "cart.go") {
						answers[i] = `{"checked":["cart.go"],"findings":[]}`
					} else {
						answers[i] = `{"checked":["tax.go"],"findings":[]}`
					}
				}
				return answers, usage, nil
			}
			reports, err := rn.evaluateBatch(t.Context(), workerInput{}, "base", work, &out, func(string) {}, launch)
			if mode == "mismatch" {
				if err == nil || calls != 1 || out.Workers != 0 || out.CostUSD != .125 {
					t.Fatal("continued on missing billing evidence")
				}
				return
			}
			if err != nil || len(reports) != 2 || out.CostUSD != float64(calls)/8 || out.Teams[0].Requested != 16 {
				t.Fatal("incorrect accounting or incomplete batch", err)
			}
			wantWorkers, wantTurns := 8, 18
			switch mode {
			case "both":
				wantWorkers, wantTurns = 0, 16
			case "verification":
				wantWorkers, wantTurns = 16, 20
			}
			if out.Workers != wantWorkers || out.ProviderTurns != wantTurns || out.Teams[0].Responded != wantWorkers {
				t.Fatal("cutoff counted as a vote or lost usage")
			}
			for i, rep := range reports {
				if complete(rep) != (mode != "both") || work[i].counts.Valid != wantWorkers/2 || work[i].counts.Missing != 8-wantWorkers/2 ||
					(work[i].recovered == 1) != (mode == "verification") {
					t.Fatalf("invalid report or votes %+v", work[i].counts)
				}
			}
		})
	}
}

func TestReaderPlanPreservesEveryRosterAndPass(t *testing.T) {
	t.Parallel()
	for models := 1; models <= 8; models++ {
		for _, team := range []int{8, 13, 16, 23, 32, 128} {
			for passes := 1; passes <= 12; passes++ {
				cfg := Config{FileOnly: true, Depth: "deep", Team: team, Models: make([]string, models)}.forReview(&Outcome{})
				work := make([]batchPass, passes)
				n := assignmentsForBatch(cfg, passes)
				allocateBatch(work, n, models)
				plan := cfg.readerPlan(work, n, 1)
				if (len(plan) == 2) != (n >= 6*passes) || len(cfg.readerPlan(work, n, 0.000001)) != 1 {
					t.Fatal("rounds don't respect reader and budget limits")
				}
				seen := map[string]bool{}
				for round, groups := range plan {
					for m, list := range groups {
						for _, a := range list {
							if seen[a.id] || a.slot%len(plan) != round || a.slot >= work[a.pass].team {
								t.Fatalf("misplaced reader %v", a)
							}
							seen[a.id] = true
							offset := 0
							for _, prev := range work[:a.pass] {
								offset += prev.quotas[m]
							}
							slot := a.slot
							for _, quota := range work[a.pass].quotas[:m] {
								slot -= quota
							}
							if slot < 0 || slot >= work[a.pass].quotas[m] || a.id != fmt.Sprintf("m%d/w%d", m+1, offset+slot) {
								t.Fatalf("lost model or reader assignment %v", a)
							}
						}
					}
				}
				if len(seen) != n {
					t.Fatal("lost or duplicated readers")
				}
				cfg.Depth = "standard"
				if len(cfg.readerPlan(work, n, 1)) != 1 {
					t.Fatal("unexpected second round in a standard review")
				}
			}
		}
	}
}

func TestIndependentRecheckOnlySeesVerifiedLocations(t *testing.T) {
	t.Parallel()
	_, diff, _ := evidenceHistory(t)
	f := observation{Path: "quota.py", Line: 2, Title: "privateTitle", Claim: "privateClaim", Fix: "privateFix", Severity: "medium", Category: "correctness"}
	one := testNominations(t, f)
	clean := testNominations(t)
	retract, wrong := f, f
	retract.Claim += ". No bug here."
	wrong.Line = 1
	for _, mode := range []string{"valid", "abstain", "cancel", "policy"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := Outcome{}
			cfg := Config{Depth: "deep", Team: 8, Budget: 4, FileOnly: true, Models: []string{"heimdallm/example/a", "heimdallm/example/b"}}.forReview(&out)
			work := []batchPass{{diff: diff, evidence: "screened text"}}
			allocateBatch(work, 8, 2)
			first := []string{one, one, testNominations(t, f, wrong), testNominations(t, retract)}
			if mode == "abstain" {
				first[0], first[1] = `{"checked":[],"findings":[]}`, "malformed"
			}
			var calls atomic.Int32
			var stages int
			rn := Runner{Cfg: cfg, Stage: func(s string) {
				if s != "review" {
					t.Errorf("unexpected stage %q", s)
				}
				stages++
			}, PolicyCurrent: func() bool { return mode != "policy" }}
			launch := func(_ context.Context, h harness.Config, _, _, _, _, model string, goals []string) ([]string, harness.Stats, error) {
				calls.Add(1)
				if len(goals) != 2 || !h.EvidenceOnly || h.Team != 2 || h.Slots != 2 {
					t.Error("reader allocation changed")
				}
				m := slices.Index(cfg.Models, model)
				answers := make([]string, 2)
				for i, g := range goals {
					j := 2*m + i
					slot := 2*j + stages - 1
					if !strings.HasPrefix(g, fmt.Sprintf("Independent review %d.", slot+1)) || !strings.Contains(g, "screened text") || !strings.Contains(g, investigationFocus[slot]) || strings.Contains(g, "privateClaim") || strings.Contains(g, "privateTitle") || strings.Contains(g, "privateFix") || strings.Contains(g, "malformed") {
						t.Error("lost independent focus or forwarded model text")
					}
					want := mode == "valid" && stages == 2
					if strings.Contains(g, "Give special attention") != want || want && !strings.HasSuffix(g, `[{"path":"quota.py","line":2}]`+"\n") {
						t.Error("repeated, absent or unsupported coordinate")
					}
					answers[i] = clean
					if stages == 1 {
						answers[i] = first[j]
					}
				}
				if mode == "cancel" {
					cancel()
				}
				return answers, harness.Stats{Workers: 2, ProviderTurns: 2, CostUSD: .125}, nil
			}
			err := rn.runReaders(ctx, cfg, workerInput{}, work, 8, &out, func(string) {}, launch)
			stop := mode == "policy" || mode == "cancel"
			want := 8
			if stop {
				want = 4
			}
			if (err != nil) != stop || calls.Load() != int32(want/2) || out.Workers != want || out.ProviderTurns != want || out.CostUSD != float64(want)/16 {
				t.Fatalf("unexpected result: %v %d %d", err, out.Workers, calls.Load())
			}
			if stop {
				return
			}
			valid, _, counts, ok := qualifiedBatch(cfg, work[0])
			if !ok || len(work[0].workers) != 8 || counts.Unanchored != 1 || len(valid) != counts.Valid || work[0].workers["m1/w0"] != first[0] || work[0].workers["m1/w1"] != clean {
				t.Fatalf("lost reader evidence: %+v", counts)
			}
			for _, team := range out.Teams {
				if team.Requested != 4 || team.Responded != 4 {
					t.Error("incorrect requested or returned assignments")
				}
			}
		})
	}
}
