package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"strings"
	"testing"
)

func TestCountDistinctRespondersAcrossArbitraryWrites(t *testing.T) {
	stream := fixture(t, "responders.ndjson")
	// Main's two output tokens occur in both response and result. The result
	// has the coordinator's tokens only. Worker 8 answered twice.
	want := Stats{Workers: 8, Steps: 1, InputTokens: 69, CacheReads: 6, OutputTokens: 20, ListUSD: 0.1, Plan: true}
	for _, data := range []string{stream, strings.TrimSpace(stream), strings.ReplaceAll(stream, "\n", "\r\n")} {
		for _, size := range []int{1, 2, 7, 19, 61, 257, len(data)} {
			var stream Stream
			for i := 0; i < len(data); i += size {
				part := data[i:min(i+size, len(data))]
				if n, err := io.WriteString(&stream, part); err != nil || n != len(part) {
					t.Fatalf("bad write: %d %v", n, err)
				}
			}
			s, err := stream.Summary()
			if err != nil || s != want {
				t.Fatalf("chunk size %d: got %+v %v, want %+v", size, s, err, want)
			}
			if s.Check(8) != nil || s.Check(9) == nil || s.Check(7) == nil {
				t.Fatal("incorrect swarm gate")
			}
			if again, err := stream.Summary(); again != s || err != nil {
				t.Fatal("changed metrics on second read")
			}
			if _, err := stream.Write([]byte("\n")); err == nil {
				t.Fatal("accepted write after finalization")
			}
		}
	}
}

func TestNeverPromoteIncompleteOrMismatchedRun(t *testing.T) {
	good := fixture(t, "responders.ndjson")
	replace := func(a, b string) string { return strings.ReplaceAll(good, a, b) }
	for name, input := range map[string]string{
		"empty":               "",
		"truncated":           good[:len(good)-5],
		"junk":                "private-data\n" + good,
		"fatal event":         `{"type":"fatal"}` + "\n" + good,
		"trailing event":      good + "\n" + `{"type":"response","agent":"main"}`,
		"duplicate result":    good + "\n" + good,
		"missing main":        replace(`"main"`, `"other"`),
		"zero worker output":  replace(`"agent":"worker-8","usage":{"input_tokens":4,"output_tokens":2}`, `"agent":"worker-8","usage":{"output_tokens":0}`),
		"duplicate worker":    replace("worker-8", "worker-7"),
		"failure":             replace(`"error":""`, `"error":"private-data"`),
		"unfinished":          replace(`"steps":1`, `"steps":1,"unfinished":"pending"`),
		"no model usage":      replace(`"steps":1`, `"steps":0`),
		"missing plan":        replace(`"plan":true`, `"plan":false`),
		"missing cost":        replace(`"cost_usd":0,`, ""),
		"missing list price":  replace(`"list_usd":0.1,`, ""),
		"negative list price": replace(`"list_usd":0.1`, `"list_usd":-1`),
		"billable route":      replace(`"cost_usd":0`, `"cost_usd":0.01`),
		"negative usage":      replace(`"input_tokens":4`, `"input_tokens":-1`),
		"oversize usage":      replace(`"input_tokens":4`, fmt.Sprintf(`"input_tokens":%d`, math.MaxInt)),
		"invalid responder":   replace(`"agent":"worker-2"`, `"agent":"not a responder"`),
		"effort override":     replace(`"steps":1`, `"steps":1,"effort":"low"`),
		"model override":      replace(`"steps":1`, `"steps":1,"model":"another"`),
		"too many workers":    manyWorkers() + good,
		"oversize event":      strings.Repeat("x", maxEvent+1) + "\n" + good,
	} {
		t.Run(name, func(t *testing.T) {
			var stream Stream
			if _, err := io.WriteString(&stream, input); err != nil {
				t.Fatalf("must drain subprocess pipe: %v", err)
			}
			s, err := stream.Summary()
			if err == nil && s.Check(8) == nil {
				t.Fatalf("accepted %+v", s)
			}
			data, marshalErr := json.Marshal(s)
			if marshalErr != nil || strings.Contains(string(data)+fmt.Sprint(err), "private-data") {
				t.Fatal("sensitive content in metrics or error")
			}
		})
	}
}

func manyWorkers() string {
	var b strings.Builder
	for i := range 1001 {
		fmt.Fprintf(&b, "{\"type\":\"response\",\"agent\":\"w%d\",\"usage\":{\"output_tokens\":1}}\n", i)
	}
	return b.String()
}

func TestDriftCancelsPromptly(t *testing.T) {
	for _, message := range []string{
		"reasoning effort adjusted to provider default for this model",
		"requests go to the fallback model example",
	} {
		calls := 0
		stream := Stream{Abort: func() { calls++ }}
		if _, err := fmt.Fprintf(&stream, "{\"type\":\"notice\",\"agent\":\"main\",\"message\":%q}\n", message); err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatalf("expected cancellation during process, got %d", calls)
		}
		_, _ = io.WriteString(&stream, fixture(t, "responders.ndjson"))
		s, err := stream.Summary()
		if !errors.Is(err, errDrift) || !s.Error || calls != 1 {
			t.Fatalf("drift lost %+v %v", s, err)
		}
	}
}

func FuzzStreamBoundaries(f *testing.F) {
	f.Add(fixture(f, "responders.ndjson"), uint8(11))
	f.Add(`{"type":"response","agent":"main","usage":{"output_tokens":1}}`, uint8(2))
	f.Add(`{"type":"notice","message":"reasoning effort adjusted"}`, uint8(0))
	f.Fuzz(func(t *testing.T, data string, n uint8) {
		var full, parts Stream
		_, _ = io.WriteString(&full, data)
		chunk := int(n) + 1
		for len(data) > 0 {
			size := min(len(data), chunk)
			_, _ = io.WriteString(&parts, data[:size])
			data = data[size:]
		}
		a, e1 := full.Summary()
		b, e2 := parts.Summary()
		if a != b || fmt.Sprint(e1) != fmt.Sprint(e2) || !maps.Equal(full.Answers(), parts.Answers()) {
			t.Fatalf("unequal summaries: %+v %+v", a, b)
		}
	})
}

func BenchmarkStream(b *testing.B) {
	data := []byte(fixture(b, "responders.ndjson"))
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		var stream Stream
		_, _ = stream.Write(data)
		s, err := stream.Summary()
		if err != nil || s.Check(8) != nil {
			b.Fatal(err)
		}
	}
}
