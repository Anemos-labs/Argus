package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type panelFixture struct {
	cfg                    Config
	bin, auth, src, parent string
}

func newPanel(t *testing.T, team int) panelFixture {
	t.Helper()
	// All probes and model sessions use local fixtures with synthetic state.
	// The helper speaks only to its own temporary directory and stdin/stdout.
	script := "#!/bin/sh\nif [ \"$1\" != run ] || [ \"$2\" = --help ]; then\n" +
		fixture(t, "probe.sh") + "\nexit 0\nfi\n" + fixture(t, "panel.sh")
	f := panelFixture{cfg: Config{Team: team, Depth: "standard", Image: "offline:fixture", Budget: 4}, bin: testBinary(t, script), auth: testAuth(t), parent: t.TempDir()}
	f.src = filepath.Join(f.parent, "src")
	if err := os.MkdirAll(filepath.Join(f.src, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"GITHUB_TOKEN", "GH_TOKEN", "REVIEWER_CHATGPT_FILE", "HEIMDALLM_API_KEY", "OPENAI_API_KEY", "SLEIPNIR_MODEL"} {
		t.Setenv(key, "omitted")
	}
	t.Cleanup(func() {
		if _, _, err := f.schedule(); err != nil {
			t.Error(err)
		}
		if files, err := filepath.Glob(filepath.Join(f.parent, "argus-home-*")); err != nil || len(files) != 0 {
			t.Errorf("private session homes remain after completion")
		}
		if err := CheckAuth(f.auth); err != nil {
			t.Error("cleanup damaged source login")
		}
	})
	return f
}

// schedule replays the actual session lifetime events. A canceled process
// may lack its final event. Successful runs must additionally assert the full
// first wave and a balanced timeline through the end of the coordinator.
func (f panelFixture) schedule() (firstWave, stopped int, err error) {
	data, err := os.ReadFile(filepath.Join(f.parent, "events"))
	if os.IsNotExist(err) { // rejected before starting any sessions
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	active := make(map[string]bool)
	for line := range strings.Lines(string(data)) {
		action, id, ok := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if !ok || id == "" {
			return 0, 0, errors.New("malformed session event")
		}
		running, seen := active[id]
		switch action {
		case "start":
			if seen {
				return 0, 0, errors.New("retried a session")
			}
			if id == "main" && stopped != f.cfg.Team {
				return 0, 0, errors.New("coordinator overlapped its reviewers")
			}
			active[id] = true
			if n := len(active) - stopped; n > 8 {
				return 0, 0, errors.New("more than eight simultaneous sessions")
			} else if stopped == 0 {
				firstWave = n
			}
		case "stop":
			if !running {
				return 0, 0, errors.New("unmatched session exit")
			}
			active[id] = false
			stopped++
		default:
			return 0, 0, errors.New("unknown session event")
		}
	}
	return firstWave, stopped, nil
}

func TestPanelScheduleRejectsOvercommitAndRetries(t *testing.T) {
	f := panelFixture{parent: t.TempDir(), cfg: Config{Team: 13}}
	var wave strings.Builder
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&wave, "start panel-%02d\n", i)
	}
	for _, invalid := range []string{
		"start panel-09\n",
		"stop panel-01\nstart panel-09\nstart panel-10\n",
		"stop panel-01\nstart panel-01\n",
		"stop panel-01\nstart main\n",
		"stop panel-09\n",
	} {
		if err := os.WriteFile(filepath.Join(f.parent, "events"), []byte(wave.String()+invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.schedule(); err == nil {
			t.Fatal("accepted an invalid session timeline")
		}
	}
}

func (f panelFixture) goal(role, behavior string) string {
	return fmt.Sprintf("%s %s %d\nprivate goal for %s", role, behavior, f.cfg.Team, role)
}

func (f panelFixture) workers(behavior string) func(int) string {
	return func(i int) string { return f.goal(fmt.Sprintf("panel-%02d", i+1), behavior) }
}

func (f panelFixture) coordinator(behavior string) func(map[string]string) (string, error) {
	return func(map[string]string) (string, error) { return f.goal("main", behavior), nil }
}

func (f panelFixture) run(ctx context.Context, worker, main string) (map[string]string, Stats, error) {
	return Panel(ctx, f.cfg, f.bin, f.auth, f.src, f.parent, f.workers(worker), f.coordinator(main))
}

func panelContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestPanelIndependentSlotsAndCoordinator(t *testing.T) {
	for _, team := range []int{8, 13, 32} {
		t.Run(strconv.Itoa(team), func(t *testing.T) {
			f := newPanel(t, team)
			var activity activityLog
			f.cfg.Progress = activity.record
			calls := 0
			worker := func(i int) string {
				if i != calls {
					t.Fatal("worker prompts built out of order")
				}
				calls++
				return f.workers("parallel")(i)
			}
			coordinatorCalls := 0
			coordinator := func(workers map[string]string) (string, error) {
				coordinatorCalls++
				if len(workers) != team || workers["main"] != "" {
					t.Fatal("coordinator saw incomplete or mislabeled answers")
				}
				if homes, _ := filepath.Glob(filepath.Join(f.parent, "argus-home-*")); len(homes) != 0 {
					t.Fatal("coordinator started before private worker homes were cleaned")
				}
				clear(workers)
				workers["fake"] = `{"fake":true}`
				return f.goal("main", "normal"), nil
			}
			answers, stats, err := Panel(panelContext(t), f.cfg, f.bin, f.auth, f.src, f.parent, worker, coordinator)
			if err != nil {
				t.Fatal(err)
			}
			n := team + 1
			for i, a := range activity.completed(t, n, stats) {
				if a.Responses != 2 || a.InputTokens != 16 || a.OutputTokens != 4 ||
					i < team && a.Workers != 1 || i == team && a.Workers != 0 {
					t.Fatal("panel activity mixed up worker and coordinator accounting")
				}
				if len(a.Agents) != 1 || a.Agents[0] != (AgentActivity{Events: 4, Responses: 2, Replied: true, Main: true}) {
					t.Fatal("an independent process must have one observed main agent")
				}
			}
			if wave, stopped, err := f.schedule(); err != nil || wave != 8 || stopped != n {
				t.Fatalf("expected eight concurrent reviewers and %d exits, got %d and %d: %v", n, wave, stopped, err)
			}
			if calls != team || coordinatorCalls != 1 || len(answers) != n || answers["fake"] != "" {
				t.Fatal("unexpected worker count or coordinator modified the answer map")
			}
			if stats.Check(team) != nil || stats.Workers != team || stats.Steps != 2*n || stats.InputTokens != 16*n || stats.CacheReads != 4*n ||
				stats.OutputTokens != 4*n || stats.ListUSD != .125*float64(n) || stats.CostUSD != 0 || stats.Error || !stats.Plan {
				t.Fatalf("wrong aggregate usage: %+v", stats)
			}
			if data, _ := json.Marshal(stats); strings.Contains(string(data), "fixture") || strings.Contains(string(data), "role") {
				t.Error("answer or session details in usage")
			}
			homes := map[string]bool{}
			for i := 0; i <= team; i++ {
				id := "main"
				if i > 0 {
					id = fmt.Sprintf("panel-%02d", i)
				}
				if answers[id] != fmt.Sprintf(`{"role":"%s"}`, id) {
					t.Errorf("wrong response for %s", id)
				}
				contents, err := os.ReadFile(filepath.Join(f.parent, "start-"+id))
				if err != nil {
					t.Fatal(err)
				}
				home, amount, ok := strings.Cut(strings.TrimSpace(string(contents)), "\n")
				if !ok || homes[home] || filepath.Dir(home) != f.parent {
					t.Error("duplicate or invalid private home")
				}
				homes[home] = true
				cap, err := strconv.ParseFloat(amount, 64)
				if err != nil || cap != math.Floor(4e6/float64(n))/1e6 || cap*float64(n) > 4 {
					t.Errorf("wrong split budget for %s", id)
				}
			}
		})
	}
}

func TestPanelCoordinatorFailureAccounting(t *testing.T) {
	for _, tc := range []struct {
		mode          string
		err           error
		input, output int
	}{
		{"prose", ErrPanelEvidence, 16, 4},
		{"empty", ErrPanelEvidence, 16, 4},
		{"blank", ErrPanelEvidence, 16, 4},
		{"noid", ErrPanelEvidence, 16, 4},
		{"duplicate-main", ErrPanelEvidence, 16, 4},
		{"route", ErrPanelEvidence, 16, 4},
		{"charge", ErrPanelEvidence, 16, 4},
		{"no-billing", ErrPanelSession, 16, 4},
		{"failed", ErrPanelSession, 16, 4},
		{"early", ErrPanelSession, 7, 1},
		{"missing", ErrPanelSession, 7, 1},
		{"child", ErrPanelEvidence, 7, 1},
		{"drift", ErrPanelEvidence, 7, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newPanel(t, 8)
			answers, stats, err := f.run(panelContext(t), "normal", tc.mode)
			if answers != nil || !errors.Is(err, tc.err) || !stats.Error || stats.Workers != 8 || stats.Check(8) == nil {
				t.Fatalf("accepted invalid coordinator: %+v %v", stats, err)
			}
			if stats.InputTokens != 8*16+tc.input || stats.OutputTokens != 8*4+tc.output {
				t.Errorf("missing or double-counted usage: %+v", stats)
			}
			if strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "fixture") {
				t.Error("leaked untrusted diagnostic")
			}
			if tc.mode == "charge" && stats.CostUSD != 0.25 {
				t.Error("failed session charge was discarded")
			}
		})
	}
}

