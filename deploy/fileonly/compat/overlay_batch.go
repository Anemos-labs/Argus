//go:build ignore

package session

// Compiled only in the pinned file-only Sleipnir tree. A batch is a set of
// independent read-only assignments in one native session. No assignment or
// provider reply controls the roster, model, budget, or another child's task.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/anemos-labs/sleipnir/internal/core"
	"github.com/anemos-labs/sleipnir/internal/kv"
	"github.com/anemos-labs/sleipnir/internal/provider"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/anemos-labs/sleipnir/internal/acp"
	"github.com/anemos-labs/sleipnir/internal/tree"
)

const (
	argusBatchHeader = "ARGUS_BATCH_V1\n"
	argusMaxTasks    = 256
	argusMaxWire     = 8 << 20
	argusMaxExpanded = 40 << 20
)

var (
	errArgusBatch   = errors.New("Argus review batch unavailable or incomplete")
	argusBatchModel = regexp.MustCompile(`^heimdallm/[a-z0-9]+([._-][a-z0-9]+)*/[a-z0-9]+([._-][a-z0-9]+)*$`)
)

// Require exactly one gzip member and exactly one tasks field. Decode one
// task at a time to bound allocation even for a large array of short strings.
func argusBatchTasks(prompt string, count int) ([]string, error) {
	if count < 1 || count > argusMaxTasks || len(prompt) > argusMaxWire {
		return nil, errArgusBatch
	}
	payload, ok := strings.CutPrefix(prompt, argusBatchHeader)
	if !ok || strings.ContainsAny(payload, "\r\n") {
		return nil, errArgusBatch
	}
	compressed, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil {
		return nil, errArgusBatch
	}
	input := bytes.NewReader(compressed)
	z, err := gzip.NewReader(input)
	if err != nil {
		return nil, errArgusBatch
	}
	z.Multistream(false)
	data, err := io.ReadAll(io.LimitReader(z, argusMaxExpanded+1))
	if closeErr := z.Close(); err != nil || closeErr != nil || input.Len() != 0 ||
		len(data) > argusMaxExpanded || !utf8.Valid(data) {
		return nil, errArgusBatch
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	accept := func(want json.Token) bool {
		token, err := dec.Token()
		return err == nil && token == want
	}
	if !accept(json.Delim('{')) || !accept("tasks") || !accept(json.Delim('[')) {
		return nil, errArgusBatch
	}
	tasks := make([]string, count)
	for i := range tasks {
		if !dec.More() || dec.Decode(&tasks[i]) != nil ||
			strings.TrimSpace(tasks[i]) == "" || strings.ContainsRune(tasks[i], 0) {
			return nil, errArgusBatch
		}
	}
	if !accept(json.Delim(']')) || !accept(json.Delim('}')) {
		return nil, errArgusBatch
	}
	// Reject a second JSON value without allocating a trailing object tree.
	if _, err := dec.Token(); err != io.EOF {
		return nil, errArgusBatch
	}
	return tasks, nil
}

func argusBatchOptions(o Options) bool {
	mode, err := argusModeFor(o)
	l := o.AgentLimits
	sink, jsonMode := o.Sink.(*JSONSink)
	return err == nil && mode == argusDelegated && jsonMode && sink != nil &&
		len(o.Model) <= 200 && argusBatchModel.MatchString(o.Model) &&
		l.Review == tree.ReviewAny && l.MaxConcurrent <= argusMaxTasks && l.Models[0].MaxConcurrent == 0 &&
		l.FrontierAccess == "" && l.FrontierCalls == 0 && l.FrontierGuidance == "" &&
		o.BudgetUSD > 0 && !math.IsInf(o.BudgetUSD, 0) && o.Agents == nil &&
		len(o.Allow) == 0 && len(o.RoleModels) == 0 && len(o.MCPServers) == 0 &&
		!o.AutoFix && !o.AutoMerge && !o.TrainingLogs && !o.CaptureTokens && !o.Delegated &&
		!o.Interactive && !o.Sandbox.Enabled() && !o.Sandbox.Network && o.NewSink == nil && o.Wake == nil
}

// Validate the effective policy too. A disabled plugin, changed model
// policy, or service fallback must stop the batch before its first spawn.
func (s *Session) argusBatchReady(model string, count int) bool {
	if s.Tree == nil || s.argusMode != argusDelegated || s.Model.Plan || s.fallbackP != nil ||
		(s.modelRef != model && !(s.opts.Provider != nil && s.Model.ID == model)) {
		return false
	}
	for _, ref := range s.cfg.Models.Roles {
		if ref != "" {
			return false
		}
	}
	p := s.Tree.Policy()
	return p.Validate() == nil && !p.Off && !p.Frontier.On && p.Review == tree.ReviewAny &&
		p.MaxDepth == 1 && p.MaxChildren == count && p.MaxConcurrent == count && p.MaxTotal == count &&
		len(p.Models) == 1 && !p.Models[0].External() && p.Models[0].Ref == model &&
		p.Models[0].MaxConcurrent == 0 && slices.Equal(p.Models[0].Work, []string{tree.WorkReview})
}

// Share JSONSink's encoder and mutex with native child events. A child can
// start streaming before its parent's Spawn returns. The index in the
// started record and the ordered terminal roster are authoritative.
func (s *JSONSink) argusEmit(v map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.enc.Encode(v); err != nil {
		return errArgusBatch
	}
	return nil
}

// A provider response ends a request, not necessarily a worker. Sleipnir
// may correct chat markup or request another turn before accepting a report.
// Only Tree.Wait can authorize the final answer. Keep intermediate text and
// reasoning out of the pipe, and account each provider turn exactly once.
type argusSink struct {
	*JSONSink
	guard   sync.Mutex
	workers map[string]argusTurn
	invalid bool
}

type argusTurn struct {
	lastPulse time.Time
	answer    string
	rejected  bool
}

func (s *argusSink) Text(id, delta string) {
	if delta == "" {
		return
	}
	s.guard.Lock()
	defer s.guard.Unlock()
	w := s.workers[id]
	if time.Since(w.lastPulse) < 250*time.Millisecond {
		return
	}
	w.lastPulse = time.Now()
	s.workers[id] = w
	if s.argusEmit(map[string]any{"type": "argus_pulse", "agent": id}) != nil {
		s.invalid = true
	}
}
func (*argusSink) Thinking(string, string) {}
func (*argusSink) Reset(string)            {}
func (s *argusSink) Notice(_, _, message string) {
	if strings.Contains(strings.ToLower(message), "fallback model") {
		s.guard.Lock()
		s.invalid = true
		s.guard.Unlock()
	}
}
func (s *argusSink) Response(id string, r *provider.Response, _ float64) {
	s.guard.Lock()
	defer s.guard.Unlock()
	if r == nil || r.Stop == core.StopToolUse || len(r.Turn.ToolCalls()) != 0 {
		s.invalid = true
		return
	}
	w := s.workers[id]
	// A continuation suffix is not an independent answer.
	w.rejected = w.rejected || r.Stop != core.StopEnd || r.Usage.TotalInput() < 1 || r.Usage.OutputTokens < 1
	w.answer = ""
	if !w.rejected {
		text := strings.TrimSpace(kv.AnswerText(r.Turn))
		if len(text) <= 64<<10 && utf8.ValidString(text) {
			w.answer = text
		}
	}
	s.workers[id] = w
	if s.argusEmit(map[string]any{"type": "argus_turn", "agent": id, "usage": r.Usage}) != nil {
		s.invalid = true
	}
}

func (s *argusSink) finish(st tree.Status) (bool, error) {
	s.guard.Lock()
	defer s.guard.Unlock()
	w := s.workers[st.ID]
	if s.invalid {
		return false, errArgusBatch
	}
	if st.State != tree.StateIdle || st.Error != "" || st.Turns != 1 || st.Stop != acp.StopEndTurn ||
		w.rejected || w.answer == "" || w.answer != strings.TrimSpace(st.Report) {
		return false, nil
	}
	return true, s.argusEmit(map[string]any{"type": "argus_answer", "agent": st.ID, "text": w.answer})
}

// RunArgusBatch is the marker-only branch of cmdRun. No path calls Run
// on the root. The ordinary CLI's process-wide tree defaults stay intact.
func RunArgusBatch(ctx context.Context, o Options, prompt string) error {
	if ctx.Err() != nil || !argusBatchOptions(o) {
		return errArgusBatch
	}
	n := o.AgentLimits.MaxConcurrent
	tasks, err := argusBatchTasks(prompt, n)
	if err != nil || ctx.Err() != nil {
		return errArgusBatch
	}
	// AgentLimits.Apply supplies MaxConcurrent, MaxDepth, Review and the
	// fixed model. MaxChildren and MaxTotal belong to this session alone.
	o.Agents = &tree.Policy{MaxChildren: n, MaxTotal: n}
	o.Offline = true // no incidental provider catalogue lookups
	sink := &argusSink{JSONSink: o.Sink.(*JSONSink), workers: make(map[string]argusTurn, n)}
	o.Sink = sink
	s, err := New(ctx, o)
	if err != nil {
		return errArgusBatch
	}
	defer s.Close()
	if !s.argusBatchReady(o.Model, n) {
		return errArgusBatch
	}

	ids := make([]string, n)
	for i, task := range tasks {
		if ctx.Err() != nil {
			return errArgusBatch
		}
		child, err := s.Tree.Spawn(RootAgent, tree.SpawnRequest{
			Name: "review", Work: tree.WorkReview, Model: o.Model,
			Isolation: tree.IsoReadOnly, Context: tree.ContextFresh, Prompt: task,
		})
		if err != nil || child == nil {
			return errArgusBatch
		}
		ids[i] = child.ID
		if sink.argusEmit(map[string]any{"type": "argus_started", "agent": child.ID, "index": i}) != nil {
			return errArgusBatch
		}
	}
	// Wait on each child independently so a slow peer never delays the
	// live completion counters. The terminal roster stays in task order.
	type outcome struct {
		ok  bool
		err error
	}
	outcomes := make([]outcome, n)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			list, err := s.Tree.Wait(ctx, RootAgent, []string{id}, false)
			if err != nil || len(list) != 1 {
				outcomes[i].err = errArgusBatch
				return
			}
			st := list[0]
			if st.ID != id || st.Work != tree.WorkReview || st.Model != o.Model || st.Isolation != tree.IsoReadOnly ||
				st.Children != 0 || (st.State != tree.StateIdle && st.State != tree.StateFailed) {
				outcomes[i].err = errArgusBatch
				return
			}
			outcomes[i].ok, outcomes[i].err = sink.finish(st)
		}()
	}
	wg.Wait()
	var failed []string
	for i, r := range outcomes {
		if r.err != nil {
			return errArgusBatch
		}
		if !r.ok {
			failed = append(failed, ids[i])
		}
	}
	spend := s.Cost()
	if spend < 0 || math.IsNaN(spend) || math.IsInf(spend, 0) || s.Close() != nil || ctx.Err() != nil {
		return errArgusBatch
	}
	sink.guard.Lock()
	defer sink.guard.Unlock()
	if sink.invalid {
		return errArgusBatch
	}
	if len(failed) != 0 {
		return sink.argusEmit(map[string]any{"type": "argus_partial", "agents": ids, "failed": failed, "cost_usd": spend})
	}
	return sink.argusEmit(map[string]any{"type": "argus_batch", "agents": ids, "cost_usd": spend})
}
