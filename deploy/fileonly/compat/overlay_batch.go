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
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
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
	s, err := New(ctx, o)
	if err != nil {
		return errArgusBatch
	}
	defer s.Close()
	if !s.argusBatchReady(o.Model, n) {
		return errArgusBatch
	}
	sink := o.Sink.(*JSONSink)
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
	statuses, err := s.Tree.Wait(ctx, RootAgent, ids, false)
	if err != nil || ctx.Err() != nil || len(statuses) != n {
		return errArgusBatch
	}
	var failed []string
	for i, st := range statuses {
		// Untrusted routing, cancellation or a missing final state invalidates
		// the entire roster. An individual provider failure only invalidates
		// that assignment, even if it streamed text before failing.
		if st.ID != ids[i] || st.Work != tree.WorkReview || st.Model != o.Model ||
			st.Isolation != tree.IsoReadOnly || st.Children != 0 ||
			(st.State != tree.StateIdle && st.State != tree.StateFailed) {
			return errArgusBatch
		}
		if st.State != tree.StateIdle || st.Error != "" || st.Turns != 1 ||
			st.Stop != acp.StopEndTurn || strings.TrimSpace(st.Report) == "" {
			failed = append(failed, st.ID)
		}
	}
	spend := s.Cost()
	if spend < 0 || math.IsNaN(spend) || math.IsInf(spend, 0) || s.Close() != nil || ctx.Err() != nil {
		return errArgusBatch
	}
	if len(failed) != 0 {
		return sink.argusEmit(map[string]any{"type": "argus_partial", "agents": ids, "failed": failed, "cost_usd": spend})
	}
	return sink.argusEmit(map[string]any{"type": "argus_batch", "agents": ids, "cost_usd": spend})
}
