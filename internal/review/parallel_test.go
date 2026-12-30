package review

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestFileLimitAcrossPrivateAndPublicReviews(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		lines      int
		manualOnly bool
	}{
		{"private automatic", 37, false},
		{"public manual", 37, true},
		{"multiple sections of one file", 2100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "docs/guide.md"
			dir, base, head := replayHistory(t, replaySnapshot{path: strings.Repeat("Earlier guidance.\n", 18)}, replaySnapshot{path: strings.Repeat("Updated guidance.\n", tc.lines)})
			d, err := changes.ReadReview(t.Context(), dir, base, head)
			if err != nil {
				t.Fatal(err)
			}
			passes, c := planPasses(d, batchPathBytes)
			if len(passes) == 0 || (len(passes) == 1) != (tc.lines == 37) {
				t.Fatal("wrong fixture size")
			}
			out := Outcome{Head: head, Base: base, Restricted: tc.manualOnly}
			cfg := Config{Team: 128, Models: []string{"heimdallm/example/a"}, FileOnly: true, Work: t.TempDir(), Depth: "deep", Budget: 4, Timeout: time.Minute}
			rn := Runner{Cfg: cfg.forReview(&out)}
			if !rn.Cfg.nativeBatch() || rn.Cfg.Team != 128 {
				t.Fatal("wrong scheduling mode or lost project limit")
			}
			var calls []int
			launch := func(_ context.Context, h harness.Config, _, _, src, _, _ string, goals []string) ([]string, harness.Stats, error) {
				if len(goals) > 8 || h.Slots > 8 || !h.EvidenceOnly || src == dir {
					t.Error("excessive or unconfined review work")
				}
				calls = append(calls, len(goals))
				answers := make([]string, len(goals))
				for i := range answers {
					answers[i] = `{"checked":["docs/guide.md"],"findings":[]}`
				}
				return answers, harness.Stats{Workers: len(goals)}, nil
			}
			result, err := rn.parallelPasses(t.Context(), dir, base, &out, passes, c, &Report{Base: base, Commit: head, Phase: "done"},
				map[string]int{path: len(passes)}, false, func(string) {}, launch)
			if err != nil || !complete(result) || out.Coverage.Verified != 1 || out.Restricted != tc.manualOnly ||
				len(calls) != len(passes)*2 || out.Workers != len(passes)*8 {
				t.Fatalf("unexpected coverage or roster: %v, %v", calls, err)
			}
			for i, n := range calls {
				if i%2 == 0 && n != 8 || i%2 == 1 && n != 1 {
					t.Fatal("expected eight independent readers then one verifier")
				}
			}
		})
	}
	for _, cfg := range []Config{{Team: 32, FileOnly: true}, {Team: 32, FileOnly: true, Panel: true}, {Team: 128, Models: []string{"heimdallm/example/a"}}} {
		if cfg.forReview(&Outcome{}).Team != 8 || cfg.Team == 8 {
			t.Fatal("serial pass amplified work or changed project policy")
		}
	}
}

func TestSharedFileLimitAcrossModels(t *testing.T) {
	t.Parallel()
	for _, depth := range []string{"survey", "standard", "deep"} {
		for team := 8; team <= 256; team++ {
			for models := 1; models <= 8; models++ {
				cfg := Config{Team: team, Depth: depth, Models: make([]string, models)}
				for passes := 1; passes <= 171; passes++ {
					n := assignmentsForBatch(cfg, passes)
					if n > 8*passes || n < passes*max(models, quorum(depth)+1) || passes == 1 && n != 8 {
						t.Fatalf("invalid combined assignments %d for %d passes, %d slots, %d models", n, passes, team, models)
					}
				}
				work := make([]batchPass, 1)
				allocateBatch(work, assignmentsForBatch(cfg, 1), models)
				for i, n := range work[0].quotas {
					if n != harness.GroupSize(8, models, i) {
						t.Fatal("one-pass split did not share eight readers")
					}
				}
			}
		}
	}
}

func TestBatchAllocation(t *testing.T) {
	for team := 8; team <= 256; team++ {
		for models := 1; models <= 8; models++ {
			for _, width := range []int{1, team / 8} {
				work := make([]batchPass, width)
				allocateBatch(work, team, models)
				totals := make([]int, models)
				for _, job := range work {
					if job.team < 8 {
						t.Fatal("pass without eight readers")
					}
					for m, n := range job.quotas {
						if n < 1 {
							t.Fatal("missing model")
						}
						totals[m] += n
					}
				}
				for i, n := range totals {
					if n != harness.GroupSize(team, models, i) {
						t.Fatal("unbalanced distribution")
					}
				}
			}
		}
	}
}

