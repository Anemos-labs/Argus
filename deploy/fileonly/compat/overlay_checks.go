//go:build ignore

package session

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/sleipnir/internal/core"
	"github.com/anemos-labs/sleipnir/internal/cost"
	"github.com/anemos-labs/sleipnir/internal/perm"
	"github.com/anemos-labs/sleipnir/internal/provider"
	"github.com/anemos-labs/sleipnir/internal/provider/openaichat"
	"github.com/anemos-labs/sleipnir/internal/provider/openairesp"
	"github.com/anemos-labs/sleipnir/internal/tools"
	"github.com/anemos-labs/sleipnir/internal/tree"
)

// All replies are synthetic. The transport is replaced with this in-memory
// implementation. Build below only serializes JSON and never sends a request.
const argusTestModel = "chatgpt/gpt-6.3-astra"

type argusFixture struct {
	mu       sync.Mutex
	requests [][]core.ToolSpec
}

func (*argusFixture) Profile() provider.Profile { return provider.Profile{Name: "fixture"} }
func (f *argusFixture) Do(_ context.Context, req *provider.Request, _ func(provider.Event)) (*provider.Response, error) {
	if req.Prompt == nil {
		return nil, errors.New("missing fixture prompt")
	}
	f.mu.Lock()
	f.requests = append(f.requests, slices.Clone(req.Prompt.Tools))
	f.mu.Unlock()
	return &provider.Response{
		Model: argusTestModel, Stop: core.StopEnd,
		Turn: core.Turn{Role: core.RoleAssistant, Blocks: []core.Block{core.Text("synthetic reviewer response")}, Origin: core.OriginModel},
	}, nil
}

func argusTestOptions(panel bool) Options {
	limits := AgentLimits{Off: true}
	if !panel {
		limits = AgentLimits{MaxConcurrent: 8, MaxDepth: 1, Review: tree.ReviewAny,
			Models: []tree.ModelRule{{Ref: argusTestModel, Work: []string{tree.WorkReview}}}}
	}
	return Options{Model: argusTestModel, Mode: perm.ModePlan, Git: perm.GitLocal,
		NoRecon: true, NoWeb: true, NoMCP: true, NoMemory: true, Unattended: true,
		AgentLimits: limits, Offline: true, ShellEnv: []string{"PATH=/nonexistent"},
		Params: core.Params{Effort: "medium"}}
}

