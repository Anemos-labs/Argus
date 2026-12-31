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

	"github.com/anemos-labs/sleipnir/internal/agent"
	"github.com/anemos-labs/sleipnir/internal/config"
	"github.com/anemos-labs/sleipnir/internal/core"
	"github.com/anemos-labs/sleipnir/internal/cost"
	"github.com/anemos-labs/sleipnir/internal/kv"
	"github.com/anemos-labs/sleipnir/internal/provider"
	"github.com/anemos-labs/sleipnir/internal/provider/openaichat"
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
		r.Prompt != nil && r.Prompt.Model == argusFixtureModel && len(r.Prompt.Tools) == 0 &&
		len(r.Prompt.System) == 1 && r.Prompt.System[0].Text == argusBatchRules && len(argusBatchRules) < 1024 &&
		r.Prompt.Params.MaxTokens == 4096 && r.Prompt.Params.Thinking == "off"
	if valid {
		var msg strings.Builder
		for _, m := range r.Prompt.Messages {
			for _, b := range m.Blocks {
				msg.WriteString(b.Text)
			}
		}
		own := argusAssignment(i - 1)
		// This synthetic fixture has only a short child card and its task.
		valid = msg.Len() < 1024 && strings.Count(msg.String(), own) == 1 &&
			!strings.Contains(msg.String(), "<shared-context>") && !strings.Contains(msg.String(), "<role-context>") &&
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

// The release fixture streams a correction within a single call. Only
// the final answer crosses the pipe, even when earlier deltas look complete.
type argusCorrectionProvider struct {
	*argusBatchProvider
}

func (f argusCorrectionProvider) Do(ctx context.Context, r *provider.Request, on func(provider.Event)) (*provider.Response, error) {
	if r.Label == "review-10.1" {
		on(provider.Event{Kind: provider.EvText, Text: "intermediate <|channel|> discarded"})
		on(provider.Event{Kind: provider.EvReset})
	}
	response, err := f.argusBatchProvider.Do(ctx, r, on)
	if err == nil {
		response.Usage.CacheReadTokens = 0
	}
	return response, err
}

func TestArgusCorrection(t *testing.T) {
	o, f, out, prompt := argusBatchFixture(t, 128)
	o.Provider = argusCorrectionProvider{f}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	if err := RunArgusBatch(ctx, o, prompt); err != nil {
		t.Fatal(err)
	}
	if f.calls != 128 || bytes.Contains(out.Bytes(), []byte("intermediate")) ||
		bytes.Count(out.Bytes(), []byte(`"type":"argus_turn"`)) != 128 ||
		bytes.Count(out.Bytes(), []byte(`"type":"argus_answer"`)) != 128 ||
		!bytes.Contains(out.Bytes(), []byte(`"type":"argus_batch"`)) {
		t.Fatal("provider correction lost or duplicated answers")
	}
	argusWriteFixture(t, "ARGUS_CORRECT", out.Bytes())
}

type argusTruncationProvider struct{ *argusBatchProvider }

func (f argusTruncationProvider) EffortLevels(string) ([]string, bool) {
	return []string{"none", "low"}, true
}
func (f argusTruncationProvider) Do(ctx context.Context, r *provider.Request, on func(provider.Event)) (*provider.Response, error) {
	response, err := f.argusBatchProvider.Do(ctx, r, on)
	if err != nil {
		return nil, err
	}
	if r.Prompt.Params.Effort != "none" {
		return nil, errors.New("supported effort missing")
	}
	switch r.Label {
	case "review-1.1":
		response.Stop = core.StopMaxTokens
		response.Usage.OutputTokens = argusOutputLimit
		response.Usage.ReasoningTokens = argusOutputLimit - 4
	case "review-2.1":
		response.Usage.OutputTokens = argusOutputLimit + 1
	}
	return response, nil
}

func TestArgusBatchOneGenerationPerAssignment(t *testing.T) {
	o, f, out, prompt := argusBatchFixture(t, 3)
	o.Provider = argusTruncationProvider{f}
	// Session defaults cannot re-enable extra turns or raise the output cap.
	o.MaxSteps, o.FixedSteps = 100, false
	o.Params = core.Params{MaxTokens: 64000, Effort: "high"}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := RunArgusBatch(ctx, o, prompt); err != nil {
		t.Fatal(err)
	}
	if f.invalid || f.calls != 3 || bytes.Count(out.Bytes(), []byte(`"type":"argus_turn"`)) != 3 ||
		bytes.Count(out.Bytes(), []byte(`"stop":"max_tokens"`)) != 2 ||
		bytes.Count(out.Bytes(), []byte(`"type":"argus_answer"`)) != 1 ||
		!bytes.Contains(out.Bytes(), []byte(`"reasoning_tokens":4092`)) ||
		!bytes.Contains(out.Bytes(), []byte(`"failed":["review-1","review-2"]`)) ||
		!bytes.Contains(out.Bytes(), []byte(`"type":"argus_partial"`)) {
		t.Fatal("cutoff lost usage, got retried, or became a vote")
	}
	argusWriteFixture(t, "ARGUS_CUTOFF_FIXTURE", out.Bytes())
}

func TestArgusBatchBlocksDuplicateTransportCalls(t *testing.T) {
	f := &argusBatchProvider{n: 1, fail: true, seen: map[int]bool{}, ready: make(chan struct{})}
	once := &argusSingleRequest{Provider: f, label: "review-1.1"}
	req := &provider.Request{Label: "review-1.1", Prompt: &core.Prompt{
		Model: argusFixtureModel, Params: core.Params{MaxTokens: 4096, Thinking: "off"},
		System:   []core.Block{core.Text(argusBatchRules)},
		Messages: []core.Message{{Blocks: []core.Block{core.Text(argusAssignment(0))}}},
	}}
	for range 2 {
		if _, err := once.Do(t.Context(), req, func(provider.Event) {}); err != errArgusBatch {
			t.Fatal("failed request not blocked or private error propagated")
		}
	}
	if f.calls != 1 || f.invalid {
		t.Fatal("unexpected provider interaction")
	}
}

func TestArgusBatchPromptScope(t *testing.T) {
	instructions := kv.Segment{Key: "instructions", Text: "synthetic operator instruction"}
	cfg := agent.Config{
		ID: "review-1", Provider: &argusBatchProvider{}, MaxSteps: 1,
		Params: core.Params{MaxTokens: argusOutputLimit},
		Const:  kv.NewLayer("const", kv.KindConst, 1, []kv.Segment{{Text: "original system"}}),
		Shared: kv.NewLayer("shared", kv.KindShared, 1, []kv.Segment{{Key: "runtime", Text: "machine"}, instructions}),
		RoleL:  roleLayer,
	}
	s := &Session{argusMode: argusDelegated, opts: Options{Sink: &argusSink{}}}
	build := func(id string) kv.Stack {
		t.Helper()
		cfg.ID = id
		a, err := s.argusNewAgent(nil, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		return a.Stack()
	}
	child := build("review-1")
	if child.Const.Text() != argusBatchRules || !child.RoleL.Empty() ||
		child.Shared.Text() != cfg.Shared.With([]kv.Segment{instructions}).Text() {
		t.Fatal("reviewer lost operator instructions or inherited coordinator context")
	}
	checkOriginal := func(st kv.Stack) {
		t.Helper()
		if st.Const != cfg.Const || st.Shared != cfg.Shared || st.RoleL != cfg.RoleL || len(st.Shared.Segments) != 2 {
			t.Fatal("batch rules escaped the restricted review child")
		}
	}
	checkOriginal(build(RootAgent))
	s.opts.Sink = NewJSONSink(&bytes.Buffer{})
	checkOriginal(build("review-2"))
}

func TestArgusBatchDirectResponseScope(t *testing.T) {
	for model, want := range map[string]bool{
		"heimdallm/qwen/qwen4-example":     true,
		"heimdallm/tencent/hy4-flash":      true,
		"heimdallm/tencent/hy4-flash-next": false,
		"heimdallm/tencent/hy4":            false,
		"other/tencent/hy4-flash":          false,
		"heimdallm/qwen/qwen40":            false,
	} {
		if argusDirectResponse(model) != want {
			t.Errorf("wrong effort override for %s", model)
		}
	}
	if argusQwen4("heimdallm/tencent/hy4-flash") {
		t.Fatal("unexpected JSON override")
	}
}

func TestArgusBatchQwenWireScope(t *testing.T) {
	ref := ModelRef{Provider: "heimdallm", Model: "qwen/qwen4-example"}
	original := &config.Config{}
	s := &Session{argusMode: argusDelegated, cfg: original, opts: Options{Sink: &argusSink{}, Model: ref.String()}}
	configured := s.argusProviderConfig(ref)
	before, _ := lookupProvider(original, ref.Provider)
	after, ok := lookupProvider(configured, ref.Provider)
	if !ok || configured == original || original.Providers != nil ||
		before.BaseURL != after.BaseURL || before.APIKeyEnv != after.APIKeyEnv ||
		len(extraBodyFor(before, ref.Model)) != 0 || len(extraBodyFor(after, "qwen/qwen3")) != 0 {
		t.Fatal("provider configuration leaked to unrelated context")
	}
	prompt := &core.Prompt{Model: ref.Model, Params: core.Params{MaxTokens: argusOutputLimit, Effort: "none"}}
	raw, err := openaichat.Build(prompt, openaichat.Options{ReasoningEffortField: "reasoning_effort", ExtraBody: extraBodyFor(after, ref.Model)}, true)
	var request struct {
		Max    int    `json:"max_tokens"`
		Effort string `json:"reasoning_effort"`
		Format struct {
			Type string `json:"type"`
		} `json:"response_format"`
	}
	if err != nil || json.Unmarshal(raw, &request) != nil || request.Max != 4096 || request.Effort != "none" || request.Format.Type != "json_object" {
		t.Fatal("missing bounded JSON generation settings")
	}
	for _, other := range []ModelRef{{Provider: "other", Model: ref.Model}, {Provider: "heimdallm", Model: "qwen/qwen40"}, {Provider: "heimdallm", Model: "qwen/qwen3"}} {
		s.opts.Model = other.String()
		if s.argusProviderConfig(other) != original {
			t.Fatal("changed unrelated model settings")
		}
	}
	s.opts.Model = ref.String()
	s.opts.Sink = NewJSONSink(&bytes.Buffer{})
	if s.argusProviderConfig(ref) != original {
		t.Fatal("changed a delegated review")
	}
}

// Hold the first assignment until the (capacity+1)th starts. A scheduler
// that waits for the entire first wave will time out here.
type argusRolling struct {
	*argusBatchProvider
	replaced chan struct{}
}

func (f *argusRolling) Do(ctx context.Context, r *provider.Request, on func(provider.Event)) (*provider.Response, error) {
	var n int
	fmt.Sscanf(r.Label, "review-%d", &n)
	f.mu.Lock()
	f.active++
	f.calls++
	f.peak = max(f.peak, f.active)
	if f.active == 128 {
		select {
		case <-f.ready:
		default:
			close(f.ready)
		}
	}
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.active--; f.mu.Unlock() }()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-f.ready:
	}
	if n == 1 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-f.replaced:
		}
	}
	if n == 129 {
		close(f.replaced)
	}
	answer := argusReply(n - 1)
	on(provider.Event{Kind: provider.EvText, Text: answer})
	price := argusFixturePrice
	return &provider.Response{Model: argusFixtureModel, Stop: core.StopEnd, CostUSD: &price, Usage: core.Usage{InputTokens: 20, OutputTokens: 8}, Turn: core.Turn{Role: core.RoleAssistant, Blocks: []core.Block{core.Text(answer)}, Origin: core.OriginModel}}, nil
}
func TestArgusRollingQueue(t *testing.T) {
	o, f, out, prompt := argusBatchFixture(t, 320)
	o.AgentLimits.MaxConcurrent = 128
	o.Provider = &argusRolling{f, make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	prompt = argusBatchHeader + "320\n" + strings.TrimPrefix(prompt, argusBatchHeader)
	if err := RunArgusBatch(ctx, o, prompt); err != nil {
		t.Fatal(err)
	}
	if f.calls != 320 || f.peak != 128 || !bytes.Contains(out.Bytes(), []byte(`"type":"argus_batch"`)) {
		t.Fatalf("calls %d peak %d", f.calls, f.peak)
	}
}
