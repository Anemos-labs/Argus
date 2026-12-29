package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	errBatchFormat   = errors.New("invalid batch frame")
	errBatchOrder    = errors.New("unexpected batch event order")
	errBatchIdentity = errors.New("unexpected batch identity")
	errBatchProtocol = errors.New("unexpected batch record type")
	errBatchLedger   = errors.New("invalid task ledger")
	errBatchStop     = errors.New("unexpected response stop reason")
	errBatchUsage    = errors.New("invalid usage record")
	errBatchExit     = errors.New("worker exited before ledger")
)

// Child output can arrive before the parent has written argus_started.
// Presence means observed, true means the explicit start was also seen.
// Neither arrival order nor an agent's name determines its task index.
type batchEvidence struct {
	native bool
	turns  map[string]bool
	order  []string
	seen   map[string]bool
	// Discard all text from interrupted turns, including any continuation.
	discarded map[string]bool
	failed    map[string]bool
	ended     int
	missing   int
}

func newBatchEvidence(n int) *batchEvidence {
	return &batchEvidence{order: make([]string, n), seen: make(map[string]bool, n), discarded: make(map[string]bool)}
}

func (b *batchEvidence) ordered(answers map[string]string) []string {
	out := make([]string, len(b.order))
	for i, id := range b.order {
		out[i] = answers[id]
	}
	return out
}

// The pinned child sink has a narrower schema than an ordinary review.
// Reject tool events and fields, coordinator results, and unknown records.
type batchRecord struct {
	Type     string   `json:"type"`
	Agent    string   `json:"agent"`
	Index    *int     `json:"index"`
	Agents   []string `json:"agents"`
	Failed   []string `json:"failed"`
	CostUSD  *float64 `json:"cost_usd"`
	Model    string   `json:"model"`
	Text     string   `json:"text"`
	Message  string   `json:"message"`
	Level    string   `json:"level"`
	Stop     string   `json:"stop"`
	HitRatio float64  `json:"hit_ratio"`
	Usage    *struct {
		usage
		Reasoning int `json:"reasoning_tokens"`
	} `json:"usage"`
}