func TestBatchConcurrentPasses(t *testing.T) {
	for _, team := range []int{128, 256} {
		t.Run(fmt.Sprint(team), func(t *testing.T) {
			cfg := evidenceConfig(t.TempDir())
			cfg.Team = team
			cfg.Models = []string{"heimdallm/example/a", "heimdallm/example/b", "heimdallm/example/c", "heimdallm/example/d", "heimdallm/example/e"}
			stages := []string{}
			rn := Runner{Cfg: cfg, Stage: func(stage string) { stages = append(stages, stage) }}
			work := make([]batchPass, team/8)
			for i := range work {
				path := fmt.Sprintf("f%02d.go", i)
				work[i] = batchPass{diff: changes.Diff{Files: []changes.File{{Path: path}}}, evidence: "INPUT " + path}
			}
			out := Outcome{Base: "base", Head: "head"}
			ready := make(chan struct{})
			var count atomic.Int32
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			run := func(ctx context.Context, h harness.Config, bin, key, src, parent, model string, tasks []string) ([]string, harness.Stats, error) {
				if len(tasks) != h.Team || !h.EvidenceOnly || !h.FileOnly || bin != harness.FileOnlyBinary || h.Budget <= 0 {
					t.Error("wrong invocation")
				}
				leads := strings.HasPrefix(tasks[0], "You are the final reviewer")
				if !leads {
					if count.Add(int32(len(tasks))) == int32(team) {
						close(ready)
					}
					select {
					case <-ready:
					case <-ctx.Done():
						return nil, harness.Stats{}, ctx.Err()
					}
				}
				replies := make([]string, len(tasks))
				for j, goal := range tasks {
					_, rest, ok := strings.Cut(goal, "INPUT ")
					if !ok || !strings.Contains(goal, evidenceRule) {
						t.Error("missing private evidence framing")
						continue
					}
					replies[j] = fmt.Sprintf(`{"checked":[%q],"findings":[]}`, strings.Fields(rest)[0])
				}
				return replies, harness.Stats{Workers: len(tasks), InputTokens: len(tasks) * 10, OutputTokens: len(tasks), CostUSD: .01}, nil
			}
			reports, err := rn.evaluateBatch(ctx, workerInput{}, "fork", work, &out, func(string) {}, run)
			if err != nil || len(reports) != team/8 || out.Workers != team || out.InputTokens != (team+len(work)*5)*10 || !slices.Equal(stages, []string{"review", "synthesis"}) {
				t.Fatalf("invalid wave %d, %d workers, %v %v", len(reports), out.Workers, stages, err)
			}
			for i, r := range reports {
				if !complete(r) || r.Base != "fork" || r.Changes[0].File != work[i].diff.Files[0].Path {
					t.Fatalf("wrong coverage on %d", i)
				}
			}
		})
	}
}

func TestBatchFailureKeepsUsage(t *testing.T) {
	cfg := evidenceConfig(t.TempDir())
	cfg.Models = []string{"heimdallm/example/a"}
	rn := Runner{Cfg: cfg}
	out := Outcome{}
	run := func(context.Context, harness.Config, string, string, string, string, string, []string) ([]string, harness.Stats, error) {
		return nil, harness.Stats{InputTokens: 22, Workers: 3, CostUSD: .1}, fmt.Errorf("private")
	}
	reports, err := rn.evaluateBatch(t.Context(), workerInput{}, "fork", []batchPass{{evidence: "input"}}, &out, func(string) {}, run)
	if err == nil || strings.Contains(err.Error(), "private") || reports != nil || out.InputTokens != 22 || out.Workers != 3 || out.CostUSD != .1 {
		t.Fatal("failed batch escaped validation")
	}
}

func TestBatchImmutableCheckout(t *testing.T) {
	h, d, out := evidenceHistory(t)
	cfg := evidenceConfig(t.TempDir())
	cfg.Models = []string{"heimdallm/example/a"}
	rn := Runner{Cfg: cfg}
	out.Restricted, out.Head = true, h.head
	var paths []string
	remaining := map[string]int{}
	for _, f := range d.Files {
		paths = append(paths, f.Path)
		remaining[f.Path]++
	}
	checked, _ := json.Marshal(paths)
	run := func(ctx context.Context, hc harness.Config, bin, key, src, parent, model string, tasks []string) ([]string, harness.Stats, error) {
		if src == h.origin || !hc.EvidenceOnly || strings.Contains(tasks[0], "mutable text from") {
			t.Error("unexpected checkout exposure")
		}
		answers := make([]string, len(tasks))
		for i := range answers {
			answers[i] = fmt.Sprintf(`{"checked":%s,"findings":[]}`, checked)
		}
		return answers, harness.Stats{Workers: len(tasks)}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), cfg.Timeout)
	defer cancel()
	report, err := rn.parallelPasses(ctx, h.origin, h.fork, &out, []changes.Diff{d}, ReviewCoverage{Paths: len(paths), Planned: 1}, &Report{Base: h.fork, Commit: h.head, Phase: "done"}, remaining, false, func(string) {}, run)
	if err != nil || !complete(report) || out.Coverage.Verified != len(paths) || out.Workers != 8 {
		t.Fatalf("checkout batch %v %+v", err, out.Coverage)
	}
}

