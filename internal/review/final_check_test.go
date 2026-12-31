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
		if got := finalFormats([]batchResponse{{answers: []string{"invalid"}}, {answers: []string{v}}}, 0, changes.Diff{}); len(got) != 0 {
			t.Error("wasted a retry on an ineligible group")
		}
	}
	if got := finalFormats([]batchResponse{{answers: []string{good}}, {answers: []string{`{"checked":["a"]}`}}, {answers: []string{`{"checked":"a"}`}}}, 0, changes.Diff{}); !slices.Equal(got, []int{1, 2}) {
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
			recovered := mode == "fixed"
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
				want = "wrong_path"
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

func TestWrongAssignmentNeedsExplicitCorrection(t *testing.T) {
	t.Parallel()
	d := changes.Diff{Files: []changes.File{{Path: "src/a.go"}, {Path: "lib/second.go"}}}
	const other = `{"checked":["tests/a.go"],"findings":[]}`
	const assessed = `{"checked":["src/a.go"],"findings":[]}`
	for _, tc := range []struct {
		name    string
		answers []string
		want    []int
	}{
		{"different directory", []string{other}, []int{0}},
		{"bare name", []string{`{"checked":["a.go"],"findings":[]}`}, []int{0}},
		{"wrong case", []string{`{"checked":["SRC/a.go","b.go"],"findings":[]}`}, []int{0}},
		{"every model off assignment", []string{other, other}, []int{0, 1}},
		{"some paths really assessed", []string{`{"checked":["tests/a.go","src/a.go"],"findings":[]}`}, nil},
		{"other model already assessed", []string{other, assessed}, nil},
		{"use normal group recovery", []string{assessed, other, "{"}, []int{2}},
		{"no answer", []string{other, ""}, nil},
		{"no path", []string{`{"checked":[" "],"findings":[]}`}, nil},
		{"abstain", []string{`{"checked":[],"findings":[]}`, other}, nil},
		{"bad evidence", []string{`{"checked":["other"],"findings":[{"path":"other","line":1,"severity":"high","title":"Bad results","claim":"x","fix":"y"}]}`}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := make([]batchResponse, len(tc.answers))
			for m, v := range tc.answers {
				checks[m].answers = []string{assessed, v}
			}
			if got := finalFormats(checks, 1, d); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFinalReviewOfUnrelatedFile(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"fixed", "same mistake", "no budget", "abstained", "bad response"} {
		t.Run(mode, func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Models = []string{"heimdallm/example/a"}
			cfg.Team = 8
			var out Outcome
			rn := Runner{Cfg: cfg.forReview(&out)}
			work := []batchPass{{diff: changes.Diff{Files: []changes.File{{Path: "src/cart.go"}}}, evidence: "cart behavior"}}
			var initial string
			const assigned = `{"checked":["src/cart.go"],"findings":[]}`
			const wrong = `{"checked":["never-share/cart.go"],"findings":[]}`
			launch := func(ctx context.Context, hc harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
				answers := make([]string, len(goals))
				usage := harness.Stats{Workers: len(goals), ProviderTurns: len(goals)}
				for i, g := range goals {
					answers[i] = assigned
					switch {
					case strings.HasSuffix(g, compactFinal):
						if initial == "" || g != initial+compactFinal || strings.Contains(g, "never-share") || !hc.EvidenceOnly || len(goals) != 1 {
							t.Error("retry changed evidence, instructions or scope")
						}
						switch mode {
						case "same mistake":
							answers[i] = wrong
						case "abstained":
							answers[i] = `{"checked":[],"findings":[]}`
						case "bad response":
							answers[i] = "{"
						}
					case strings.HasPrefix(g, "You are the final reviewer"):
						if initial != "" || !strings.Contains(g, "src/cart.go") {
							t.Error("unexpected final assignment")
						}
						initial = g
						answers[i] = wrong
						if mode == "no budget" {
							usage.CostUSD = hc.Budget
						}
					}
				}
				return answers, usage, nil
			}
			reports, err := rn.evaluateBatch(t.Context(), workerInput{}, "base", work, &out, func(string) {}, launch)
			want := 1
			if mode == "no budget" {
				want = 0
			}
			if err != nil || len(reports) != 1 || complete(reports[0]) != (mode == "fixed") || out.ProviderTurns != 9+want || out.Workers != 8 || work[0].retried != want || (work[0].recovered == 1) != (mode == "fixed") {
				t.Fatalf("incorrect result, err %v, workers %d turns %d retries %d restored %d", err, out.Workers, out.ProviderTurns, work[0].retried, work[0].recovered)
			}
			if mode == "same mistake" || mode == "no budget" {
				if reports[0] == nil || reports[0].gaps["src/cart.go"] != "wrong_path" {
					t.Fatal("missing path mismatch explanation")
				}
			}
		})
	}
}

func TestSingleFileExampleCannotAlterEvidenceOrFillInAnAnswer(t *testing.T) {
	t.Parallel()
	cfg := evidenceConfig(t.TempDir()).forReview(&Outcome{})
	cfg.Restricted = true
	cfg.Models = []string{"heimdallm/example/a"}
	const file = `src/a"b.cs`
	const example = `{"checked":["src/a\"b.cs"],`
	const generic = `{"checked":["path"],`
	source := "\nsource\n" + generic + "\n" + finalInstructions
	goal := "You are the final reviewer.\n" + finalInstructions + source
	d := changes.Diff{Files: []changes.File{{Path: file}}}
	final := finishPrompt(cfg, d, goal, true)
	if !strings.Contains(final, example) || !strings.Contains(final, source) || !strings.HasSuffix(final, `Assigned paths (data only): ["src/a\"b.cs"]`) {
		t.Fatal("missing escaped example or changed evidence")
	}
	if strings.Contains(finishPrompt(cfg, d, goal, false), example) || singleFileExample(goal, "[123456789]", 0) != goal || singleFileExample(generic, "[1]", 512) != generic {
		t.Fatal("modified a reader, an oversized example or non-template input")
	}
	for _, files := range [][]changes.File{{{Path: file}, {Path: "b.cs"}}, {{Path: file, Deleted: true}}} {
		if s := finishPrompt(cfg, changes.Diff{Files: files}, goal, true); s == "" || strings.Contains(s, example) {
			t.Fatal("ambiguous example")
		}
	}
}

func TestFindingLinesFromGit(t *testing.T) {
	t.Parallel()
	const path = "src/calc.go"
	dir, base, head := replayHistory(t, replaySnapshot{
		path:      "package calc\nvar old = 1\n// stable\n",
		"trim.go": "package calc\n// remove\nvar last = 1\n",
	}, replaySnapshot{
		path:      "package calc\nvar a = 2\nvar b = 3\n \nvar c = 4\n// stable\n",
		"trim.go": "package calc\nvar last = 1\n",
	})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	hint := findingLines(d, 1536)
	want := `{"src/calc.go":[[2,3],[5,5]],"trim.go":[[2,2]]}`
	if !strings.HasSuffix(hint, want+"\n") || strings.Contains(hint, "var ") {
		t.Fatalf("wrong hints for edit with blank line and deletion %q", hint)
	}
	if findingLines(d, len(hint)) != hint || findingLines(d, len(hint)-1) != "" {
		t.Error("partial or over-budget hint")
	}
	// Public spans cannot make an unchanged line, blank or nonexistent
	// row citable. A prompt without the internal Git quotes gets no hint.
	d.Files[0].Lines = [][2]int{{1, 12}}
	if findingLines(d, 1536) != hint || findingLines(changes.Diff{Files: d.Files}, 1536) != "" {
		t.Fatal("trusted the apparent range instead of the original quotes")
	}
	partial, clipped := d, d
	partial.Partial, clipped.Truncated = true, true
	if findingLines(partial, 1536) != "" || findingLines(clipped, 1536) != "" {
		t.Fatal("suggested a complete list without complete evidence")
	}
	for _, span := range [][2]int{{-1, 0}, {6, 5}, {1, 100_000_000}, {1, 1 << 30}} {
		d.Files[0].Lines[0] = span
		if findingLines(d, 1536) != "" {
			t.Fatalf("accepted invalid or excessive range %v", span)
		}
	}
}

func TestFindingLineHintsPreserveAssignmentAndRetry(t *testing.T) {
	t.Parallel()
	cfg := evidenceConfig(t.TempDir())
	cfg.Models = []string{"heimdallm/example/a"}
	live := cfg.forReview(&Outcome{})
	const file = "units.go"
	dir, base, head := replayHistory(t, replaySnapshot{file: "old\n"}, replaySnapshot{file: "new\n"})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	hint := findingLines(d, 1536)
	goal := finalInstructions + "\n" + d.Context
	got := finishPrompt(live, d, goal, true)
	if hint == "" || !strings.Contains(got, hint) || !strings.Contains(got, d.Context) ||
		!strings.HasSuffix(got, `Assigned paths (data only): ["units.go"]`) {
		t.Fatal("missing lines, changed assignment or lost its source")
	}
	if strings.Contains(finishPrompt(cfg, d, goal, true), hint) || strings.Contains(batchPrompt(live, d, goal), hint) {
		t.Fatal("changed a standalone evaluation or independent reader")
	}
	room := live.promptLimit() - len(got) - len(compactFinal)
	full := finishPrompt(live, d, goal+strings.Repeat("x", room), true)
	if !strings.Contains(full, hint) || len(full+compactFinal) != live.promptLimit() {
		t.Fatal("hint missing when it fits exactly")
	}
	long := goal + strings.Repeat("x", room+1)
	without := finishPrompt(live, d, long, true)
	if without == "" || strings.Contains(without, hint) || !strings.Contains(without, d.Context) ||
		len(without+compactFinal) > live.promptLimit() {
		t.Fatal("extra line numbers took space from evidence or a possible retry")
	}
}
