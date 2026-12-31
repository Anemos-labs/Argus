package review

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

func replayCase(h pipelineHistory) ReplayOptions {
	return ReplayOptions{Dir: h.origin, Base: h.fork, Head: h.head, Context: "repository", Depth: "deep", Team: 32,
		Models: []string{"heimdallm/example/a"}, Timeout: time.Minute, Budget: 1}
}

func TestReplayPlanAndValidation(t *testing.T) {
	h, _, _ := evidenceHistory(t)
	o := replayCase(h)
	o.Models = nil
	unexpected := func(context.Context) (string, error) {
		t.Fatal("offline plan attempted to start a model")
		return "", nil
	}
	got, err := replay(t.Context(), o, nil, unexpected)
	if err != nil || got.Status != "planned" || got.Coverage.Planned != 1 || got.Coverage.Paths != 1 || got.Coverage.Verified != 0 || got.Workers != 0 || got.Sources != nil {
		t.Fatalf("bad plan %+v: %v", got, err)
	}
	for _, change := range []func(*ReplayOptions){
		func(o *ReplayOptions) { o.Head = h.main }, func(o *ReplayOptions) { o.Base = h.head },
		func(o *ReplayOptions) { o.Base = h.fork[:9] }, func(o *ReplayOptions) { o.Head = "refs/heads/main" },
		func(o *ReplayOptions) { o.Live = true }, func(o *ReplayOptions) { o.Claims = true },
		func(o *ReplayOptions) { o.Models = []string{"other/provider"} }, func(o *ReplayOptions) { o.Context = "raw" },
		func(o *ReplayOptions) { o.Depth = "wide" }, func(o *ReplayOptions) { o.Team = 7 },
		func(o *ReplayOptions) { o.Timeout = 0 }, func(o *ReplayOptions) { o.Budget = math.NaN() },
	} {
		bad := o
		change(&bad)
		if _, err := replay(t.Context(), bad, nil, unexpected); err == nil {
			t.Fatal("accepted invalid settings")
		}
	}
	if err := os.Mkdir(filepath.Join(h.origin, ".sleipnir"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Replay(t.Context(), o); err == nil {
		t.Fatal("accepted a preconfigured checkout")
	}
}

func TestReplayExercisesLiveReviewWithoutProjectData(t *testing.T) {
	h, _, _ := evidenceHistory(t)
	for _, mode := range []string{"diff", "repository"} {
		t.Run(mode, func(t *testing.T) {
			o := replayCase(h)
			o.Context, o.Live, o.Claims = mode, true, true
			var readers, leads, queries int
			var parentPath string
			run := func(_ context.Context, hc harness.Config, bin, key, src, parent, model string, goals []string) ([]string, harness.Stats, error) {
				if !hc.FileOnly || !hc.EvidenceOnly || bin != harness.FileOnlyBinary || model != o.Models[0] || src == o.Dir || hc.Team != len(goals) {
					t.Error("wrong worker mode")
				}
				files, err := os.ReadDir(src)
				if err != nil || len(files) != 1 || files[0].Name() != ".git" {
					t.Error("expected empty workspace")
				}
				parentPath = parent
				out := make([]string, len(goals))
				for i, g := range goals {
					if strings.Contains(g, "mutable text") || strings.Contains(g, "synthetic remembered") || strings.Contains(g, "Expected answer") {
						t.Error("worker received data outside the snapshots")
					}
					if !strings.Contains(g, "quota.py") || !strings.Contains(g, "return items > 2") {
						t.Error("lost required change")
					}
					if strings.Contains(g, "VISIBLE = available(2)") != (mode == "repository") {
						t.Error("unexpected control evidence")
					}
					if strings.Contains(g, "evidence selection step") {
						queries++
						out[i] = `{"lookups":[]}`
						continue
					}
					if strings.HasPrefix(g, "You are the final reviewer") {
						leads++
					} else {
						readers++
					}
					out[i] = `{"checked":["quota.py"],"findings":[{"path":"quota.py","line":2,"severity":"medium","category":"correctness","title":"Boundary lost","claim":"Two items now return false.","fix":"Restore equality"}]}`
				}
				return out, harness.Stats{Workers: len(goals), ProviderTurns: len(goals), InputTokens: 25, OutputTokens: 5}, nil
			}
			got, err := replay(t.Context(), o, run, func(context.Context) (string, error) { return "", nil })
			if err != nil || got.Status != "complete" || readers != 8 || leads != 1 || got.Turns != readers+leads+queries || got.Workers != readers ||
				got.Proposals != readers || got.Confirmed != 1 || len(got.Claims) != 1 || got.Claims[0].Votes != 8 || !got.Claims[0].Confirmed || got.Claims[0].Line != 2 {
				t.Fatalf("trial %+v, %v, %d readers, %d leads, %d searches", got, err, readers, leads, queries)
			}
			if (queries > 0) != (mode == "repository") || (got.Sources != nil) != (mode == "repository") {
				t.Fatal("search control was ineffective")
			}
			if _, err := os.Stat(parentPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("left a worker workspace")
			}
			data, err := json.Marshal(got)
			if err != nil || strings.Contains(string(data), "return items") || strings.Contains(string(data), "Restore equality") || strings.Contains(string(data), "badge.py") {
				t.Fatal("exported source, fix or evidence paths")
			}
		})
	}
}

func TestReplayRetainsFailureCostAndRedactsDescriptions(t *testing.T) {
	h, _, _ := evidenceHistory(t)
	o := replayCase(h)
	o.Live, o.Context = true, "diff"
	run := func(context.Context, harness.Config, string, string, string, string, string, []string) ([]string, harness.Stats, error) {
		return nil, harness.Stats{ProviderTurns: 1, InputTokens: 125, CostUSD: 0.01}, errors.New("private detail")
	}
	r, err := replay(t.Context(), o, run, func(context.Context) (string, error) { return "", nil })
	if err == nil || strings.Contains(err.Error(), "private") || r.Status != "failed" || r.Turns != 1 || r.InputTokens != 125 || r.CostUSD != 0.01 {
		t.Fatalf("lost failure or accounting %+v %v", r, err)
	}
	f := Finding{Anchor: &Cite{File: "quota.py", Line: 2, Quote: "private source"}, Title: "Boundary", Claim: "Two items now fail", Status: "unproven"}
	r.record(f, false)
	if len(r.Claims) != 0 || r.Unconfirmed != 1 || r.Withheld != 0 {
		t.Fatal("claims require opt in")
	}
	assignment := strings.Join([]string{"token", "placeholder"}, " = ")
	for _, c := range []string{"see https://example.invalid", "key\u202ehere", assignment} {
		f.Claim = c
		r.record(f, true)
	}
	if r.Withheld != 3 || len(r.Claims) != 0 || r.Unconfirmed != 4 {
		t.Fatal("unsafe claim in export")
	}
}

func TestReplayExplainsInterruptedStepsWithoutModelText(t *testing.T) {
	h, _, _ := evidenceHistory(t)
	for _, at := range []string{"worker", "search", "review", "synthesis"} {
		t.Run(at, func(t *testing.T) {
			o := replayCase(h)
			o.Live = true
			const private = "provider-private-detail"
			turns := 0
			launch := func(_ context.Context, _ harness.Config, _, _, _, _, _ string, tasks []string) ([]string, harness.Stats, error) {
				stage := "review"
				if strings.Contains(tasks[0], "evidence selection step") {
					stage = "search"
				}
				if strings.HasPrefix(tasks[0], "You are the final reviewer") {
					stage = "synthesis"
				}
				turns += len(tasks)
				stats := harness.Stats{ProviderTurns: len(tasks), Workers: len(tasks)}
				if stage == at {
					stats.Workers = 0
					return nil, stats, errors.New(private)
				}
				replies := make([]string, len(tasks))
				for i := range replies {
					replies[i] = `{"checked":["quota.py"],"findings":[]}`
					if stage == "search" {
						replies[i] = `{"lookups":[]}`
					}
				}
				return replies, stats, nil
			}
			result, err := replay(t.Context(), o, launch, func(context.Context) (string, error) {
				if at == "worker" {
					return "", errors.New("worker unavailable")
				}
				return "", nil
			})
			encoded, _ := json.Marshal(result)
			if err == nil || result.Status != "failed" || result.StoppedAt != at || result.Explanation == "" ||
				result.Turns != turns || strings.Contains(string(encoded)+err.Error(), private) ||
				strings.Contains(string(encoded), "quota.py") || result.Confirmed != 0 {
				t.Fatal(result, err)
			}
			if at == "synthesis" && (!strings.Contains(result.Explanation, "final check") || result.Workers != 8) {
				t.Fatal("discarded reader progress", result)
			}
		})
	}
}
