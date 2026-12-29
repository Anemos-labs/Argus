package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"
	"testing"
)

func TestInterleavedJSONWithToolTurnsAndResets(t *testing.T) {
	var stream Stream
	data := `{"type":"text","agent":"worker-1","text":"progress before tool"}
{"type":"response","agent":"worker-1","stop":"tool_use","usage":{"input_tokens":5,"output_tokens":4}}
{"type":"text","agent":"worker-1","text":"{\"checked\":[\"first.txt\"],"}
{"type":"text","agent":"worker-2","text":"bad retry"}
{"type":"reset","agent":"worker-2"}
{"type":"text","agent":"worker-2","text":"{\"checked\":[\"second.txt\"],"}
{"type":"text","agent":"worker-1","text":"\"findings\":[]}"}
{"type":"response","agent":"worker-1","stop":"end_turn","usage":{"input_tokens":10,"output_tokens":3}}
{"type":"reset","agent":"worker-1"}
{"type":"text","agent":"worker-2","text":"\"findings\":[]}"}
{"type":"response","agent":"worker-2","stop":"end_turn","usage":{"input_tokens":10,"output_tokens":4}}
{"type":"text","agent":"partial","text":"{\"checked\":[]}"}
{"type":"response","agent":"partial","stop":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}
{"type":"response","agent":"main","stop":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}
{"type":"result","stop":"end_turn","text":"{}","plan":true,"steps":1,"cost_usd":0,"list_usd":0.01,"usage":{"input_tokens":3,"output_tokens":1},"error":""}`
	for i := 0; i < len(data); i += 13 {
		_, _ = io.WriteString(&stream, data[i:min(i+13, len(data))])
	}
	s, err := stream.Summary()
	if err != nil || s.Workers != 2 || s.InputTokens != 29 || s.OutputTokens != 13 {
		t.Fatalf("unexpected response accounting %+v %v", s, err)
	}
	got := stream.Answers()
	if len(got) != 3 || got["main"] != "{}" {
		t.Fatal("nonresponding workers must not have answers")
	}
	for _, id := range []string{"worker-1", "worker-2"} {
		if !json.Valid([]byte(got[id])) {
			t.Fatal("invalid worker JSON after interleaved deltas and resets")
		}
	}
}

func TestAnswersBoundedAndCommitted(t *testing.T) {
	var s Stream
	prefix := `{"type":"metadata","text":["extra"],"model":{"name":"opaque"}}
{"type":"thinking","agent":"worker-1","text":"hidden"}
{"type":"text","agent":"worker-1","text":"first "}
{"type":"text","agent":"worker-1","text":"answer"}
{"type":"response","agent":"worker-1","usage":{"input_tokens":1,"output_tokens":1}}
{"type":"text","agent":"worker-1","text":"discard this"}
{"type":"reset","agent":"worker-1"}
{"type":"text","agent":"worker-1","text":"corrected answer"}
{"type":"response","agent":"worker-1","usage":{"input_tokens":1,"output_tokens":1}}
{"type":"reset","agent":"worker-1"}
{"type":"text","agent":"main","text":"provisional"}
{"type":"text","agent":"ghost","text":"unverified"}
{"type":"text","agent":"worker-empty","text":"unverified"}
{"type":"response","agent":"worker-empty","usage":{"output_tokens":0}}
{"type":"tool_end","agent":"worker-2","output":"hidden"}
`
	good := strings.Replace(fixture(t, "responders.ndjson"), `"type":"result"`, `"type":"result","text":"final decision"`, 1)
	good = strings.Replace(good, `{"type":"result"`, `{"type":"text","agent":"worker-1","text":"partial retry"}
{"type":"result"`, 1)
	stream := prefix + good + "\n" + `{"type":"reset","agent":"main"}`
	for i := range len(stream) {
		_, _ = io.WriteString(&s, stream[i:i+1])
	}
	stats, err := s.Summary()
	if err != nil || stats.Check(8) != nil {
		t.Fatalf("invalid run %+v %v", stats, err)
	}
	answers := s.Answers()
	want := map[string]string{"main": "final decision", "worker-1": "corrected answer"}
	if !maps.Equal(answers, want) {
		t.Fatal("unexpected answer aggregation")
	}
	delete(answers, "worker-1")
	if !maps.Equal(s.Answers(), want) {
		t.Fatal("caller can change retained answers")
	}
}

func TestAnswersCapacityAndRetention(t *testing.T) {
	var s Stream
	for id := range 100 {
		_, _ = fmt.Fprintf(&s, "{\"type\":\"text\",\"agent\":\"w%d\",\"text\":\"test\"}\n", id)
		_, _ = fmt.Fprintf(&s, "{\"type\":\"response\",\"agent\":\"w%d\",\"usage\":{\"output_tokens\":2}}\n", id)
	}
	big := strings.Repeat("盾", answerSize/3) + "!"
	_, _ = fmt.Fprintf(&s, "{\"type\":\"text\",\"agent\":\"main\",\"text\":%q}\n", big)
	_, _ = io.WriteString(&s, fixture(t, "responders.ndjson"))
	stats, err := s.Summary()
	if err != nil || stats.Check(8) != nil {
		t.Fatalf("invalid run %+v %v", stats, err)
	}
	got := s.Answers()
	if len(got) != maxAnswers || got["w0"] != "test" || got["w99"] != "" || got["main"] != big {
		t.Fatal("answer count or exact-limit retention incorrect")
	}
}

