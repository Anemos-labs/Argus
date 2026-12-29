package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

// Stats contains only aggregate evidence and never includes answer text.
type Stats struct {
	// Groups is available in-process only and never enters benchmark archives.
	Groups       *GroupBreakdown `json:"-"`
	Workers      int             `json:"workers"`
	Steps        int             `json:"steps"`
	InputTokens  int             `json:"input_tokens"` // includes cache reads and writes
	CacheReads   int             `json:"cache_read_tokens"`
	OutputTokens int             `json:"output_tokens"`
	// These native batch diagnostics are kept out of benchmark archives.
	// Reasoning is a subset of output. A provider turn is not a worker vote.
	ReasoningTokens int     `json:"-"`
	ProviderTurns   int     `json:"-"`
	Cutoffs         int     `json:"-"`
	CostUSD         float64 `json:"cost_usd"` // amount billed per token
	ListUSD         float64 `json:"list_usd"` // usage priced at the API list price
	Plan            bool    `json:"plan"`
	Error           bool    `json:"error"`
}

// Check is the last gate before considering a report for scoring or posting.
// A delegation cap says nothing about how many workers actually answered.
func (s Stats) Check(team int) error {
	if err := s.checkWorkers(team, 8, false); err != nil {
		return err
	}
	if !s.Plan || s.CostUSD != 0 {
		return errors.New("Sleipnir did not report the requested subscription route")
	}
	return nil
}

func (s Stats) checkWorkers(team, minimum int, mixed bool) error {
	switch {
	case team < minimum || team > MaxTeam(mixed):
		return errors.New("invalid review team size")
	case s.Error || s.Steps < 1 || s.InputTokens < 1 || s.OutputTokens < 1:
		return errors.New("incomplete Sleipnir result")
	case s.Workers < team:
		return fmt.Errorf("only %d of %d required review workers responded", s.Workers, team)
	default:
		return nil
	}
}

// Stream consumes only the stdout of 'sleipnir run --json'. Its zero value is
// ready for use as cmd.Stdout. Set Abort to the process context cancellation
// function to stop promptly if a policy violation appears mid-run.
// Call Summary once the command exits. Stream is a single-writer type.
type Stream struct {
	Abort context.CancelFunc
	// Progress receives ordered, cumulative snapshots for this stream.
	// Set before the first Write. Never call back into the stream.
	Progress   func(Activity) `json:"-"`
	activity   Activity
	agentIndex map[string]int
	nextText   time.Time

	// Mixed and Batch supply a validated Heimdallm catalogue ID.
	mixedModel   string
	mixedWorkers int
	// Batch requires a terminal task ledger instead of a coordinator.
	batch *batchEvidence
	// Panel additionally requires one independent, identifiable main session.
	panel     *panelEvidence
	line      []byte
	workers   map[string]struct{}
	answers   map[string]*answer
	main      bool
	result    bool
	finalized bool
	stats     Stats
	err       error
}

const maxEvent = 8 << 20

