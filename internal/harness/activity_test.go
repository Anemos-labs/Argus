package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestActivityValidatedSnapshots(t *testing.T) {
	var got []Activity
	s := Stream{Progress: func(a Activity) { got = append(got, a) }}
	write := func(line string) {
		t.Helper()
		for _, part := range []string{line[:3], line[3:], "\n"} {
			if _, err := io.WriteString(&s, part); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(`{"type":"tool_start","name":"private","arguments":"private"}`)
	write(`{"type":"thinking","text":"private"}`)
	write(`{"type":"text","agent":"main","text":""}`)
	write(`{"type":"text","agent":"bad agent","text":"private"}`)
	write(`{"type":"text","agent":"alice","text":"private"}`)
	// Suppress the next fragment deterministically. Its event count must
	// still appear in the next unthrottled response.
	s.nextText = time.Now().Add(time.Hour)
	write(`{"type":"text","agent":"alice","text":"private"}`)
	write(`{"type":"response","agent":"alice","stop":"tool_use","usage":{"input_tokens":3,"cache_read_tokens":1,"output_tokens":1}}`)
	write(`{"type":"response","agent":"alice","usage":{"input_tokens":3,"cache_write_5m_tokens":2,"output_tokens":2}}`)
	write(`{"type":"response","agent":"alice","usage":{"cache_write_1h_tokens":1,"output_tokens":2}}`)
	write(`{"type":"response","agent":"main","usage":{"input_tokens":2,"output_tokens":3}}`)
	want := []Activity{
		{Events: 1, Agents: []AgentActivity{{Events: 1}}},
		{Events: 3, Responses: 1, InputTokens: 4, OutputTokens: 1,
			Agents: []AgentActivity{{Events: 3, Responses: 1}}},
		{Events: 4, Responses: 2, Workers: 1, InputTokens: 9, OutputTokens: 3,
			Agents: []AgentActivity{{Events: 4, Responses: 2, Replied: true}}},
		{Events: 5, Responses: 3, Workers: 1, InputTokens: 10, OutputTokens: 5,
			Agents: []AgentActivity{{Events: 5, Responses: 3, Replied: true}}},
		{Events: 6, Responses: 4, Workers: 1, InputTokens: 12, OutputTokens: 8,
			Agents: []AgentActivity{{Events: 5, Responses: 3, Replied: true}, {Events: 1, Responses: 1, Main: true, Replied: true}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("wrong live snapshots: %+v", got)
	}
	write(`{"type":"result","plan":true,"cost_usd":0,"list_usd":0,"steps":4,"error":"","usage":{"input_tokens":7,"output_tokens":3}}`)
	stats, err := s.Summary()
	if err != nil || stats != (Stats{Plan: true, Workers: 1, Steps: 4, InputTokens: 17, CacheReads: 1, OutputTokens: 8}) {
		t.Fatal("progress changed final accounting")
	}
	_, _ = s.Summary()
	want = append(want, Activity{Events: 7, Responses: 4, Workers: 1, InputTokens: 17, OutputTokens: 8, Done: true, Agents: want[4].Agents})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("missing or repeated result: %+v", got)
	}
	cfg, err := json.Marshal(Config{Progress: s.Progress})
	if err != nil || strings.Contains(string(cfg), "Progress") {
		t.Fatal("a process-local callback affected config serialization")
	}
}

func TestActivityAgentsCappedAndDetached(t *testing.T) {
	var final Activity
	s := Stream{Progress: func(a Activity) {
		if len(a.Agents) == 0 || len(a.Agents) > 32 || !a.Agents[0].Main {
			t.Fatal("missing, reordered or oversized participant sample")
		}
		if a.Done {
			final = a
		} else {
			// A recipient cannot modify future snapshots or the final result.
			clear(a.Agents)
		}
	}}
	_, _ = io.WriteString(&s, `{"type":"response","agent":"main","usage":{"input_tokens":1,"output_tokens":1}}`+"\n")
	for i := range 35 {
		_, _ = fmt.Fprintf(&s, `{"type":"response","agent":"private-%d","usage":{"output_tokens":1}}`+"\n", i)
	}
	_, _ = io.WriteString(&s, `{"type":"response","agent":"private-0","stop":"tool_use","usage":{"output_tokens":1}}`+"\n")
	_, _ = io.WriteString(&s, `{"type":"result","plan":true,"cost_usd":0,"list_usd":0,"steps":1,"error":"","usage":{"input_tokens":1,"output_tokens":1}}`)
	if len(s.agentIndex) != 32 {
		t.Fatal("unbounded identifier table")
	}
	stats, err := s.Summary()
	if err != nil || stats.Workers != 35 || final.Workers != 35 || final.Responses != 37 || final.Events != 38 ||
		len(final.Agents) != 32 || s.agentIndex != nil ||
		final.Agents[1] != (AgentActivity{Events: 2, Responses: 2, Replied: true}) {
		t.Fatal("participant cap changed real aggregate counts or lost a prior reply")
	}
	wire, err := json.Marshal(final.Agents)
	if err != nil || strings.Contains(string(wire), "private") ||
		!strings.HasPrefix(string(wire), `[{"events":1,"responses":1,"replied":true,"main":true}`) {
		t.Fatal("unexpected participant wire data")
	}
}

func TestActivityDisabledSkipsAgents(t *testing.T) {
	var s Stream
	_, _ = io.WriteString(&s, fixture(t, "responders.ndjson"))
	if s.activity.Agents != nil || s.agentIndex != nil {
		t.Fatal("allocated participants without a subscriber")
	}
	if stats, err := s.Summary(); err != nil || stats.Check(8) != nil {
		t.Fatal("missing callback changed evidence")
	}
}

func TestActivityRejectsFalseCompletion(t *testing.T) {
	good := fixture(t, "responders.ndjson")
	for name, events := range map[string]string{
		"missing result": `{"type":"response","agent":"main","usage":{"output_tokens":1}}`,
		"wrong model":    `{"type":"text","model":"other","agent":"main","text":"private"}`,
		"error":          strings.Replace(good, `"error":""`, `"error":"private"`, 1),
		"unfinished":     strings.Replace(good, `"steps":1`, `"steps":1,"unfinished":"private"`, 1),
		"invalid tail":   good + "\n" + `{"type":"fatal"}`,
		"duplicate":      good + "\n" + good,
	} {
		t.Run(name, func(t *testing.T) {
			s := Stream{Progress: func(a Activity) {
				if a.Done || name == "wrong model" {
					t.Error("reported completion or unvalidated activity")
				}
			}}
			_, _ = io.WriteString(&s, events)
			if _, err := s.Summary(); err == nil {
				t.Fatal("invalid stream accepted")
			}
		})
	}
}

// The existing synthetic Panel and Mixed runs exercise real concurrent
// stdout readers without adding processes to the test suite.
type activityLog struct {
	mu     sync.Mutex
	events []Activity
}

func (l *activityLog) record(a Activity) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, a)
}

func (l *activityLog) completed(t *testing.T, groups int, stats Stats) []Activity {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	last := make([]Activity, groups)
	for _, a := range l.events {
		if a.Group < 0 || a.Group >= groups {
			t.Fatal("out-of-range process group")
		}
		prev := last[a.Group]
		if prev.Done || a.Events <= prev.Events || a.Responses < prev.Responses || a.Workers < prev.Workers {
			t.Fatal("unordered or repeated activity")
		}
		last[a.Group] = a
	}
	var workers, in, out int
	for _, a := range last {
		if !a.Done || a.Responses == 0 {
			t.Fatal("missing process result")
		}
		workers += a.Workers
		in += a.InputTokens
		out += a.OutputTokens
	}
	if workers != stats.Workers || in != stats.InputTokens || out != stats.OutputTokens {
		t.Fatal("completed process totals do not match accounting")
	}
	return last
}