func (s *Stream) batchEvent(kind string, line []byte) {
	b := s.batch
	if b.native {
		switch kind {
		case "argus_started", "argus_pulse", "argus_turn", "argus_answer", "argus_failed", "argus_batch", "argus_partial":
		default:
			s.reject(errBatchProtocol)
			return
		}
	}
	partial := kind == "argus_partial"
	terminal := kind == "argus_batch" || partial
	var e batchRecord
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	// Stream.event already checked that the line is a single JSON value.
	if s.result || !utf8.Valid(line) || d.Decode(&e) != nil ||
		(e.Index != nil) != (kind == "argus_started") ||
		(e.Agents != nil) != terminal ||
		(e.CostUSD != nil) != terminal || (e.Failed != nil) != partial ||
		(e.Usage != nil) != (kind == "response" || kind == "argus_turn") ||
		e.Text != "" && kind != "text" && kind != "thinking" && kind != "argus_answer" ||
		e.Stop != "" && kind != "response" && !(kind == "argus_turn" && e.Stop == "max_tokens") ||
		e.HitRatio < 0 || e.HitRatio > 1 {
		s.reject(errBatchFormat)
		return
	}
	if e.Model != "" && e.Model != s.mixedModel && e.Model != strings.TrimPrefix(s.mixedModel, "heimdallm/") ||
		strings.Contains(strings.ToLower(e.Message), "fallback model") {
		s.reject(errDrift)
		return
	}
	if terminal {
		// Only an authenticated launcher session can finish the roster.
		// A partial ledger must identify every failed assignment explicitly.
		if *e.CostUSD < 0 || e.Agent != "" || !slices.Equal(e.Agents, b.order) || partial && len(e.Failed) == 0 {
			s.reject(errBatchLedger)
			return
		}
		failures := map[string]bool{}
		for _, id := range e.Failed {
			if !b.seen[id] || failures[id] {
				s.reject(errBatchLedger)
				return
			}
			failures[id] = true
		}
		for _, id := range b.order {
			_, ok := s.workers[id]
			// A native failure must appear once in progress and exactly once
			// in the final roster. Never let a ledger replace a completed vote.
			if !b.seen[id] || b.native && failures[id] != b.failed[id] ||
				!ok && !failures[id] && (b.native || !b.discarded[id]) {
				s.reject(errBatchLedger)
				return
			}
			if failures[id] || b.discarded[id] {
				delete(s.workers, id)
				b.missing++
			}
		}
		s.stats.Workers = len(s.workers)
		s.stats.CostUSD, s.result = *e.CostUSD, true
		return
	}
	// Session setup can emit a notice before any child exists.
	if kind == "notice" && (e.Agent == "" || e.Agent == "main") {
		return
	}
	if e.Agent == "main" || !workerID.MatchString(e.Agent) {
		s.reject(errBatchIdentity)
		return
	}
	started, observed := b.seen[e.Agent]
	if !observed {
		if len(b.seen) >= len(b.order) {
			s.reject(errBatchIdentity)
			return
		}
		b.seen[e.Agent] = false
	}
	if kind == "argus_started" {
		if started || *e.Index < 0 || *e.Index >= len(b.order) || b.order[*e.Index] != "" {
			s.reject(errBatchIdentity)
			return
		}
		b.seen[e.Agent], b.order[*e.Index] = true, e.Agent
		if s.Progress != nil {
			s.activity.Events++
			s.agentEvent(e.Agent)
			s.emitActivity()
		}
		return
	}
	if kind == "notice" {
		return
	}
	if _, replied := s.workers[e.Agent]; replied || b.failed[e.Agent] {
		s.reject(errBatchOrder)
		return
	}
	switch kind {
	case "argus_failed":
		if b.failed == nil {
			b.failed = make(map[string]bool)
		}
		b.failed[e.Agent] = true
		b.discarded[e.Agent] = true
		b.ended++
		if s.Progress != nil {
			s.activity.Events++
			s.emitActivity()
		}
	case "argus_pulse":
		s.textActivity(e.Agent)
	case "argus_turn":
		u := e.Usage.usage
		if !u.valid() || e.Usage.Reasoning < 0 || e.Usage.Reasoning > u.Output || s.stats.ProviderTurns == math.MaxInt {
			s.reject(errBatchUsage)
			return
		}
		s.addUsage(u)
		if s.err != nil {
			return
		}
		// Both subsets are bounded by their validated totals.
		s.stats.ProviderTurns++
		s.stats.ReasoningTokens += e.Usage.Reasoning
		if e.Stop == "max_tokens" {
			s.stats.Cutoffs++
			b.discarded[e.Agent] = true
		}
		if b.turns == nil {
			b.turns = make(map[string]bool)
		}
		b.turns[e.Agent] = true
		if u.inputTokens() < 1 || u.Output < 1 {
			b.discarded[e.Agent] = true
		}
		s.responseActivity(e.Agent, false, u)
	case "argus_answer":
		if !b.turns[e.Agent] || b.discarded[e.Agent] || len(e.Text) > answerSize || strings.TrimSpace(e.Text) == "" {
			s.reject(errBatchOrder)
			return
		}
		a := s.answer(e.Agent)
		if a == nil || a.hasText {
			s.reject(errBatchOrder)
			return
		}
		a.append(e.Text)
		a.commit()
		if s.workers == nil {
			s.workers = make(map[string]struct{}, len(b.order))
		}
		s.workers[e.Agent] = struct{}{}
		s.stats.Workers = len(s.workers)
		s.stats.Steps++
		if s.Progress != nil {
			if agent := s.agentEvent(e.Agent); agent != nil {
				agent.Replied = true
			}
			s.activity.Events++
			s.activity.Workers = s.stats.Workers
			s.emitActivity()
		}
	case "thinking":
		// Never save notices or private reasoning.
	case "reset":
		if a := s.answers[e.Agent]; a != nil {
			a.reset()
		}
	case "text":
		if e.Text != "" {
			a := s.answer(e.Agent)
			if a == nil {
				s.reject(errStream)
				return
			}
			a.append(e.Text)
			s.textActivity(e.Agent)
		}
	case "response":
		u := e.Usage.usage
		if !u.valid() || e.Usage.Reasoning < 0 {
			s.reject(errBatchUsage)
			return
		}
		s.addUsage(u)
		a := s.answers[e.Agent]
		if s.err != nil || e.Stop != "" && e.Stop != "end_turn" && e.Stop != "max_tokens" && e.Stop != "pause_turn" && e.Stop != "other" {
			s.reject(errBatchStop)
			return
		}
		// Sleipnir may continue after max_tokens. Account every turn but
		// never treat a suffix as a complete, independent review.
		if b.discarded[e.Agent] || u.inputTokens() < 1 || u.Output < 1 || (e.Stop != "" && e.Stop != "end_turn") || a == nil || !a.hasText || a.overflow {
			b.discarded[e.Agent] = true
			if a != nil {
				a.reset()
			}
			s.responseActivity(e.Agent, false, u)
			return
		}
		a.commit()
		if s.workers == nil {
			s.workers = make(map[string]struct{}, len(b.order))
		}
		s.workers[e.Agent] = struct{}{}
		s.stats.Workers = len(s.workers)
		s.stats.Steps++
		s.responseActivity(e.Agent, true, u)
	default:
		s.reject(errStream)
	}
}
