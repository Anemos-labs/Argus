package review

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestRetryOnlyInvalidFinalAnswers(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"fixed", "invalid", "transport", "abstain", "policy", "budget", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a", "heimdallm/example/b"}
			cfg.Team = 16
			var out Outcome
			var readers, checks, retries, policy atomic.Int32
			rn := Runner{Cfg: cfg.forReview(&out)}
			rn.PolicyCurrent = func() bool { return policy.Add(1) < 2 || mode != "policy" }
			work := []batchPass{
				{diff: changes.Diff{Files: []changes.File{{Path: "a.go"}}}, evidence: "file A"},
				{diff: changes.Diff{Files: []changes.File{{Path: "b.go"}}}, evidence: "file B"},
			}
			launch := func(ctx context.Context, hc harness.Config, _, _, _, _, model string, goals []string) ([]string, harness.Stats, error) {
				answers := make([]string, len(goals))
				cost := .125
				for i, g := range goals {
					path := "a.go"
					if strings.Contains(g, "file B") {
						path = "b.go"
					}
					answers[i] = fmt.Sprintf(`{"checked":[%q],"findings":[]}`, path)
					switch {
					case strings.HasSuffix(g, compactFinal):
						if model != cfg.Models[1] || path != "b.go" || hc.Team != 1 || hc.Slots != 1 || hc.Budget != 3.5 || !hc.EvidenceOnly || strings.Contains(g, "privateBadAnswer") || !strings.Contains(g, evidenceRule) {
							t.Error("wrong retry scope or budget")
						}
						retries.Add(1)
						if mode == "invalid" {
							answers[i] = "broken again"
						}
						if mode == "transport" {
							return nil, harness.Stats{CostUSD: .125, ProviderTurns: 1}, errors.New("unavailable")
						}
					case strings.HasPrefix(g, "You are the final reviewer"):
						checks.Add(1)
						if mode == "budget" {
							cost = hc.Budget
						}
						if model == cfg.Models[1] && path == "b.go" {
							answers[i] = `{"privateBadAnswer":`
							if mode == "abstain" {
								answers[i] = `{"checked":[],"findings":[]}`
							}
						}
					default:
						readers.Add(1)
					}
				}
				return answers, harness.Stats{CostUSD: cost, Workers: len(goals), ProviderTurns: len(goals)}, nil
			}
			ctx := t.Context()
			if mode == "deadline" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Second)
				defer cancel()
			}
			reports, err := rn.evaluateBatch(ctx, workerInput{}, "fork", work, &out, func(string) {}, launch)
			want := 0
			if mode == "fixed" || mode == "invalid" || mode == "transport" {
				want = 1
			}
			if (err != nil) != (mode == "transport") || len(reports) != 2 || !complete(reports[0]) || complete(reports[1]) != (mode == "fixed") {
				t.Fatalf("sibling outcome lost or failed answer accepted, err %v", err)
			}
			if readers.Load() != 16 || checks.Load() != 4 || int(retries.Load()) != want || out.Workers != 16 || out.ProviderTurns != 20+want || out.Teams[1].Responded != 8 || work[0].retried != 0 || work[1].retried != want || (work[1].recovered == 1) != (mode == "fixed") {
				t.Fatalf("incorrect accounting, readers %d checks %d retries %d turns %d", readers.Load(), checks.Load(), retries.Load(), out.ProviderTurns)
			}
			if mode != "budget" && out.CostUSD != .5+float64(want)/8 {
				t.Error("lost cost", out.CostUSD)
			}
		})
	}
}

func TestFinalCutoffPreservesOtherModelsAndChargesBothAttempts(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"recover", "twice", "error", "mismatched usage", "over budget", "reader", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a", "heimdallm/example/b"}
			cfg.Team = 8
			cfg.Budget = 4
			var out Outcome
			rn := Runner{Cfg: cfg.forReview(&out)}
			work := []batchPass{{diff: changes.Diff{Files: []changes.File{{Path: "a.go"}}}, evidence: "one edit"}}
			var readers, checks, retries atomic.Int32
			launch := func(_ context.Context, hc harness.Config, _, _, _, _, model string, goals []string) ([]string, harness.Stats, error) {
				final := strings.HasPrefix(goals[0], "You are the final reviewer")
				retry := strings.HasSuffix(goals[0], compactFinal)
				if retry {
					retries.Add(1)
					if len(goals) != 1 || !final || model != cfg.Models[1] || hc.Budget != 3.5 || !strings.Contains(goals[0], "one edit") {
						t.Error("lost original scope")
					}
				} else if final {
					checks.Add(1)
				} else {
					readers.Add(int32(len(goals)))
				}
				if model == cfg.Models[1] && (final && (!retry || mode == "twice") || !final && mode == "reader") {
					s := harness.Stats{Error: true, CostUSD: .125, ProviderTurns: 1, Cutoffs: 1, OutputTokens: 100}
					switch mode {
					case "error":
						return nil, s, errors.New("provider error")
					case "mismatched usage":
						s.ProviderTurns = 2
					case "over budget":
						s.CostUSD = hc.Budget + 1
					}
					return nil, s, harness.ErrBatchCutoff
				}
				answers := make([]string, len(goals))
				for j := range answers {
					answers[j] = `{"checked":["a.go"],"findings":[]}`
				}
				return answers, harness.Stats{Workers: len(goals), CostUSD: .125, ProviderTurns: len(goals)}, nil
			}
			ctx := t.Context()
			if mode == "deadline" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Second)
				defer cancel()
			}
			reports, err := rn.evaluateBatch(ctx, workerInput{}, "base", work, &out, func(string) {}, launch)
			want := int32(0)
			if mode == "recover" || mode == "twice" {
				want = 1
			}
			if retries.Load() != want || readers.Load() != 8 || (err == nil) != (mode == "recover" || mode == "deadline") ||
				(len(reports) == 1 && complete(reports[0])) != (mode == "recover") {
				t.Fatalf("retry count %d, readers %d, err %v", retries.Load(), readers.Load(), err)
			}
			if want > 0 && (checks.Load() != 2 || out.CostUSD != .625 || out.ProviderTurns != 11 || out.Workers != 8 || work[0].retried != 1 ||
				(work[0].recovered == 1) != (mode == "recover") || out.Cutoffs != 1+int(work[0].retried-work[0].recovered)) {
				t.Fatal("wrong usage or voter count")
			}
		})
	}
}

