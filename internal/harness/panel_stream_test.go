package harness

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

// Entirely generated v1.22.2 NDJSON. Each tool turn consumes 13 input tokens
// including both kinds of cache writes and 2 output tokens. The final response
// consumes 19 and 7. Reasoning is already part of output. The result repeats
// the cumulative usage, so adding it to the response events would count twice.
type panelTraffic struct {
	data []byte
	want Stats
}

const panelBallot = `{"checked":["café.go"],"findings":[]}`

func syntheticPanelTraffic(tools int) panelTraffic {
	var b strings.Builder
	b.WriteString(`{"type":"notice","agent":"main","level":"info","message":"sample"}` + "\n")
	for i := range tools {
		fmt.Fprintf(&b, `{"type":"thinking","agent":"main","text":"omitted"}
{"type":"text","agent":"main","text":"progress"}
{"type":"response","agent":"main","stop":"tool_use","usage":{"input_tokens":7,"cache_read_tokens":3,"cache_write_5m_tokens":2,"cache_write_1h_tokens":1,"output_tokens":2,"reasoning_tokens":1}}
{"type":"tool_start","agent":"main","name":"read","id":"t%d","input":{}}
{"type":"tool_end","agent":"main","name":"read","id":"t%d","error":false,"output":"sample"}
`, i, i)
	}
	fmt.Fprintf(&b, `{"type":"text","agent":"main","text":"interrupted"}
{"type":"reset","agent":"main"}
{"type":"text","agent":"main","text":"{\"temporary\":true}"}
{"type":"response","agent":"main","stop":"end_turn","usage":{"input_tokens":11,"cache_read_tokens":5,"cache_write_5m_tokens":1,"cache_write_1h_tokens":2,"output_tokens":7,"reasoning_tokens":2}}
{"type":"result","session":"generated","text":%q,"steps":%d,"stop":"end_turn","error":"","cost_usd":0,"plan":true,"list_usd":0.03125,"usage":{"input_tokens":%d,"cache_read_tokens":%d,"cache_write_5m_tokens":%d,"cache_write_1h_tokens":%d,"output_tokens":%d,"reasoning_tokens":%d}}`,
		panelBallot, tools+1, 7*tools+11, 3*tools+5, 2*tools+1, tools+2, 2*tools+7, tools+2)
	return panelTraffic{
		data: []byte(b.String()),
		want: Stats{Steps: tools + 1, InputTokens: 13*tools + 19, CacheReads: 3*tools + 5,
			OutputTokens: 2*tools + 7, Plan: true, ListUSD: .03125},
	}
}

// Exercise the worker's real writer with arbitrary pipe boundaries including
// in UTF-8 sequences. The terminal record intentionally has no trailing LF.
func (p panelTraffic) replay(packet int) error {
	var evidence panelEvidence
	out := panelOutput{Stream: Stream{panel: &evidence}}
	for buf := p.data; len(buf) > 0; {
		chunk := buf[:min(packet, len(buf))]
		n, err := out.Write(chunk)
		if err != nil || n != len(chunk) {
			return fmt.Errorf("incomplete write of %d bytes", len(chunk))
		}
		buf = buf[n:]
	}
	got, err := out.Summary()
	if err != nil {
		return err
	}
	if got != p.want {
		return fmt.Errorf("aggregate %+v, want %+v", got, p.want)
	}
	if !evidence.final || !evidence.identified || evidence.session != sha256.Sum256([]byte("generated")) {
		return fmt.Errorf("missing completed worker identity")
	}
	if u := evidence.observed; u.InputTokens != got.InputTokens || u.CacheReads != got.CacheReads || u.OutputTokens != got.OutputTokens {
		return fmt.Errorf("response accounting %+v differs from result %+v", u, got)
	}
	if answers := out.Answers(); len(answers) != 1 || panelObject(answers["main"]) != panelBallot {
		return fmt.Errorf("terminal result did not supersede the temporary answer")
	}
	return nil
}

func TestPanelStreamPacketBoundaries(t *testing.T) {
	for _, tools := range []int{0, 1, 4, 12} {
		traffic := syntheticPanelTraffic(tools)
		for size := 1; size <= 256; size++ {
			if err := traffic.replay(size); err != nil {
				t.Fatalf("%d tool calls, %d byte packets: %v", tools, size, err)
			}
		}
	}
}

// This measures NDJSON ingestion through answer extraction, with no child
// processes or model time. Use -cpu=1,8 to compare serial and parallel rates.
func BenchmarkPanelSessionStream(b *testing.B) {
	for _, tc := range []struct {
		name          string
		tools, packet int
	}{
		{"direct", 0, 32 << 10},
		{"eight-tools", 8, 32 << 10},
		{"eight-tools-fragmented", 8, 37},
	} {
		b.Run(tc.name, func(b *testing.B) {
			traffic := syntheticPanelTraffic(tc.tools)
			b.SetBytes(int64(len(traffic.data)))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if err := traffic.replay(tc.packet); err != nil {
						b.Error(err)
						return
					}
				}
			})
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "sessions/s")
		})
	}
}
