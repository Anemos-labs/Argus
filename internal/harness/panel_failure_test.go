package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// One synthetic worker fails after all eight sessions have started. The other
// seven cannot finish successfully and must be stopped by the panel itself.
// Mark readiness only after the first response has been written to the pipe.
// This lets the test distinguish no accepted votes from no measured work.
const panelInterruptedScript = `
set -eu
read -r role behavior team
root=${HOME%/*}
if [ "$behavior" != silent ]; then
    printf '%s\n' '{"type":"response","agent":"main","stop":"tool_use","usage":{"input_tokens":2,"cache_read_tokens":3,"cache_write_5m_tokens":1,"cache_write_1h_tokens":2,"output_tokens":2}}'
fi
: > "$root/ready-$role"
if [ "$role" != panel-03 ]; then exec sleep 30; fi
while :; do
    set -- "$root"/ready-panel-*
    test "$#" -ge "$team" && break
    sleep 0.01
done
printf '%s\n' 'synthetic-marker' >&2
case "$behavior" in
    silent) exit 1 ;;
    missing) exit 0 ;;
    interrupted) kill -TERM "$$" ;;
    malformed) printf '%s\n' 'synthetic-marker'; exit 1 ;;
    child) printf '%s\n' '{"type":"thinking","agent":"other"}'; exit 1 ;;
esac
if [ "$behavior" != missing-response ]; then
    printf '%s\n' '{"type":"response","agent":"main","stop":"end_turn","usage":{"input_tokens":4,"cache_read_tokens":1,"output_tokens":3}}'
fi
usage='{"input_tokens":6,"cache_read_tokens":4,"cache_write_5m_tokens":1,"cache_write_1h_tokens":2,"output_tokens":5}'
error= unfinished= code=1 stop=end_turn
case "$behavior" in
    terminal-error) error=synthetic-marker ;;
    unfinished) unfinished=synthetic-marker; code=3 ;;
    zero-usage) error=synthetic-marker; usage='{}' ;;
    empty-usage) usage='{}'; code=0 ;;
    missing-response) code=0 ;;
    unexpected-stop) stop=max_tokens; code=0 ;;
    bad-exit) ;;
    *) exit 2 ;;
esac
answer='{\"checked\":[\"sample.go\"],\"findings\":[]}'
printf '{"type":"result","session":"synthetic-marker","text":"%s","steps":2,"cost_usd":0,"list_usd":0.125,"plan":true,"stop":"%s","usage":%s,"error":"%s","unfinished":"%s"}\n' "$answer" "$stop" "$usage" "$error" "$unfinished"
exit "$code"
`

func checkPanelFailure(t *testing.T, err error, role PanelRole, stage PanelStage, reason PanelReason) {
	t.Helper()
	var failure *PanelFailure
	if !errors.As(err, &failure) || !failure.Valid() || !errors.Is(err, ErrPanelSession) ||
		failure.Role != role || failure.Stage != stage || failure.Reason != reason {
		t.Fatalf("unexpected failure classification: %+v, want %s/%s/%s", failure, role, stage, reason)
	}
	if failure.Error() != ErrPanelSession.Error() || errors.Unwrap(failure) != ErrPanelSession {
		t.Fatal("typed failure retained a process or provider error")
	}
	b, marshalErr := json.Marshal(failure)
	if marshalErr != nil || string(b) != fmt.Sprintf(`{"role":%q,"stage":%q,"reason":%q}`, role, stage, reason) {
		t.Fatal("failure exposed data outside the three labels")
	}
}

func TestPanelInterruptedWorkers(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("HTTPS_PROXY", "")
	script := "#!/bin/sh\nif [ \"$1\" != run ] || [ \"$2\" = --help ]; then\n" +
		fixture(t, "probe.sh") + "\nexit 0\nfi\n" + panelInterruptedScript
	binary := testBinary(t, script)
	for _, tc := range []struct {
		mode                 string
		stage                PanelStage
		reason               PanelReason
		input, cache, output int
		steps                int
	}{
		{"silent", "stream", "no_output", 0, 0, 0, 0},
		{"missing", "stream", "missing_result", 64, 24, 16, 0},
		{"interrupted", "process", "interrupted", 64, 24, 16, 0},
		{"malformed", "stream", "invalid_event", 64, 24, 16, 0},
		{"child", "", "", 64, 24, 16, 0},
		{"terminal-error", "result", "reported_error", 69, 25, 19, 2},
		{"unfinished", "result", "unfinished", 69, 25, 19, 2},
		{"zero-usage", "result", "reported_error", 69, 25, 19, 2},
		{"empty-usage", "result", "empty_usage", 69, 25, 19, 2},
		{"missing-response", "stream", "missing_response", 69, 25, 19, 2},
		{"unexpected-stop", "result", "unexpected_stop", 69, 25, 19, 2},
		{"bad-exit", "process", "exit", 69, 25, 19, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newPanel(t, 8)
			ctx := panelContext(t)
			answers, stats, err := Panel(ctx, f.cfg, binary, f.auth, f.src, f.parent, f.workers(tc.mode),
				func(map[string]string) (string, error) {
					t.Fatal("coordinator saw incomplete evidence")
					return "", nil
				})
			if err == nil || ctx.Err() != nil || answers != nil || !stats.Error || stats.Workers != 0 {
				t.Fatalf("lost primary cause or accepted interrupted votes: %+v %v", stats, err)
			}
			if tc.mode == "child" {
				var failure *PanelFailure
				if !errors.Is(err, ErrPanelEvidence) || errors.As(err, &failure) {
					t.Fatal("evidence rejection labeled as a session error")
				}
			} else {
				checkPanelFailure(t, err, "worker", tc.stage, tc.reason)
				if err.Error() != "reviewer 03: "+ErrPanelSession.Error() {
					t.Fatal("peer cancellation hid the primary failure or disclosed worker details")
				}
			}
			if stats.InputTokens != tc.input || stats.CacheReads != tc.cache || stats.OutputTokens != tc.output ||
				stats.Steps != tc.steps || stats.ListUSD != float64(tc.steps)/16 {
				t.Fatalf("partial usage lost or counted twice: %+v", stats)
			}
			ready, err := filepath.Glob(filepath.Join(f.parent, "ready-panel-*"))
			if err != nil || len(ready) != f.cfg.Team || len(panelSlots) != 0 {
				t.Fatalf("started %d workers, retained %d slots", len(ready), len(panelSlots))
			}
		})
	}
}

