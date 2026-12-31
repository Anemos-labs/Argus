package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
)

func TestBatchNativeSingleCutoffNeedsReconciledLedger(t *testing.T) {
	const prefix = `{"type":"argus_started","agent":"r1","index":0}
{"type":"argus_turn","agent":"r1","stop":"max_tokens","usage":{"input_tokens":12,"output_tokens":100,"reasoning_tokens":95}}
{"type":"argus_failed","agent":"r1"}
`
	const ledger = `{"type":"argus_partial","agents":["r1"],"failed":["r1"],"cost_usd":0.125}`
	for _, tc := range []struct {
		events      string
		runErr      error
		recoverable bool
	}{
		{prefix + ledger, nil, true},
		{prefix, nil, false},
		{prefix + ledger, io.ErrUnexpectedEOF, false},
		{prefix + strings.Replace(ledger, "0.125", "1.125", 1), nil, false},
		{strings.Replace(prefix, `"stop":"max_tokens",`, "", 1) + ledger, nil, false},
		{prefix + strings.Replace(ledger, `["r1"]`, `["r2"]`, 1), nil, false},
	} {
		g, s := nativeBatchReader(1, nil)
		io.WriteString(s, tc.events)
		err := g.accept(s, []byte("fixture-only-key"), tc.runErr)
		if err == nil || errors.Is(g.failure(err), ErrBatchCutoff) != tc.recoverable || len(g.answers) != 0 {
			t.Errorf("unexpected treatment of a missing answer: %v, %+v", err, g.stats)
		}
		if tc.recoverable && (!errors.Is(err, errNoBatchReplies) || g.stats.CostUSD != 0.125 || g.stats.OutputTokens != 100) {
			t.Error("lost usage or terminal status")
		}
	}
}

func TestBatchCutoffsRequireEverySlotToHaveOneRecordedTurn(t *testing.T) {
	const first = `{"type":"argus_started","agent":"r1","index":0}
{"type":"argus_started","agent":"r2","index":1}
`
	const turn = `{"type":"argus_turn","agent":"r1","stop":"max_tokens","usage":{"input_tokens":12,"output_tokens":100}}
`
	const last = `{"type":"argus_failed","agent":"r1"}
{"type":"argus_failed","agent":"r2"}
{"type":"argus_partial","agents":["r1","r2"],"failed":["r1","r2"],"cost_usd":0.125}`
	other := strings.Replace(turn, "r1", "r2", 1)
	for _, prefix := range []string{turn + other, turn, turn + turn, turn + strings.Replace(other, `"stop":"max_tokens",`, "", 1)} {
		g, s := nativeBatchReader(2, nil)
		io.WriteString(s, first+prefix+last)
		err := g.accept(s, []byte("fixture-only-key"), nil)
		if err == nil || errors.Is(err, ErrBatchCutoff) != (prefix == turn+other) || len(g.answers) != 0 {
			t.Errorf("unexpected recovery: %v", err)
		}
	}
}

func TestBatchNativeCountDiscardedUsage(t *testing.T) {
	const events = `{"type":"argus_started","agent":"r1","index":0}
{"type":"argus_started","agent":"r2","index":1}
{"type":"argus_turn","agent":"r1","stop":"max_tokens","usage":{"input_tokens":12,"output_tokens":100,"reasoning_tokens":95}}
{"type":"argus_failed","agent":"r1"}
{"type":"argus_turn","agent":"r2","usage":{"input_tokens":11,"output_tokens":21,"reasoning_tokens":5}}
{"type":"argus_answer","agent":"r2","text":"ok"}
{"type":"argus_partial","agents":["r1","r2"],"failed":["r1"],"cost_usd":0.125}`
	var last Activity
	g, s := nativeBatchReader(2, func(a Activity) { last = a })
	io.WriteString(s, events)
	if err := g.accept(s, []byte("fixture-only-key"), nil); err != nil {
		t.Fatal(err)
	}
	if g.batch.ended != 1 || g.stats.Workers != 1 || g.stats.ProviderTurns != 2 || g.stats.Cutoffs != 1 || g.stats.ReasoningTokens != 100 || g.stats.OutputTokens != 121 || g.stats.InputTokens != 23 || last.Active != 0 || last.Responses != 2 || last.Workers != 1 {
		t.Fatalf("unexpected usage %+v with active=%d", g.stats, last.Active)
	}
	if err := g.stats.add(Stats{Workers: 1, InputTokens: 12, OutputTokens: 10, ReasoningTokens: 3, ProviderTurns: 1}); err != nil {
		t.Fatal(err)
	}
	if g.stats.Workers != 2 || g.stats.ProviderTurns != 3 || g.stats.Cutoffs != 1 || g.stats.OutputTokens != 131 || g.stats.ReasoningTokens != 103 {
		t.Fatalf("retried usage %+v", g.stats)
	}
	data, err := json.Marshal(g.stats)
	if err != nil || strings.Contains(string(data), "Reasoning") || strings.Contains(string(data), "Cutoffs") || strings.Contains(string(data), "ProviderTurns") {
		t.Fatal("diagnostics leaked into benchmark evidence")
	}
}