var (
	errStream = errors.New("invalid Sleipnir event stream")
	errDrift  = errors.New("Sleipnir changed the requested model or effort")
	workerID  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// Write drains the pipe after a bad record. Errors are provided by Summary
// instead of echoing malformed payloads or leaving a subprocess blocked.
func (s *Stream) Write(p []byte) (int, error) {
	if s.finalized {
		return 0, errors.New("Sleipnir event stream already closed")
	}
	n := len(p)
	for len(p) > 0 && s.err == nil {
		var part []byte
		var complete bool
		part, p, complete = bytes.Cut(p, []byte{'\n'})
		if len(part) > maxEvent-len(s.line) {
			s.reject(errStream)
			break
		}
		if !complete || len(s.line) != 0 {
			s.line = append(s.line, part...)
			part = s.line
		}
		if complete {
			s.event(part)
			clear(s.line)
			s.line = s.line[:0]
		}
	}
	return n, nil
}

func (s *Stream) reject(err error) {
	if s.err == nil {
		s.err, s.stats.Error = err, true
		if s.Abort != nil && !s.finalized {
			s.Abort()
		}
	}
}

// Summary finalizes the stream. On failure, callers may still retain any
// measured usage but must classify the trial or review as incomplete.
func (s *Stream) Summary() (Stats, error) {
	stats, err := s.summarize()
	s.completeActivity(false)
	return stats, err
}

func (s *Stream) completedRun() bool {
	return s.result && (s.batch != nil || s.main)
}

// Mixed, Batch and Panel defer their completion signal until their additional
// per-process checks pass. Final usage and answer validation are identical.
func (s *Stream) summarize() (Stats, error) {
	if !s.finalized {
		s.finalized = true
		if s.err == nil && len(s.line) > 0 {
			s.event(s.line)
		}
		clear(s.line)
		if s.batch != nil && !s.result {
			s.reject(errBatchExit)
		} else if !s.completedRun() {
			s.reject(errors.New("Sleipnir did not report a complete run"))
		}
		for id, a := range s.answers {
			_, worker := s.workers[id]
			if s.err != nil || (id != "main" && !worker) {
				a.reset()
				clear(a.complete)
				delete(s.answers, id)
				continue
			}
			// Fragments from a final request that never completed are
			// not evidence, even when earlier requests did complete.
			a.reset()
		}
		s.line, s.workers, s.agentIndex = nil, nil, nil
	}
	return s.stats, s.err
}

// This is the deliberately small subset of the v1.22.2 event schema that we
// consume. In particular, tool_end.error is a bool while result.error is text.
type event struct {
	Agent      string          `json:"agent"`
	Stop       string          `json:"stop"`
	Text       string          `json:"text"`
	Message    string          `json:"message"`
	Model      string          `json:"model"`
	Effort     string          `json:"effort"`
	Error      json.RawMessage `json:"error"`
	Unfinished string          `json:"unfinished"`
	Plan       bool            `json:"plan"`
	Steps      int             `json:"steps"`
	CostUSD    *float64        `json:"cost_usd"`
	ListUSD    *float64        `json:"list_usd"`
	Usage      usage           `json:"usage"`
}

type usage struct {
	Input       int `json:"input_tokens"`
	CacheReads  int `json:"cache_read_tokens"`
	CacheWrite5 int `json:"cache_write_5m_tokens"`
	CacheWrite1 int `json:"cache_write_1h_tokens"`
	Output      int `json:"output_tokens"`
}

func (u usage) valid() bool {
	return min(u.Input, u.CacheReads, u.CacheWrite5, u.CacheWrite1, u.Output) >= 0 &&
		max(u.Input, u.CacheReads, u.CacheWrite5, u.CacheWrite1, u.Output) <= math.MaxInt/4
}

func (u usage) inputTokens() int {
	return u.Input + u.CacheReads + u.CacheWrite5 + u.CacheWrite1
}

// addUsage accounts for one disjoint part of the run. In Sleipnir v1.22.2
// result.usage covers the coordinator only, unlike the session-wide charges.
func (s *Stream) addUsage(u usage) {
	input := u.inputTokens()
	if s.stats.InputTokens > math.MaxInt-input || s.stats.OutputTokens > math.MaxInt-u.Output {
		s.reject(errStream)
		return
	}
	s.stats.InputTokens += input
	s.stats.CacheReads += u.CacheReads
	s.stats.OutputTokens += u.Output
}

func (s *Stream) event(line []byte) {
	if line = bytes.TrimSpace(line); len(line) == 0 {
		return
	}
	var kind struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &kind) != nil || kind.Type == "" {
		s.reject(errStream)
		return
	}
	if s.batch != nil {
		s.batchEvent(kind.Type, line)
		return
	}
	if s.panel != nil && (s.result || !s.panel.observe(kind.Type, line)) {
		s.reject(ErrPanelEvidence)
		return
	}
	switch kind.Type {
	case "error", "fatal":
		s.reject(errStream)
		return
	case "response", "text", "reset", "notice", "result":
		// These are the only events we need to interpret.
	default:
		// Ignore opaque metadata and avoid decoding tool or reasoning payloads.
		return
	}
	var e event
	if json.Unmarshal(line, &e) != nil || !e.Usage.valid() {
		s.reject(errStream)
		return
	}
	if s.result && (kind.Type == "response" || kind.Type == "result" || kind.Type == "text") {
		s.reject(errStream)
		return
	}
	expected := Model
	if s.mixedModel != "" {
		expected = s.mixedModel
	}
	_, slug, _ := strings.Cut(expected, "/")
	if (e.Model != "" && e.Model != expected && e.Model != slug) ||
		(s.mixedModel == "" && e.Effort != "" && e.Effort != Effort) {
		s.reject(errDrift)
		return
	}
	switch kind.Type {
	case "text":
		if workerID.MatchString(e.Agent) && e.Text != "" {
			if a := s.answer(e.Agent); a != nil {
				a.append(e.Text)
			}
			s.textActivity(e.Agent)
		}
	case "reset":
		if a := s.answers[e.Agent]; a != nil && !s.result {
			a.reset()
		}
	case "notice":
		msg := strings.ToLower(e.Message)
		if (s.mixedModel == "" && strings.Contains(msg, "reasoning effort adjusted")) || strings.Contains(msg, "fallback model") {
			s.reject(errDrift)
		}
	case "response":
		if !workerID.MatchString(e.Agent) {
			s.reject(errStream)
			return
		}
		// Tool calls, cutoffs and refusals consume tokens but supply no
		// finished review. Keep the text of completed turns only.
		answered := e.Usage.Output > 0 && (e.Stop == "" || e.Stop == "end_turn")
		if a := s.answers[e.Agent]; a != nil {
			if !answered {
				a.reset()
			} else {
				a.commit()
			}
		}
		if e.Agent == "main" {
			s.main = s.main || answered
		} else {
			s.addUsage(e.Usage)
			if answered {
				if s.workers == nil {
					s.workers = map[string]struct{}{}
				}
				s.workers[e.Agent] = struct{}{}
				s.stats.Workers = len(s.workers)
				if s.stats.Workers > 1000 { // Sleipnir's default lifetime cap
					s.reject(errStream)
				}
			}
		}
		s.responseActivity(e.Agent, answered, e.Usage)
	case "result":
		s.result = true
		if strings.TrimSpace(e.Text) != "" {
			a := s.answer("main")
			a.reset()
			a.append(e.Text)
			a.commit()
		}
		if e.Steps < 0 || e.CostUSD == nil || *e.CostUSD < 0 || (e.ListUSD != nil && *e.ListUSD < 0) || (e.Plan && e.ListUSD == nil) {
			s.reject(errStream)
			return
		}
		s.stats.Plan, s.stats.Steps, s.stats.CostUSD = e.Plan, e.Steps, *e.CostUSD
		if e.ListUSD != nil {
			s.stats.ListUSD = *e.ListUSD
		}
		s.addUsage(e.Usage)
		if string(e.Error) != `""` || e.Unfinished != "" || e.Usage.Output == 0 || (e.Stop != "" && e.Stop != "end_turn") {
			s.reject(errors.New("Sleipnir recorded an error or unfinished work"))
		}
	}
}
