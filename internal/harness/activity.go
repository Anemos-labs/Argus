package harness

import (
	"math"
	"slices"
	"time"
)

// AgentActivity counts only observed text fragments and responses. A
// completed answer remains credited through later tool turns and retries.
type AgentActivity struct {
	Events    int  `json:"events"`
	Responses int  `json:"responses"`
	Replied   bool `json:"replied"`
	Main      bool `json:"main"`
}

// Activity is a cumulative snapshot of one process, never a delta. Group
// is zero for a delegated run, the roster index for Mixed, or the reviewer
// index for Panel (the coordinator is at Team). Events counts nonempty text
// fragments, batch starts, responses and the successful terminal result. No session IDs,
// model output, tool arguments or other provider values enter the snapshot.
type Activity struct {
	Group                                                 int
	Events, Responses, Workers, InputTokens, OutputTokens int
	// Batch reports the expected task count, distinct observed children and
	// those still awaiting a final answer. Other profiles leave these zero.
	Expected, Started, Active, Retrying int
	Done                                bool
	// Bounded per process in observation order, including main if seen.
	Agents []AgentActivity `json:"agents,omitempty"`
}

// The private identifier only indexes this process. A full sample still
// accumulates events for existing participants without admitting new IDs.
func (s *Stream) agentEvent(id string) *AgentActivity {
	if s.agentIndex == nil {
		s.agentIndex = make(map[string]int)
	}
	i, seen := s.agentIndex[id]
	if !seen {
		i = len(s.activity.Agents)
		if i >= max(32, s.mixedWorkers+1) {
			return nil
		}
		s.agentIndex[id] = i
		s.activity.Agents = append(s.activity.Agents, AgentActivity{Main: id == "main"})
	}
	agent := &s.activity.Agents[i]
	agent.Events++
	return agent
}

func (s *Stream) emitActivity() {
	snapshot := s.activity
	if s.batch != nil {
		snapshot.Expected = len(s.batch.order)
		snapshot.Started = len(s.batch.seen)
		snapshot.Active = max(0, snapshot.Started-snapshot.Workers-s.batch.ended)
	}
	snapshot.Agents = slices.Clone(snapshot.Agents)
	s.Progress(snapshot)
}

func (s *Stream) textActivity(id string) {
	if s.Progress == nil {
		return
	}
	s.activity.Events++
	s.agentEvent(id)
	now := time.Now()
	if !now.Before(s.nextText) {
		s.nextText = now.Add(250 * time.Millisecond)
		s.emitActivity()
	}
}

func (s *Stream) responseActivity(id string, answered bool, u usage) {
	if s.Progress == nil || s.err != nil {
		return
	}
	if agent := s.agentEvent(id); agent != nil {
		agent.Responses++
		agent.Replied = agent.Replied || answered
	}
	a := &s.activity
	a.Events++
	a.Responses++
	a.Workers = s.stats.Workers
	// Include main's measured responses while it is still working. Keep
	// these provisional totals separate from Stats and saturate on overflow.
	input := u.inputTokens()
	a.InputTokens = min(a.InputTokens, math.MaxInt-input) + input
	a.OutputTokens = min(a.OutputTokens, math.MaxInt-u.Output) + u.Output
	s.emitActivity()
}

func (s *Stream) completeActivity(independentWorker bool) {
	a := &s.activity
	if s.Progress == nil || a.Done || s.err != nil || !s.completedRun() ||
		s.stats.Steps < 1 || s.stats.InputTokens < 1 || s.stats.OutputTokens < 1 ||
		s.mixedModel == "" && (!s.stats.Plan || s.stats.CostUSD != 0) {
		return
	}
	a.Events++
	a.Done = true
	a.Workers = s.stats.Workers
	if independentWorker {
		a.Workers = 1
	}
	// The result includes main's entire usage. Never count it twice.
	a.InputTokens, a.OutputTokens = s.stats.InputTokens, s.stats.OutputTokens
	s.emitActivity()
}