func TestPanelConcurrentBatches(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("HTTPS_PROXY", "")
	fixtures := []panelFixture{newPanel(t, 8), newPanel(t, 17), newPanel(t, 32)}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, f := range fixtures {
		wg.Go(func() {
			<-start
			answers, stats, err := f.run(ctx, "normal", "normal")
			n := f.cfg.Team + 1
			want := Stats{Workers: f.cfg.Team, Steps: 2 * n, Plan: true, ListUSD: float64(n) / 8,
				InputTokens: 16 * n, CacheReads: 4 * n, OutputTokens: 4 * n}
			if err != nil || stats != want || len(answers) != n {
				t.Errorf("%d-worker batch: incomplete sessions or mixed totals: %+v %v", f.cfg.Team, stats, err)
				return
			}
			for i := 1; i < n; i++ {
				id := fmt.Sprintf("panel-%02d", i)
				if answers[id] != fmt.Sprintf(`{"role":"%s"}`, id) {
					t.Errorf("missing independent vote %d in %d-worker batch", i, f.cfg.Team)
				}
			}
		})
	}
	close(start)
	wg.Wait()
	if len(panelSlots) != 0 {
		t.Fatal("concurrent sessions retained a panel slot")
	}
}

func TestPanelFailureSetupAndCoordinator(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("HTTPS_PROXY", "")
	f := newPanel(t, 8)
	ctx := panelContext(t)
	missing := filepath.Join(t.TempDir(), "synthetic-marker")
	broken := f
	broken.bin = missing
	_, _, err := broken.run(ctx, "normal", "normal")
	checkPanelFailure(t, err, "worker", "setup", "executable")
	r := panelRunner{config: f.cfg, binary: missing, src: missing, auth: missing, parent: f.parent}
	checkPanelFailure(t, r.run(ctx, "worker", "sample").err, "worker", "setup", "checkout")
	r.src = f.src
	checkPanelFailure(t, r.run(ctx, "worker", "sample").err, "worker", "setup", "home")
	r.auth = f.auth
	checkPanelFailure(t, r.run(ctx, "worker", "sample").err, "worker", "process", "start")

	answers, stats, err := f.run(ctx, "normal", "no-billing")
	checkPanelFailure(t, err, "coordinator", "result", "invalid_result")
	if err.Error() != "coordinator: "+ErrPanelSession.Error() || answers != nil || stats.Workers != 8 || !stats.Error {
		t.Fatal("coordinator error lost accepted votes or exposed details")
	}
}

func TestPanelFailureAllowlist(t *testing.T) {
	for _, f := range []*PanelFailure{
		nil, {}, {Role: "worker", Stage: "process", Reason: "missing_result"},
		{Role: "synthetic-marker", Stage: "result", Reason: "unfinished"},
		{Role: "coordinator", Stage: "synthetic-marker", Reason: "exit"},
		{Role: "worker", Stage: "result", Reason: "synthetic-marker"},
	} {
		if f.Valid() || strings.Contains(f.Error(), "synthetic-marker") || errors.Unwrap(f) != ErrPanelSession {
			t.Fatal("invalid failure labels accepted or disclosed")
		}
	}
	if panelSessionFailure("worker", "synthetic-marker") != ErrPanelSession ||
		panelSessionFailure("synthetic-marker", "exit") != ErrPanelSession {
		t.Fatal("unknown labels escaped the factory")
	}
}

func TestPanelTerminalDiagnosticPresence(t *testing.T) {
	// A missing error field differs from the explicit empty string that
	// Sleipnir sends for a successful result. Neither field belongs in evidence.
	for _, tc := range []struct {
		fields string
		want   PanelReason
	}{
		{"", "invalid_result"},
		{`,"error":null`, "invalid_result"},
		{`,"error":false`, "invalid_result"},
		{`,"error":""`, ""},
		{`,"error":"","unfinished":""`, ""},
		{`,"error":"","unfinished":"synthetic-marker"`, "unfinished"},
		{`,"error":"synthetic-marker","unfinished":"synthetic-marker"`, "reported_error"},
	} {
		raw := []byte(`{"type":"result","usage":{"output_tokens":1}` + tc.fields + "}")
		var evidence panelEvidence
		if !evidence.observe("result", raw) || evidence.terminal != tc.want {
			t.Fatalf("unexpected terminal classification %q, want %q", evidence.terminal, tc.want)
		}
		if strings.Contains(fmt.Sprintf("%#v", evidence), "synthetic-marker") {
			t.Fatal("provider diagnostic retained in evidence")
		}
	}
}