func TestBatchNativeFailureRecordOrder(t *testing.T) {
	const start = `{"type":"argus_started","agent":"r1","index":0}` + "\n"
	const failed = `{"type":"argus_failed","agent":"r1"}` + "\n"
	const turn = `{"type":"argus_turn","agent":"r1","usage":{"input_tokens":1,"output_tokens":3,"reasoning_tokens":2}}` + "\n"
	const ledger = `{"type":"argus_partial","agents":["r1"],"failed":["r1"],"cost_usd":0.01}`
	g, s := nativeBatchReader(1, nil)
	io.WriteString(s, start+turn+failed+ledger)
	got, err := s.summarize()
	if err != nil || got.Workers != 0 || got.ProviderTurns != 1 || got.ReasoningTokens != 2 || g.batch.ended != 1 {
		t.Fatal("valid failure lost measured usage")
	}
	for _, bad := range []string{
		failed + failed + ledger,
		failed + turn + ledger,
		failed + `{"type":"argus_answer","agent":"r1","text":"late"}` + "\n" + ledger,
		failed + `{"type":"argus_batch","agents":["r1"],"cost_usd":0.01}`,
		turn + ledger,
		strings.Replace(turn, `"reasoning_tokens":2`, `"reasoning_tokens":4`, 1) + failed + ledger,
		strings.Replace(turn, `"usage"`, `"stop":"other","usage"`, 1) + failed + ledger,
		strings.Replace(turn, `"usage"`, `"stop":"max_tokens","usage"`, 1) + `{"type":"argus_batch","agents":["r1"],"cost_usd":0.01}`,
	} {
		_, s := nativeBatchReader(1, nil)
		io.WriteString(s, start+bad)
		if _, err := s.summarize(); err == nil {
			t.Fatal("accepted inconsistent event stream")
		}
	}
}

func TestBatchNativeQueuedAssignments(t *testing.T) {
	const count = 512
	ids := make([]string, count)
	g, s := nativeBatchReader(count, nil)
	for i := range count {
		id := fmt.Sprintf("r%d", i)
		ids[i] = id
		fmt.Fprintf(s, `{"type":"argus_started","agent":%q,"index":%d}
{"type":"argus_turn","agent":%q,"usage":{"input_tokens":1,"output_tokens":1}}
{"type":"argus_answer","agent":%q,"text":"ok"}
`, id, i, id, id)
	}
	roster, _ := json.Marshal(ids)
	fmt.Fprintf(s, `{"type":"argus_batch","agents":%s,"cost_usd":0.01}`, roster)
	if err := g.accept(s, []byte("fixture-only-key"), nil); err != nil || g.stats.ProviderTurns != count || len(g.answers) != count {
		t.Fatalf("lost queued assignments: %v", err)
	}
}

func TestBatchDiagnosticsOverflow(t *testing.T) {
	for _, initial := range []Stats{{ProviderTurns: math.MaxInt}, {ReasoningTokens: math.MaxInt}, {Cutoffs: math.MaxInt}} {
		got := initial
		if err := got.add(Stats{ProviderTurns: 1, ReasoningTokens: 1, Cutoffs: 1}); err == nil || got != initial {
			t.Fatal("usage overflow not rejected atomically")
		}
	}
}
