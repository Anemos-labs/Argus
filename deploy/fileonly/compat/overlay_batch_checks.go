//go:build ignore

package session

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/sleipnir/internal/core"
	"github.com/anemos-labs/sleipnir/internal/cost"
	"github.com/anemos-labs/sleipnir/internal/provider"
	"github.com/anemos-labs/sleipnir/internal/tree"
)

const (
	argusFixtureModel = "heimdallm/example/batch"
	argusFixturePrice = 1.0 / 1024
)

func argusFrame(t *testing.T, data []byte) string {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return argusBatchHeader + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func argusAssignment(i int) string { return fmt.Sprintf("synthetic-assignment-%03d", i) }
func argusReply(i int) string {
	return fmt.Sprintf(`{"checked":["src/file-%03d.go"],"findings":[]}`, i)
}

// Every synthetic provider request waits until all distinct children have
// entered Do. This proves overlap independently of elapsed time.
type argusBatchProvider struct {
	mu                     sync.Mutex
	seen                   map[int]bool
	ready                  chan struct{}
	n, active, peak, calls int
	invalid, fail          bool
}

func (*argusBatchProvider) Profile() provider.Profile {
	return provider.Profile{Name: "fixture"}
}

func (f *argusBatchProvider) Do(ctx context.Context, r *provider.Request, on func(provider.Event)) (*provider.Response, error) {
	var i int
	if r != nil {
		_, _ = fmt.Sscanf(r.Label, "review-%d", &i)
	}
	valid := r != nil && i > 0 && i <= f.n && r.Label == fmt.Sprintf("review-%d.1", i) &&
		r.Prompt != nil && r.Prompt.Model == argusFixtureModel && len(r.Prompt.Tools) == 0
	if valid {
		var msg strings.Builder
		for _, m := range r.Prompt.Messages {
			for _, b := range m.Blocks {
				msg.WriteString(b.Text)
			}
		}
		own := argusAssignment(i - 1)
		valid = strings.Contains(msg.String(), own) &&
			!strings.Contains(strings.ReplaceAll(msg.String(), own, ""), "synthetic-assignment-")
	}
	f.mu.Lock()
	f.calls++
	if !valid || f.seen[i] {
		f.invalid = true
		select {
		case <-f.ready:
		default:
			close(f.ready)
		}
		f.mu.Unlock()
		return nil, errors.New("unexpected synthetic request")
	}
	f.seen[i] = true
	f.active++
	f.peak = max(f.peak, f.active)
	if !f.invalid && f.active == f.n {
		close(f.ready)
	}
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()
	select {
	case <-f.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if f.fail && i == 1 {
		return nil, errors.New("synthetic-private-provider-error")
	}
	answer := argusReply(i - 1)
	on(provider.Event{Kind: provider.EvStart})
	on(provider.Event{Kind: provider.EvText, Text: answer[:5]})
	on(provider.Event{Kind: provider.EvText, Text: answer[5:]})
	price := argusFixturePrice
	return &provider.Response{
		Model: argusFixtureModel, Stop: core.StopEnd, CostUSD: &price,
		Usage: core.Usage{InputTokens: 20, CacheReadTokens: 4, OutputTokens: 8},
		Turn:  core.Turn{Role: core.RoleAssistant, Blocks: []core.Block{core.Text(answer)}, Origin: core.OriginModel},
	}, nil
}

func argusBatchFixture(t *testing.T, n int) (Options, *argusBatchProvider, *bytes.Buffer, string) {
	t.Helper()
	t.Setenv("ARGUS_RESTRICTED", "1")
	t.Setenv("PATH", "/nonexistent")
	o := argusTestOptions(false)
	o.Cwd, o.Dir, o.Home = t.TempDir(), t.TempDir(), t.TempDir()
	o.Root, o.BudgetUSD, o.Model = o.Cwd, 2, argusFixtureModel
	o.Params = core.Params{}
	t.Setenv("HOME", o.Home)
	t.Setenv("SLEIPNIR_HOME", filepath.Join(o.Home, "state"))
	o.AgentLimits.MaxConcurrent = n
	o.AgentLimits.Models[0].Ref = o.Model
	f := &argusBatchProvider{n: n, ready: make(chan struct{}), seen: make(map[int]bool)}
	var buf bytes.Buffer
	model := cost.Fallback(o.Model)
	o.Sink, o.Provider, o.ModelInfo = NewJSONSink(&buf), f, &model
	tasks := make([]string, n)
	for i := range tasks {
		tasks[i] = argusAssignment(i)
	}
	data, err := json.Marshal(map[string]any{"tasks": tasks})
	if err != nil {
		t.Fatal(err)
	}
	return o, f, &buf, argusFrame(t, data)
}

func TestArgusBatchConcurrent256(t *testing.T) {
	const n = 256
	o, f, out, prompt := argusBatchFixture(t, n)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	err := RunArgusBatch(ctx, o, prompt)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err != nil || f.invalid || f.calls != n || f.peak != n || f.active != 0 || len(f.seen) != n {
		t.Fatalf("batch failed, calls=%d peak=%d active=%d invalid=%t err=%v", f.calls, f.peak, f.active, f.invalid, err)
	}
	if o.Agents != nil || (tree.Policy{}).WithDefaults().MaxChildren != tree.DefaultMaxChildren {
		t.Fatal("batch altered the ordinary session policy")
	}
	started := make([]string, 0, n)
	text := map[string]string{}
	answers := map[string]bool{}
	terminal := false
	scan := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	for scan.Scan() {
		var event struct {
			Type, Agent, Stop, Text string
			Index                   *int
			Agents                  []string
			Cost                    *float64 `json:"cost_usd"`
			Usage                   core.Usage
		}
		if terminal || json.Unmarshal(scan.Bytes(), &event) != nil {
			t.Fatal("broken NDJSON or data after the terminal batch")
		}
		switch event.Type {
		case "argus_started":
			if event.Index == nil || *event.Index != len(started) || event.Agent != fmt.Sprintf("review-%d", len(started)+1) {
				t.Fatal("invalid assignment identity or order")
			}
			started = append(started, event.Agent)
		case "argus_pulse":
		case "argus_turn":
			if event.Agent == RootAgent || answers[event.Agent] || event.Usage.TotalInput() != 24 || event.Usage.OutputTokens != 8 {
				t.Fatal("invalid native usage")
			}
			answers[event.Agent] = true
		case "argus_answer":
			if !answers[event.Agent] || text[event.Agent] != "" || event.Text == "" {
				t.Fatal("missing or repeated answer")
			}
			text[event.Agent] = event.Text
		case "argus_batch":
			if len(started) != n || !slices.Equal(event.Agents, started) || event.Cost == nil || *event.Cost != n*argusFixturePrice {
				t.Fatal("incorrect ordered roster or native spend")
			}
			terminal = true
		default:
			t.Fatal("unexpected native or root result event")
		}
	}
	if scan.Err() != nil || !terminal || len(answers) != n || len(text) != n {
		t.Fatal("incomplete synthetic stream")
	}
	for i, id := range started {
		if !answers[id] || text[id] != argusReply(i) {
			t.Fatal("reply does not match its original task")
		}
	}
	argusWriteFixture(t, "ARGUS_BATCH_FIXTURE", out.Bytes())
}

func argusWriteFixture(t *testing.T, variable string, data []byte) {
	t.Helper()
	if name := os.Getenv(variable); name != "" {
		if !filepath.IsAbs(name) {
			t.Fatal("synthetic fixture requires an absolute path")
		}
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal("cannot create synthetic fixture")
		}
		_, err = file.Write(data)
		if closeErr := file.Close(); err != nil || closeErr != nil {
			t.Fatal("cannot write synthetic fixture")
		}
	}
}

func TestArgusBatchFailureHasNoTerminalResult(t *testing.T) {
	o, f, out, prompt := argusBatchFixture(t, 3)
	f.fail = true
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	err := RunArgusBatch(ctx, o, prompt)
	if err != nil || strings.Contains(out.String(), "argus_batch") || strings.Contains(out.String(), `"type":"result"`) {
		t.Fatal("failed child emitted a successful batch or root result")
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte{'\n'})
	var ledger struct {
		Type           string
		Agents, Failed []string
		Cost           *float64 `json:"cost_usd"`
	}
	if bytes.Count(out.Bytes(), []byte(`"type":"argus_partial"`)) != 1 ||
		json.Unmarshal(lines[len(lines)-1], &ledger) != nil || ledger.Type != "argus_partial" ||
		!slices.Equal(ledger.Agents, []string{"review-1", "review-2", "review-3"}) ||
		!slices.Equal(ledger.Failed, []string{"review-1"}) ||
		ledger.Cost == nil || *ledger.Cost != 2*argusFixturePrice ||
		bytes.Contains(lines[len(lines)-1], []byte("synthetic-private-provider-error")) {
		t.Fatal("partial batch lost its roster, failed assignment or native spend")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.invalid || f.calls != 3 || f.peak != 3 {
		t.Fatal("did not exercise concurrent child failure")
	}
	argusWriteFixture(t, "ARGUS_PARTIAL_FIXTURE", out.Bytes())
}

func TestArgusBatchLimits(t *testing.T) {
	o, f, out, prompt := argusBatchFixture(t, 2)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if RunArgusBatch(ctx, o, prompt) != errArgusBatch {
		t.Fatal("admitted a canceled batch")
	}
	for _, change := range []func(*Options){
		func(o *Options) { o.NoRecon = false },
		func(o *Options) { o.NoWeb = false },
		func(o *Options) { o.NoMCP = false },
		func(o *Options) { o.NoMemory = false },
		func(o *Options) { o.TrustProject = true },
		func(o *Options) { o.Mode = "" },
		func(o *Options) { o.Sink = nil },
		func(o *Options) { o.Allow = []string{"read"} },
		func(o *Options) { o.RoleModels = map[string]string{"fallback": o.Model} },
		func(o *Options) { o.AgentLimits.MaxDepth = 2 },
		func(o *Options) { o.AgentLimits.MaxConcurrent = 1 },
		func(o *Options) { o.AgentLimits.MaxConcurrent = 257 },
		func(o *Options) { o.AgentLimits.Models[0].Ref = "heimdallm/other/model" },
		func(o *Options) { o.AgentLimits.Models[0].Work = nil },
		func(o *Options) { o.Model = argusTestModel; o.AgentLimits.Models[0].Ref = o.Model },
		func(o *Options) { o.BudgetUSD = 0 },
		func(o *Options) { o.BudgetUSD = math.Inf(1) },
		func(o *Options) { o.BudgetUSD = math.NaN() },
	} {
		bad := o
		bad.AgentLimits.Models = slices.Clone(o.AgentLimits.Models)
		change(&bad)
		if RunArgusBatch(t.Context(), bad, prompt) == nil {
			t.Fatal("invalid batch options accepted")
		}
	}
	t.Setenv("ARGUS_RESTRICTED", "0")
	if RunArgusBatch(t.Context(), o, prompt) == nil || f.calls != 0 || out.Len() != 0 {
		t.Fatal("invalid options contacted a provider or emitted events")
	}
}

func TestArgusBatchFraming(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"tasks":[]}`, `{"tasks":["a","b"]}`, `{"tasks":[null]}`, `{"tasks":[" "]}`,
		`{"tasks":["a\u0000b"]}`, `{"tasks":["a"],"model":"other"}`, `{"tasks":["a"],"tasks":["b"]}`,
		`{"tasks":["a"]}{}`, "{\"tasks\":[\"\xff\"]}",
	} {
		if _, err := argusBatchTasks(argusFrame(t, []byte(body)), 1); err == nil {
			t.Fatal("invalid task data accepted")
		}
	}
	good := argusFrame(t, []byte(`{"tasks":["a"]}`))
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(good, argusBatchHeader))
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []string{
		"", argusBatchHeader, argusBatchHeader + "!", good + "\n", good[:len(good)-4],
		argusBatchHeader + base64.StdEncoding.EncodeToString(append(slices.Clone(data), data...)),
		argusBatchHeader + base64.StdEncoding.EncodeToString(append(slices.Clone(data), 0)),
	} {
		if _, err := argusBatchTasks(frame, 1); err == nil {
			t.Fatal("invalid transport accepted")
		}
	}
}

// A provider can finish a request before Sleipnir accepts the answer.
// Simulate a gateway returning leaked formatting, which triggers a second
// provider request in the same worker's single read-only assignment.
type argusCorrectionProvider struct {
	*argusBatchProvider
}

func (f argusCorrectionProvider) Do(ctx context.Context, r *provider.Request, on func(provider.Event)) (*provider.Response, error) {
	var i int
	fmt.Sscanf(r.Label, "review-%d", &i)

	answer := argusReply(i - 1)
	if r.Label == "review-10.1" {
		answer = "intermediate <|channel|> discarded"
	}
	on(provider.Event{Kind: provider.EvStart})
	on(provider.Event{Kind: provider.EvText, Text: answer})
	price := argusFixturePrice
	return &provider.Response{Model: argusFixtureModel, Stop: core.StopEnd, CostUSD: &price,
		Usage: core.Usage{InputTokens: 20, OutputTokens: 8},
		Turn:  core.Turn{Role: core.RoleAssistant, Blocks: []core.Block{core.Text(answer)}, Origin: core.OriginModel}}, nil
}
func TestArgusCorrection(t *testing.T) {
	o, f, out, prompt := argusBatchFixture(t, 128)
	o.Provider = argusCorrectionProvider{f}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	err := RunArgusBatch(ctx, o, prompt)
	argusWriteFixture(t, "ARGUS_CORRECT", out.Bytes())
	if bytes.Contains(out.Bytes(), []byte("intermediate")) || bytes.Count(out.Bytes(), []byte(`"type":"argus_turn"`)) != 129 ||
		bytes.Count(out.Bytes(), []byte(`"type":"argus_answer"`)) != 128 || !bytes.Contains(out.Bytes(), []byte(`"type":"argus_batch"`)) {
		t.Fatal("provider correction lost or duplicated answers")
	}
	if err != nil {
		t.Fatal(err)
	}
}