func TestCorrectedWorkerJSONSurvivesNonAnswers(t *testing.T) {
	var s Stream
	enc := json.NewEncoder(&s)
	emit := func(obj map[string]any) {
		t.Helper()
		if err := enc.Encode(obj); err != nil {
			t.Fatal(err)
		}
	}
	delta := func(text string) {
		emit(map[string]any{"type": "text", "agent": "worker-1", "text": text})
	}
	// The terminal usage represents the coordinator. Count each additional
	// worker request, even if it supplied no usable answer.
	input, output := 10, 2
	response := func(stop string, n int) {
		emit(map[string]any{"type": "response", "agent": "worker-1", "stop": stop,
			"usage": map[string]int{"input_tokens": 7, "cache_read_tokens": 1, "output_tokens": n}})
		input += 8
		output += n
	}
	delta(`{"checked":["initial.go"],"findings":[]}`)
	response("end_turn", 5)
	want := `{"checked":["corrected.go"],"findings":[]}`
	delta(want[:10])
	delta(want[10:25])
	delta(want[25:])
	response("end_turn", 8)
	response("end_turn", 3)
	delta(" \t\n")
	response("end_turn", 1)
	delta("unconfirmed")
	response("end_turn", 0)
	for _, stop := range []string{"tool_use", "max_tokens", "refusal", "pause_turn", "other"} {
		delta(strings.Repeat("x", answerSize+1))
		response(stop, 2)
	}
	delta(strings.Repeat("x", answerSize+1))
	emit(map[string]any{"type": "reset", "agent": "worker-1"})
	delta(`{"unfinished":`)
	emit(map[string]any{"type": "response", "agent": "main", "stop": "end_turn", "usage": map[string]int{"output_tokens": 2}})
	emit(map[string]any{"type": "result", "text": "{}", "steps": 1, "cost_usd": 0, "list_usd": 1, "plan": true,
		"usage": map[string]int{"input_tokens": 10, "output_tokens": 2}, "error": ""})
	got, err := s.Summary()
	if err != nil || got.Workers != 1 || got.InputTokens != input || got.OutputTokens != output || got.CacheReads != (input-10)/8 {
		t.Fatalf("wrong usage for repeated turns: %+v %v", got, err)
	}
	if answer := s.Answers()["worker-1"]; answer != want || !json.Valid([]byte(answer)) {
		t.Fatal("expected the worker's corrected answer alone")
	}
}

func TestOversizedCompletedTurnsInvalidateEarlierAnswers(t *testing.T) {
	// The final 64 KiB happen to form a valid, shorter JSON document. It must
	// never pass as an independently issued assessment.
	doc := `{"checked":["tail.go"],"findings":[]}`
	tail := strings.Repeat(" ", answerSize-len(doc)) + doc
	old := `{"checked":["old.go"],"findings":[]}`
	if !json.Valid([]byte(tail)) {
		t.Fatal("invalid test document")
	}
	for _, corrected := range []bool{false, true} {
		var s Stream
		enc := json.NewEncoder(&s)
		for i, actor := range []string{"main", "one", "two"} {
			delta := func(text string) {
				if err := enc.Encode(map[string]string{"type": "text", "agent": actor, "text": text}); err != nil {
					t.Fatal(err)
				}
			}
			commit := func() {
				if err := enc.Encode(map[string]any{"type": "response", "agent": actor, "stop": "end_turn", "usage": map[string]int{"output_tokens": 2}}); err != nil {
					t.Fatal(err)
				}
			}
			delta(old)
			commit()
			if i == 0 {
				continue
			}
			if i == 1 {
				delta("x" + tail)
			} else {
				delta("x")
				delta(tail[:answerSize-1])
				delta(tail[answerSize-1:])
				delta(doc)
			}
			commit()
			if corrected {
				delta(doc)
				commit()
			}
		}
		result := "x" + tail
		if corrected {
			result = doc
		}
		if err := enc.Encode(map[string]any{"type": "result", "steps": 1, "cost_usd": 0, "list_usd": 0, "plan": true,
			"text": result, "usage": map[string]int{"input_tokens": 10, "output_tokens": 2}, "error": ""}); err != nil {
			t.Fatal(err)
		}
		stats, err := s.Summary()
		if err != nil || stats.Workers != 2 {
			t.Fatalf("unexpected responder count: %+v %v", stats, err)
		}
		got := s.Answers()
		if !corrected && len(got) != 0 {
			t.Fatal("oversized response yielded a stale or truncated answer")
		}
		if corrected && (got["main"] != doc || got["one"] != doc || got["two"] != doc) {
			t.Fatal("later complete answers did not replace invalid turns")
		}
	}
}

func TestAnswerBuffersBoundedAcrossRetries(t *testing.T) {
	var a answer
	for i := range 3 {
		for range answerSize {
			a.append("z")
			if cap(a.pending) > answerSize || cap(a.complete) > answerSize {
				t.Fatal("answer storage exceeded per-turn cap")
			}
		}
		if i == 1 {
			a.append("overflow")
			a.reset()
		} else {
			a.commit()
		}
		if len(a.complete) != answerSize || len(a.pending) != 0 {
			t.Fatal("complete answer not preserved")
		}
	}
}
