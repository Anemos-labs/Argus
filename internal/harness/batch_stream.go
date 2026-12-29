package harness

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// Child output can arrive before the parent has written argus_started.
// Presence means observed, true means the explicit start was also seen.
// Neither arrival order nor an agent's name determines its task index.
type batchEvidence struct {
	order []string
	seen  map[string]bool
}

func newBatchEvidence(n int) *batchEvidence {
	return &batchEvidence{order: make([]string, n), seen: make(map[string]bool, n)}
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
	var e batchRecord
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	// Stream.event already checked that the line is a single JSON value.
	if s.result || !utf8.Valid(line) || d.Decode(&e) != nil ||
		(e.Index != nil) != (kind == "argus_started") ||
		(e.Agents != nil) != (kind == "argus_batch") ||
		(e.CostUSD != nil) != (kind == "argus_batch") ||
		(e.Usage != nil) != (kind == "response") ||
		e.Text != "" && kind != "text" && kind != "thinking" ||
		e.Stop != "" && kind != "response" || e.HitRatio < 0 || e.HitRatio > 1 {
		s.reject(errStream)
		return
	}
	if e.Model != "" && e.Model != s.mixedModel && e.Model != strings.TrimPrefix(s.mixedModel, "heimdallm/") ||
		strings.Contains(strings.ToLower(e.Message), "fallback model") {
		s.reject(errDrift)
		return
	}
	if kind == "argus_batch" {
		// Only this terminal ledger accounts for the session-wide cost.
		if *e.CostUSD < 0 || e.Agent != "" || !slices.Equal(e.Agents, b.order) ||
			len(s.workers) != len(b.order) {
			s.reject(errStream)
			return
		}
		for _, id := range b.order {
			if !b.seen[id] {
				s.reject(errStream)
				return
			}
		}
		s.stats.CostUSD, s.result = *e.CostUSD, true
		return
	}
	// Session setup can emit a notice before any child exists.
	if kind == "notice" && (e.Agent == "" || e.Agent == "main") {
		return
	}
	if e.Agent == "main" || !workerID.MatchString(e.Agent) {
		s.reject(errStream)
		return
	}
	started, observed := b.seen[e.Agent]
	if !observed {
		if len(b.seen) >= len(b.order) {
			s.reject(errStream)
			return
		}
		b.seen[e.Agent] = false
	}
	if kind == "argus_started" {
		if started || *e.Index < 0 || *e.Index >= len(b.order) || b.order[*e.Index] != "" {
			s.reject(errStream)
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
	if _, replied := s.workers[e.Agent]; replied {
		s.reject(errStream)
		return
	}
	switch kind {
	case "notice", "thinking":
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
			s.reject(errStream)
			return
		}
		s.addUsage(u)
		a := s.answers[e.Agent]
		if s.err != nil || u.inputTokens() < 1 || u.Output < 1 || e.Stop != "" && e.Stop != "end_turn" ||
			a == nil || !a.hasText || a.overflow {
			s.reject(errStream)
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