func TestBatchDeadlineBetweenSections(t *testing.T) {
	h, d, initial := evidenceHistory(t)
	for _, expire := range []bool{false, true} {
		cfg := evidenceConfig(t.TempDir())
		cfg.Models = []string{"heimdallm/example/a"}
		rn := Runner{Cfg: cfg}
		out := initial
		out.Restricted, out.Head = true, h.head
		ctx, stop := context.WithTimeout(t.Context(), cfg.Timeout)
		ctx, end := context.WithCancelCause(ctx)
		// Two passes for the same path must occupy separate waves.
		launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, tasks []string) ([]string, harness.Stats, error) {
			answers := make([]string, len(tasks))
			for i := range answers {
				answers[i] = `{"checked":["quota.py"],"findings":[]}`
			}
			return answers, harness.Stats{Workers: len(tasks)}, nil
		}
		progress := func(msg string) {
			if expire && strings.HasPrefix(msg, "Verified ") {
				end(context.DeadlineExceeded)
			}
		}
		rep, err := rn.parallelPasses(ctx, h.origin, h.fork, &out, []changes.Diff{d, d},
			ReviewCoverage{Paths: 1, Planned: 2}, &Report{Base: h.fork, Commit: h.head, Phase: "done"},
			map[string]int{"quota.py": 2}, false, progress, launch)
		end(nil)
		stop()
		if err != nil || rep == nil || complete(rep) == expire || out.Coverage == nil {
			t.Fatalf("batch result: %v %+v", err, out.Coverage)
		}
		c := out.Coverage
		if expire {
			if c.Completed != 1 || c.Started != 1 || len(c.Omissions) != 1 || c.Stop != reviewTimeLimit ||
				rep.Counts.Files != 0 || rep.Counts.Shards != 1 || c.Verified != 0 {
				t.Fatal("unfinished file counted as verified or completed section lost")
			}
		} else if c.Verified != 1 || rep.Counts.Files != 1 || rep.Counts.Shards != 2 || c.Completed != 2 {
			t.Fatal("the same file was counted twice")
		}
	}
}

func TestBatchRejectsOnlyMalformedPass(t *testing.T) {
	cfg := evidenceConfig(t.TempDir())
	cfg.Models = []string{"heimdallm/example/a"}
	cfg.Team = 16
	rn := Runner{Cfg: cfg}
	work := []batchPass{{diff: changes.Diff{Files: []changes.File{{Path: "a"}}}, evidence: "first"}, {diff: changes.Diff{Files: []changes.File{{Path: "b"}}}, evidence: "second"}}
	run := func(ctx context.Context, hc harness.Config, bin, key, src, parent, model string, tasks []string) ([]string, harness.Stats, error) {
		answers := make([]string, len(tasks))
		for i := range answers {
			answers[i] = `{"checked":["b"],"findings":[]}`
		}
		if len(tasks) == 16 {
			answers[0] = "broken"
		} else if len(tasks) != 1 {
			t.Error("invalid pass submitted")
		}
		return answers, harness.Stats{Workers: len(tasks)}, nil
	}
	reports, err := rn.evaluateBatch(t.Context(), workerInput{}, "base", work, &Outcome{}, func(string) {}, run)
	if err != nil || len(reports) != 2 || reports[0] != nil || !complete(reports[1]) {
		t.Fatalf("incorrect isolation %v", err)
	}
}

func TestBatchRollingQuorumAndVerification(t *testing.T) {
	cfg := evidenceConfig(t.TempDir())
	cfg.Models, cfg.Team, cfg.Depth = []string{"heimdallm/example/a"}, 128, "deep"
	rn := Runner{Cfg: cfg}
	work := make([]batchPass, 128)
	for i := range work {
		path := fmt.Sprintf("file%d.go", i)
		work[i] = batchPass{diff: changes.Diff{Files: []changes.File{{Path: path}}}, evidence: "INPUT " + path}
	}
	calls := 0
	run := func(_ context.Context, h harness.Config, _, _, _, _, _ string, goals []string) ([]string, harness.Stats, error) {
		calls++
		if calls == 1 && (h.Slots != 128 || len(goals) != 512) || calls == 2 && (h.Slots != 127 || len(goals) != 127) {
			t.Errorf("call %d slots %d assignments %d", calls, h.Slots, len(goals))
		}
		answers := make([]string, len(goals))
		for i, g := range goals {
			_, tail, _ := strings.Cut(g, "INPUT ")
			answers[i] = fmt.Sprintf(`{"checked":[%q],"findings":[]}`, strings.Fields(tail)[0])
			if calls == 1 && (i%4 == 0 || i == 5) {
				answers[i] = "invalid"
			}
		}
		return answers, harness.Stats{Workers: len(goals), ProviderTurns: len(goals), CostUSD: .01}, nil
	}
	var out Outcome
	reports, err := rn.evaluateBatch(t.Context(), workerInput{}, "fork", work, &out, func(string) {}, run)
	if err != nil || calls != 2 || len(reports) != 128 || out.Workers != 512 || out.ProviderTurns != 639 {
		t.Fatalf("calls %d reports %d turns %d err %v", calls, len(reports), out.ProviderTurns, err)
	}
	for i, r := range reports {
		if (i != 1) != complete(r) {
			t.Fatalf("incorrect acceptance at %d", i)
		}
	}
}