func argusTestSession(t *testing.T, panel, restricted bool) (*Session, *argusFixture) {
	t.Helper()
	t.Setenv("ARGUS_RESTRICTED", "1")
	if !restricted {
		if err := os.Unsetenv("ARGUS_RESTRICTED"); err != nil {
			t.Fatal(err)
		}
	}
	o := argusTestOptions(panel)
	o.Home = t.TempDir()
	o.Cwd = t.TempDir()
	o.Root = o.Cwd
	o.Dir = t.TempDir()
	t.Setenv("HOME", o.Home)
	t.Setenv("PATH", "/nonexistent")
	t.Setenv("SLEIPNIR_HOME", filepath.Join(o.Home, "state"))
	fixture := new(argusFixture)
	o.Provider = fixture
	m := cost.Fallback(argusTestModel)
	o.ModelInfo = &m
	s, err := New(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, fixture
}

func TestArgusRestrictedSelection(t *testing.T) {
	t.Setenv("ARGUS_RESTRICTED", "1")
	for _, tc := range []struct {
		panel bool
		want  argusToolMode
	}{{true, argusPanel}, {false, argusDelegated}} {
		if got, err := argusModeFor(argusTestOptions(tc.panel)); err != nil || got != tc.want {
			t.Fatalf("selection %v %v", got, err)
		}
	}
	for _, change := range []func(*Options){
		func(o *Options) { o.NoRecon = false }, func(o *Options) { o.NoWeb = false }, func(o *Options) { o.NoMemory = false },
		func(o *Options) { o.NoMCP = false }, func(o *Options) { o.Mode = perm.ModeDefault }, func(o *Options) { o.Git = "other" },
		func(o *Options) { o.Resume = "old" }, func(o *Options) { o.TrustProject = true }, func(o *Options) { o.Unattended = false },
		func(o *Options) { o.AgentLimits.MaxDepth = 2 }, func(o *Options) { o.AgentLimits.MaxConcurrent = 0 },
		func(o *Options) { o.AgentLimits.Models[0].Ref = "other" }, func(o *Options) { o.AgentLimits.Models[0].Work = nil },
		func(o *Options) { o.Model = tree.ExternalPrefix + "fixture"; o.AgentLimits.Models[0].Ref = o.Model },
		func(o *Options) { o.AgentLimits.Models = append(o.AgentLimits.Models, o.AgentLimits.Models[0]) },
		func(o *Options) { o.AgentLimits.Frontier = true }, func(o *Options) { o.AgentLimits.Off = true },
	} {
		o := argusTestOptions(false)
		change(&o)
		if _, err := argusModeFor(o); err == nil {
			t.Fatal("invalid restricted options admitted")
		}
	}
	for _, value := range []string{"", "0", "true", "1 "} {
		t.Setenv("ARGUS_RESTRICTED", value)
		if _, err := argusModeFor(argusTestOptions(true)); err == nil {
			t.Fatal("unexpected marker admitted")
		}
	}
}

func argusCheckWire(t *testing.T, specs []core.ToolSpec, delegate bool) {
	t.Helper()
	if delegate {
		if len(specs) != 1 || specs[0].Name != tree.ToolName {
			t.Fatal("expected coordinator-only schema")
		}
	} else if len(specs) != 0 {
		t.Fatal("unexpected model tools")
	}
	prompt := core.Prompt{Model: argusTestModel, Tools: specs, Params: core.Params{Effort: "medium"},
		Messages: []core.Message{{Role: core.RoleUser, Blocks: []core.Block{core.Text("synthetic evidence")}}}}
	for _, api := range []string{"plan", "responses", "chat"} {
		var body []byte
		var err error
		if api == "chat" {
			body, err = openaichat.Build(&prompt, openaichat.Options{}, true)
		} else {
			body, err = openairesp.Build(&prompt, openairesp.Options{Plan: api == "plan"}, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		raw, present := doc["tools"]
		if !delegate {
			if present {
				t.Fatalf("%s exposed an unexpected tools field", api)
			}
			continue
		}
		var tools []struct {
			Name     string
			Function struct{ Name string }
			Tools    []struct{ Name string }
		}
		if err := json.Unmarshal(raw, &tools); err != nil || len(tools) != 1 {
			t.Fatalf("%s expected a single tool", api)
		}
		name := tools[0].Name
		if api == "plan" {
			if len(tools[0].Tools) != 1 {
				t.Fatal("unexpected namespace size")
			}
			name = tools[0].Tools[0].Name
		} else if api == "chat" {
			name = tools[0].Function.Name
		}
		if name != tree.ToolName {
			t.Fatalf("%s unexpected tool", api)
		}
	}
}

func TestArgusOrdinaryPreserved(t *testing.T) {
	s, _ := argusTestSession(t, true, false)
	for _, name := range []string{"read", "compact", "agent", "tools"} {
		if _, ok := s.Registry.Get(name); !ok {
			t.Errorf("ordinary session lost %s", name)
		}
	}
	if len(s.Agent.Stack().Tools) != len(s.Specs) {
		t.Fatal("ordinary agent registry drift")
	}
}

func TestArgusPanelHasNoTools(t *testing.T) {
	s, f := argusTestSession(t, true, true)
	if len(s.Registry.Names()) != 0 || len(s.Specs) != 0 || len(s.groupsHeld) != 0 {
		t.Fatal("panel registered tools")
	}
	s.syncToolsTo(s.Agent, []core.ToolSpec{{Name: "synthetic"}}, 99, "fixture")
	argusCheckWire(t, s.Agent.Stack().Tools, false)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := s.Agent.Run(ctx, "synthetic review"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		t.Fatal("no synthetic panel turn")
	}
	for _, specs := range f.requests {
		argusCheckWire(t, specs, false)
	}
}

func TestArgusInternalReview(t *testing.T) {
	s, f := argusTestSession(t, false, true)
	if !slices.Equal(s.Registry.Names(), []string{tree.ToolName}) || len(s.groupsHeld) != 0 {
		t.Fatal("unexpected coordinator tools")
	}
	d, ok := s.Registry.Get(tree.ToolName)
	if !ok {
		t.Fatal("missing delegation tool")
	}
	argusCheckWire(t, s.Agent.Stack().Tools, true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := s.Agent.Run(ctx, "synthetic coordinator turn"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	rootTurns := f.requests
	f.requests = nil
	f.mu.Unlock()
	if len(rootTurns) == 0 {
		t.Fatal("missing coordinator turn")
	}
	for _, specs := range rootTurns {
		argusCheckWire(t, specs, true)
	}
	call := func(input string) *tools.Result {
		t.Helper()
		result, err := d.Run(ctx, &tools.Call{Name: tree.ToolName, Env: &tools.Env{Agent: RootAgent}, Input: json.RawMessage(input)})
		if err != nil || result == nil || result.IsError {
			t.Fatalf("internal review action failed: %v %#v", err, result)
		}
		return result
	}
	started := call(`{"action":"spawn","name":"sample","work":"review","prompt":"synthetic evidence"}`)
	id, ok := started.Meta["id"].(string)
	if !ok || id == "" {
		t.Fatal("missing reviewer id")
	}
	wait := func() {
		t.Helper()
		got := call(`{"action":"wait","timeout_sec":4}`)
		if !strings.Contains(got.Text, "synthetic reviewer response") {
			t.Fatalf("missing reviewer response: %s", got.Text)
		}
	}
	wait()
	st := s.Tree.Status(RootAgent, []string{id}, false)
	if len(st) != 1 || st[0].Work != tree.WorkReview || st[0].Isolation != tree.IsoReadOnly {
		t.Fatal("unexpected reviewer role or isolation")
	}
	child := s.Tree.AgentOf(id)
	if child == nil {
		t.Fatal("missing child")
	}
	s.syncToolsTo(child, s.Specs, 100, "reattach")
	s.syncToolsAll([]core.ToolSpec{{Name: "synthetic"}}, 101, "fixture")
	argusCheckWire(t, s.Agent.Stack().Tools, true)
	argusCheckWire(t, child.Stack().Tools, false)
	if !strings.Contains(call(`{"action":"status"}`).Text, id) {
		t.Fatal("status missing child")
	}
	followup, _ := json.Marshal(argusAction{Action: "send", ID: id, Prompt: "confirm the synthetic result"})
	call(string(followup))
	wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) < 2 {
		t.Fatal("missing child confirmation turn")
	}
	for _, specs := range f.requests {
		argusCheckWire(t, specs, false)
	}
}

type argusRecordingTool struct{ calls []argusAction }

func (*argusRecordingTool) Spec() core.ToolSpec { return core.ToolSpec{Name: tree.ToolName} }
func (d *argusRecordingTool) Run(_ context.Context, c *tools.Call) (*tools.Result, error) {
	var a argusAction
	if err := json.Unmarshal(c.Input, &a); err != nil {
		return nil, err
	}
	d.calls = append(d.calls, a)
	return &tools.Result{Text: "ok"}, nil
}

func TestArgusCoordinationContract(t *testing.T) {
	next := new(argusRecordingTool)
	d := argusDelegate{next: next}
	spec := d.Spec()
	var schema struct {
		AdditionalProperties bool
		Properties           map[string]struct{ Enum []string }
	}
	if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if spec.Name != tree.ToolName || !spec.NoTreeWrites || schema.AdditionalProperties || !slices.Equal(schema.Properties["action"].Enum, []string{"spawn", "send", "wait", "status", "cancel", "close"}) {
		t.Fatal("wrong coordination schema")
	}
	for _, key := range []string{"model", "definition", "sync", "discard", "manual_merge", "vision"} {
		if _, found := schema.Properties[key]; found {
			t.Fatalf("unexpected property %s", key)
		}
	}
	call := func(who, input string, want bool) {
		t.Helper()
		c := &tools.Call{Name: tree.ToolName, Env: &tools.Env{Agent: who}, Input: json.RawMessage(input)}
		before := len(next.calls)
		out, err := d.Run(t.Context(), c)
		if err != nil || out == nil || out.IsError == want || (len(next.calls) > before) != want || string(c.Input) != input {
			t.Fatalf("unexpected coordinator result for fixture %s", input)
		}
	}
	for _, input := range []string{
		`{"action":"spawn","prompt":"first review"}`,
		`{"action":"spawn","name":"reader","work":"review","isolation":"readonly","context":"fresh","brief":"second review"}`,
		`{"action":"status","ids":["reader","other"]}`,
		`{"action":"wait","any":true,"timeout_sec":60}`,
		`{"action":"send","id":"reader","prompt":"please confirm"}`,
		`{"action":"cancel","ids":["reader","other"]}`,
		`{"action":"close","id":"reader"}`,
	} {
		call(RootAgent, input, true)
	}
	for _, got := range next.calls[:2] {
		if got.Work != tree.WorkReview || got.Isolation != tree.IsoReadOnly || got.Context != "fresh" {
			t.Fatal("unexpected spawn defaults")
		}
	}
	for _, input := range []string{
		`{}`, `{"action":"ask"}`, `{"action":"merge"}`, `{"action":"status"} {}`,
		`{"action":"spawn","work":"docs","prompt":"sample"}`,
		`{"action":"spawn","isolation":"shared","prompt":"sample"}`,
		`{"action":"spawn","context":"fork","prompt":"sample"}`,
		`{"action":"spawn","prompt":"sample","model":"other"}`,
		`{"action":"spawn","definition":"other","prompt":"sample"}`,
		`{"action":"wait","timeout_sec":1801}`, `{"action":"send","prompt":"sample"}`,
		`{"action":"send","id":"reader","prompt":"sample","sync":true}`,
		`{"action":"close","id":"reader","discard":true}`,
	} {
		call(RootAgent, input, false)
	}
	call("reader", `{"action":"status"}`, false)
}