func TestPanelNoVotesForFailedOrReusedWorkers(t *testing.T) {
	for _, mode := range []string{"duplicate", "prose", "sibling", "child", "missing", "failed"} {
		t.Run(mode, func(t *testing.T) {
			f := newPanel(t, 8)
			ctx := panelContext(t)
			answers, stats, err := f.run(ctx, mode, "normal")
			want := 0
			if mode == "duplicate" {
				want = 1
			}
			if answers != nil || err == nil || !stats.Error || stats.Workers != want || ctx.Err() != nil {
				t.Fatalf("incorrect independent worker evidence: %+v %v", stats, err)
			}
			if _, err := os.Stat(filepath.Join(f.parent, "start-main")); !os.IsNotExist(err) {
				t.Error("ran coordinator despite missing independent votes")
			}
		})
	}
}

func TestPanelRejectedVoteSetIsPrivate(t *testing.T) {
	f := newPanel(t, 8)
	forbidden := errors.New("private reviewer claim")
	answers, stats, err := Panel(panelContext(t), f.cfg, f.bin, f.auth, f.src, f.parent, f.workers("normal"),
		func(map[string]string) (string, error) { return "private prompt", forbidden })
	if answers != nil || !errors.Is(err, ErrPanelWorkers) || !stats.Error || stats.Workers != 8 || stats.Steps != 16 || strings.Contains(err.Error(), "private") {
		t.Fatalf("callback rejection was ignored or disclosed: %+v %v", stats, err)
	}
}