func TestFinalFormatRetryExcludesAbstentionsAndInvalidEvidence(t *testing.T) {
	const good = `{"checked":["a"],"findings":[]}`
	for _, v := range []string{"", " ", `{"checked":[],"findings":[]}`, `{"checked":["a"],"findings":[{"line":0}]}`, strings.Repeat("x", 65537)} {
		if got := finalFormats([]batchResponse{{answers: []string{"invalid"}}, {answers: []string{v}}}, 0); len(got) != 0 {
			t.Error("wasted a retry on an ineligible group")
		}
	}
	if got := finalFormats([]batchResponse{{answers: []string{good}}, {answers: []string{`{"checked":["a"]}`}}, {answers: []string{`{"checked":"a"}`}}}, 0); !slices.Equal(got, []int{1, 2}) {
		t.Error("eligible slots", got)
	}
}

func TestFinalAnswerCoverage(t *testing.T) {
	t.Parallel()
	h, d, initial := evidenceHistory(t)
	for _, mode := range []string{"fixed", "invalid", "abstain", "wrong path", "transport", "no quorum"} {
		t.Run(mode, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a"}
			out := initial
			out.Head = h.head
			rn := Runner{Cfg: cfg.forReview(&out)}
			launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, tasks []string) ([]string, harness.Stats, error) {
				answers := make([]string, len(tasks))
				for i, goal := range tasks {
					answers[i] = `{"checked":["quota.py"],"findings":[]}`
					if mode == "no quorum" {
						answers[i] = "invalid"
					} else if strings.HasPrefix(goal, "You are the final reviewer") {
						if strings.HasSuffix(goal, compactFinal) {
							switch mode {
							case "transport":
								return nil, harness.Stats{}, errors.New("private provider error")
							case "invalid":
								answers[i] = "private response"
							case "wrong path":
								answers[i] = `{"checked":["other.py"],"findings":[]}`
							}
						} else if mode == "abstain" {
							answers[i] = `{"checked":[],"findings":[]}`
						} else {
							answers[i] = "private response"
						}
					}
				}
				return answers, harness.Stats{Workers: len(tasks)}, nil
			}
			rep, err := rn.parallelPasses(t.Context(), h.origin, h.fork, &out, []changes.Diff{d},
				ReviewCoverage{Paths: 1, Planned: 1}, &Report{Base: h.fork, Commit: h.head, Phase: "done"},
				map[string]int{"quota.py": 1}, false, func(string) {}, launch)
			c := out.Coverage
			if err != nil || rep == nil || c == nil || c.Ballots == nil || c.Missing != 0 || strings.Contains(fmt.Sprint(c), "private") {
				t.Fatal("invalid result", err)
			}
			retried := mode != "abstain" && mode != "no quorum"
			recovered := mode == "fixed" || mode == "wrong path"
			if (c.FinalRetries == 1) != retried || (c.FinalRecovered == 1) != recovered || (c.Stop != "") != (mode == "transport") {
				t.Fatal("wrong counts", c)
			}
			if mode == "fixed" {
				if !complete(rep) || c.Verified != 1 || c.FinalFailures != 0 || len(c.Omissions) > 0 || c.Ballots.Valid != 8 {
					t.Fatal("lost coverage after correction", c)
				}
				return
			}
			want := "final"
			if mode == "no quorum" {
				want = "panel"
			} else if mode == "wrong path" {
				want = "lead"
			}
			if complete(rep) || c.Verified != 0 || len(c.Omissions) != 1 || c.Omissions[0].Cause != want || (c.FinalFailures == 1) != (want == "final") ||
				strings.Contains(out.coverageNotice(), "final check") != (want == "final") {
				t.Fatal("incorrect gap", c)
			}
		})
	}
}

func TestInterruptedExplainsOnlyStartedAssignments(t *testing.T) {
	t.Parallel()
	work := []batchPass{
		{diff: changes.Diff{Files: []changes.File{{Path: "a.go"}, {Path: "b.go"}}}, finalCheck: finalCheck{shortfall: "final"}},
		{diff: changes.Diff{Files: []changes.File{{Path: "c.go"}}}, finalCheck: finalCheck{shortfall: "panel"}},
		{diff: changes.Diff{Files: []changes.File{{Path: "future.go"}}}},
	}
	for _, tc := range []struct {
		role          batchRole
		first, second string
	}{
		{searchRole, "search", "search"}, {readerRole, "review", "review"},
		{verificationRole, "final", "panel"}, {repairRole, "final", "panel"},
	} {
		c := ReviewCoverage{Verified: 1}
		c.interrupted(work[0:1], tc.role)
		c.causes["b.go"] = "earlier"
		c.interrupted(work[:2], tc.role)
		if c.Verified != 1 || len(c.causes) != 3 || c.causes["a.go"] != tc.first || c.causes["b.go"] != "earlier" || c.causes["c.go"] != tc.second {
			t.Error(tc.role, c.causes)
		}
	}
}
