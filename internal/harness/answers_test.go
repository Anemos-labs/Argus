package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"
	"testing"
	"unicode/utf8"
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
{"type":"text","agent":"worker-1","text":" and next"}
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
	want := map[string]string{"main": "final decision", "worker-1": "first answer and next"}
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
	big := strings.Repeat("x", answerSize+1) + "last"
	_, _ = fmt.Fprintf(&s, "{\"type\":\"text\",\"agent\":\"main\",\"text\":%q}\n", big)
	_, _ = io.WriteString(&s, fixture(t, "responders.ndjson"))
	stats, err := s.Summary()
	if err != nil || stats.Check(8) != nil {
		t.Fatalf("invalid run %+v %v", stats, err)
	}
	got := s.Answers()
	if len(got) != maxAnswers || got["w0"] != "test" || got["w99"] != "" || got["main"] != big[len(big)-answerSize:] {
		t.Fatal("answer count or tail retention incorrect")
	}
}

func TestAnswerRingWrapAndUTF8(t *testing.T) {
	for _, chunk := range []int{1, 13, 512, answerSize - 1, answerSize, answerSize + 9} {
		var a answer
		full := strings.Repeat("x", answerSize*3) + "end"
		for i := 0; i < len(full); i += chunk {
			a.append(full[i:min(i+chunk, len(full))])
		}
		if a.text() != full[len(full)-answerSize:] {
			t.Fatal("incorrect ring tail", chunk)
		}
		a.pending = 0
		a.append("retry")
		a.reset()
		if a.text() != full[len(full)-answerSize+5:] {
			t.Fatal("incorrect retained text after retry", chunk)
		}
		a.append(strings.Repeat("盾", answerSize))
		if got := a.text(); !utf8.ValidString(got) || got != strings.Repeat("盾", answerSize/3) {
			t.Fatal("partial Unicode character returned")
		}
	}
}