func TestPanelCancellation(t *testing.T) {
	f := newPanel(t, 32)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		answers, stats, err := f.run(ctx, "pause", "normal")
		if answers != nil || stats.Workers != 0 || !stats.Error {
			err = errors.New("accepted unfinished sessions")
		}
		finished <- err
	}()
	for {
		started, _ := filepath.Glob(filepath.Join(f.parent, "start-panel-*"))
		if len(started) == 8 {
			break
		}
		select {
		case err := <-finished:
			t.Fatalf("workers ended early: %v", err)
		case <-ctx.Done():
			t.Fatal("slots never filled")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation lost: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("panel ignored cancellation")
	}
	started, _ := filepath.Glob(filepath.Join(f.parent, "start-panel-*"))
	if len(started) != 8 {
		t.Fatalf("ran queued sessions after cancellation: %d", len(started))
	}
}

func TestPanelPreconditions(t *testing.T) {
	f := newPanel(t, 8)
	ctx := panelContext(t)
	check := func(answers map[string]string, stats Stats, err error) {
		t.Helper()
		if answers != nil || err == nil || !stats.Error || stats.Workers != 0 {
			t.Fatalf("unsafe panel configuration accepted: %v %+v", err, stats)
		}
	}
	check(f.run(context.Background(), "normal", "normal"))
	expired, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	check(f.run(expired, "normal", "normal"))
	for _, budget := range []float64{-1, 0, 1e-9, math.NaN(), math.Inf(1), math.MaxFloat64} {
		x := f
		x.cfg.Budget = budget
		check(x.run(ctx, "normal", "normal"))
	}
	for _, team := range []int{7, 33} {
		x := f
		x.cfg.Team = team
		check(x.run(ctx, "normal", "normal"))
	}
	for _, goal := range []string{"", "\n", "x\x00y", "\xff", strings.Repeat("x", maxPanelPrompt+1)} {
		check(Panel(ctx, f.cfg, f.bin, f.auth, f.src, f.parent, func(i int) string {
			if i == 7 {
				return goal
			}
			return f.workers("normal")(i)
		}, f.coordinator("normal")))
	}
	check(Panel(ctx, f.cfg, f.bin, f.auth, f.src, f.parent, nil, f.coordinator("normal")))
	check(Panel(ctx, f.cfg, f.bin, f.auth, f.src, f.parent, f.workers("normal"), nil))
	check(Panel(ctx, f.cfg, f.bin, f.auth, f.src, f.src, f.workers("normal"), f.coordinator("normal")))
	check(Panel(ctx, f.cfg, f.bin, f.auth, f.src, filepath.Dir(f.auth), f.workers("normal"), f.coordinator("normal")))
	link := filepath.Join(f.src, "run")
	if err := os.WriteFile(link, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	check(Panel(ctx, f.cfg, link, f.auth, f.src, f.parent, f.workers("normal"), f.coordinator("normal")))
	if err := os.Mkdir(filepath.Join(f.src, ".sleipnir"), 0700); err != nil {
		t.Fatal(err)
	}
	check(f.run(ctx, "normal", "normal"))
	if records, _ := filepath.Glob(filepath.Join(f.parent, "start-*")); len(records) > 0 {
		t.Fatal("started sessions before validation")
	}
}

func TestPanelRejectsChildOrUnfinishedEvidence(t *testing.T) {
	for _, record := range []string{
		`{"type":"thinking","agent":"other"}`,
		`{"type":"thinking","agent":"main","effort":"high"}`,
		`{"type":"metadata","agent":"main","model":"different"}`,
		`{"type":"tool_start","agent":"main","name":"agent"}`,
		`{"type":"text","agent":"child","text":"answer"}`,
		`{"type":"notice","agent":"child"}`,
		`{"type":"response","agent":"other","usage":{"output_tokens":2}}`,
		`{"type":"response","agent":"main","usage":{"output_tokens":1}}
{"type":"response","agent":"main","usage":{"output_tokens":1}}`,
		`{"type":"response","agent":"main","usage":{"output_tokens":1}}
{"type":"text","agent":"main","text":"unfinished turn"}`,
	} {
		var evidence panelEvidence
		output := &panelOutput{Stream: Stream{panel: &evidence}}
		_, _ = io.WriteString(output, record)
		if _, err := output.Summary(); !errors.Is(err, ErrPanelEvidence) {
			t.Errorf("unexpected panel stream result: %v", err)
		}
	}
	aborted := false
	out := &panelOutput{Stream: Stream{Abort: func() { aborted = true }}, n: maxPanelOutput}
	_, _ = io.WriteString(out, "x")
	if _, err := out.Summary(); !aborted || !errors.Is(err, ErrPanelEvidence) {
		t.Fatal("oversized output did not stop the session")
	}
}

func TestPanelEnvelopeAndFlags(t *testing.T) {
	for _, raw := range []string{"", "{}", "[]", "null", "1", `{"a":1} {"b":2}`, "```sh\n{}\n```", strings.Repeat(" ", answerSize) + `{"ok":true}`} {
		if panelObject(raw) != "" {
			t.Error("non-object, oversized or empty response accepted")
		}
	}
	const valid = `{"x":1}`
	if panelObject("```json\n"+valid+"\n```") != valid || panelObject(valid) != valid {
		t.Fatal("valid object rejected")
	}
	args := panelArgs(Config{Team: 8, Depth: "standard", Budget: 1})
	for _, flag := range []string{"--json", "--no-agents", "--no-recon", "--no-mcp", "--no-web", "--no-memory", "docker=" + DefaultImage, Model, Effort} {
		if !slices.Contains(args, flag) {
			t.Errorf("missing %s", flag)
		}
	}
	for _, flag := range []string{"--sandbox-network", "--agents-max", "--agent-model", "--review", "--trust-project", "--training-logs"} {
		if slices.Contains(args, flag) {
			t.Errorf("unexpected %s", flag)
		}
	}
}
