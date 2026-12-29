package harness

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

const batchTestModel = "heimdallm/example/demo"

func batchTestConfig(n int) Config {
	return Config{Team: n, Depth: "standard", Budget: 1, FileOnly: true, EvidenceOnly: true}
}

func TestBatchArgumentsAndEnvelope(t *testing.T) {
	ctx := t.Context()
	tasks := []string{"First fixture\nwith \"quotes\" and <tags>", "  Second Δ\t", "First fixture\nwith \"quotes\" and <tags>"}
	wire, err := batchGoal(ctx, tasks, maxBatchInput, maxBatchJSON)
	if err != nil || !strings.HasPrefix(wire, "ARGUS_BATCH_V1\n") {
		t.Fatal("missing batch marker")
	}
	body, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(wire, batchPrefix))
	if err != nil {
		t.Fatal(err)
	}
	src := bytes.NewReader(body)
	z, err := gzip.NewReader(src)
	if err != nil {
		t.Fatal(err)
	}
	z.Multistream(false)
	data, err := io.ReadAll(io.LimitReader(z, maxBatchJSON+1))
	want, _ := json.Marshal(map[string][]string{"tasks": tasks})
	if err != nil || z.Close() != nil || src.Len() != 0 || !bytes.Equal(data, want) {
		t.Fatal("tasks or their order changed on the wire")
	}
	if again, err := batchGoal(ctx, tasks, len(wire), len(data)); err != nil || again != wire {
		t.Fatal("an exactly full envelope should be deterministic and accepted")
	}
	for _, limits := range [][2]int{{len(wire) - 1, len(data)}, {len(wire), len(data) - 1}} {
		if wire, err := batchGoal(ctx, tasks, limits[0], limits[1]); !errors.Is(err, errBatchInput) || wire != "" {
			t.Fatal("oversized envelope returned to the launcher")
		}
	}
	cfg := batchTestConfig(len(tasks))
	args := cfg.Command(ctx, "unused", cfg.runArgs("-", batchTestModel, "")).Args
	if want := []string{FileOnlyLauncher, "--evidence-only", "run", "--json", "--model", batchTestModel,
		"--agent-model", batchTestModel + "=review", "--agents-max", "3", "--agents-depth", "1", "--review", "any",
		"--git", "local", "--no-mcp", "--no-web", "--no-memory", "--mode", "plan", "--no-recon",
		"--budget-usd", "1", "--", "-"}; !slices.Equal(args, want) {
		t.Fatal("batch command must use the fixed evidence-only launcher and stdin")
	}
}

func TestBatchInvalidInputs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	valid := batchTestConfig(1)
	if valid.validate(true, 1) != nil || valid.ValidateMixed() == nil || valid.Validate() == nil {
		t.Fatal("a one-task batch changed the review team minimum")
	}
	check := func(ctx context.Context, cfg Config, model string, tasks []string) {
		t.Helper()
		answers, stats, err := Batch(ctx, cfg, "", "", "", "", model, tasks)
		if err == nil || answers != nil || stats != (Stats{Error: true}) || strings.Contains(err.Error(), "PRIVATE") ||
			strings.Contains(err.Error(), "checkout") {
			t.Fatal("invalid batch reached preflight or exposed request data")
		}
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.FileOnly = false },
		func(c *Config) { c.EvidenceOnly = false },
		func(c *Config) { c.Image = "test:latest" },
		func(c *Config) { c.Team = 2 },
		func(c *Config) { c.Team = 0 },
		func(c *Config) { c.Depth = "unsupported" },
		func(c *Config) { c.Budget = 0 },
		func(c *Config) { c.Budget = -1 },
		func(c *Config) { c.Budget = math.Inf(1) },
		func(c *Config) { c.Budget = math.NaN() },
	} {
		cfg := valid
		change(&cfg)
		check(ctx, cfg, batchTestModel, []string{"PRIVATE"})
	}
	for _, tasks := range [][]string{nil, {""}, {"  "}, {"PRIVATE\x00"}, {"PRIVATE\xff"}, make([]string, 257)} {
		check(ctx, batchTestConfig(len(tasks)), batchTestModel, tasks)
	}
	check(ctx, valid, Model, []string{"PRIVATE"})
	check(context.Background(), valid, batchTestModel, []string{"PRIVATE"})
	cancel()
	check(ctx, valid, batchTestModel, []string{"PRIVATE"})
}

const (
	batchStart  = `{"type":"argus_started","agent":"r1","index":0}` + "\n"
	batchText   = `{"type":"text","agent":"r1","text":"first answer"}` + "\n"
	batchReply  = `{"type":"response","agent":"r1","usage":{"input_tokens":3,"cache_read_tokens":1,"cache_write_5m_tokens":2,"cache_write_1h_tokens":4,"output_tokens":2,"reasoning_tokens":1},"hit_ratio":0.1,"stop":"end_turn"}` + "\n"
	batchLedger = `{"type":"argus_batch","agents":["r1"],"cost_usd":0.75}`
)

func replayBatch(t *testing.T, count int, body string, runErr error, progress func(Activity)) (*group, error) {
	t.Helper()
	g := &group{config: batchTestConfig(count), model: batchTestModel, batch: newBatchEvidence(count)}
	stream := &Stream{mixedModel: g.model, mixedWorkers: count, batch: g.batch, Progress: progress}
	// Exercise both fragmented input and a final record without a newline.
	for len(body) > 0 {
		n := min(len(body), 79)
		if wrote, err := io.WriteString(stream, body[:n]); err != nil || wrote != n {
			t.Fatal("failed to drain stream")
		}
		body = body[n:]
	}
	err := g.accept(stream, []byte("fixture-only-key"), runErr)
	return g, err
}

func TestBatchReordersEarlyRepliesAndReportsActiveCounts(t *testing.T) {
	body := `{"type":"notice","agent":"main","level":"info","message":"fixture"}
{"type":"argus_started","agent":"r2","index":1}
{"type":"reset","agent":"r1"}
{"type":"thinking","agent":"r1","text":"discarded"}
{"type":"text","agent":"r1","text":"discarded"}
{"type":"reset","agent":"r1"}
` + batchText + batchReply + batchStart + `{"type":"text","agent":"r2","model":"example/demo","text":"second "}
{"type":"text","agent":"r2","model":"heimdallm/example/demo","text":"answer"}
{"type":"response","agent":"r2","usage":{"cache_read_tokens":5,"output_tokens":3},"stop":""}
{"type":"argus_batch","agents":["r1","r2"],"cost_usd":1}`
	var history []Activity
	g, err := replayBatch(t, 2, body, nil, func(a Activity) { history = append(history, a) })
	if err != nil || !slices.Equal(g.batch.ordered(g.answers), []string{"first answer", "second answer"}) {
		t.Fatalf("failed to bind early reply to the correct task: %v", err)
	}
	want := Stats{Workers: 2, Steps: 2, InputTokens: 15, CacheReads: 6, OutputTokens: 5, CostUSD: 1}
	if g.stats != want {
		t.Fatalf("incorrect batch usage: %+v", g.stats)
	}
	var prev Activity
	for i, a := range history {
		if a.Group != 0 || a.Expected != 2 || a.Started < prev.Started || a.Started > 2 ||
			a.Active != a.Started-a.Workers || a.Active < 0 || a.Workers != a.Responses ||
			a.Events <= prev.Events || a.Done != (i == len(history)-1) {
			t.Fatalf("inconsistent progress: %+v", a)
		}
		prev = a
	}
	if !prev.Done || prev.Workers != 2 || prev.Active != 0 || prev.InputTokens != 15 || prev.OutputTokens != 5 ||
		len(prev.Agents) != 2 || history[0].Started != 1 || history[0].Active != 1 || history[0].Agents[0].Replied {
		t.Fatal("missing or mutable batch progress")
	}
	raw, _ := json.Marshal(history)
	if bytes.Contains(raw, []byte("r1")) || bytes.Contains(raw, []byte("discarded")) || bytes.Contains(raw, []byte("answer")) {
		t.Fatal("progress exposed private output or agent names")
	}
}

func TestBatchRejectsIncompleteAndUnsafeStreams(t *testing.T) {
	good := batchStart + batchText + batchReply + batchLedger
	replace := func(from, to string) string {
		t.Helper()
		if !strings.Contains(good, from) {
			t.Fatal("missing fixture fragment")
		}
		return strings.Replace(good, from, to, 1)
	}
	for name, body := range map[string]string{
		"missing start":         replace(batchStart, ""),
		"missing index":         replace(`,"index":0`, ""),
		"negative index":        replace(`"index":0`, `"index":-1`),
		"index out of range":    replace(`"index":0`, `"index":1`),
		"duplicate start":       batchStart + good,
		"wrong id":              replace(`"r1"`, `"other"`),
		"bad id":                strings.ReplaceAll(good, "r1", "bad id"),
		"coordinator":           strings.ReplaceAll(good, "r1", "main"),
		"no text":               replace(batchText, ""),
		"empty text":            replace("first answer", "  "),
		"uncommitted":           replace(batchReply, ""),
		"repeated response":     replace(batchReply, batchReply+batchReply),
		"post-response reset":   replace(batchReply, batchReply+`{"type":"reset","agent":"r1"}`+"\n"),
		"extra turn":            replace(batchReply, batchReply+batchText),
		"echo":                  replace("first answer", "fixture-only-key"),
		"overflow":              replace("first answer", strings.Repeat("x", answerSize+1)),
		"invalid utf8":          replace("first answer", "\xff"),
		"no input":              replace(batchReply, `{"type":"response","agent":"r1","usage":{"output_tokens":2}}`+"\n"),
		"no output":             replace(`"output_tokens":2`, `"output_tokens":0`),
		"negative":              replace(`"input_tokens":3`, `"input_tokens":-1`),
		"tool request":          replace("end_turn", "tool_use"),
		"refusal":               replace("end_turn", "refusal"),
		"truncated":             replace("end_turn", "max_tokens"),
		"unexpected call field": replace(`"stop"`, `"tool_calls":[{}],"stop"`),
		"tool start":            `{"type":"tool_start","agent":"r1"}` + "\n" + good,
		"tool end":              `{"type":"tool_end","agent":"r1"}` + "\n" + good,
		"model drift":           replace(`"stop"`, `"model":"example/other","stop"`),
		"fallback":              `{"type":"notice","agent":"","message":"Fallback model selected"}` + "\n" + good,
		"failure":               `{"type":"error","message":"fixture-only-key"}` + "\n" + good,
		"malformed":             "{\n" + good,
		"coordinator result":    replace(batchLedger, `{"type":"result","steps":1,"error":"","cost_usd":0.1}`),
		"missing ledger":        replace(batchLedger, ""),
		"duplicate ledger":      good + "\n" + batchLedger,
		"extra events":          good + "\n" + batchStart,
		"swapped identity":      replace(`["r1"]`, `["r2"]`),
		"extra agent":           replace(`["r1"]`, `["r1","r1"]`),
		"missing charge":        replace(`,"cost_usd":0.75`, ""),
		"invalid charge":        replace("0.75", "null"),
		"negative charge":       replace("0.75", "-1"),
		"overflow charge":       replace("0.75", "1e500"),
		"over budget":           replace("0.75", "1.000001"),
		"subscription":          replace(`"cost_usd"`, `"plan":true,"cost_usd"`),
	} {
		t.Run(name, func(t *testing.T) {
			var completed bool
			g, err := replayBatch(t, 1, body, nil, func(a Activity) { completed = completed || a.Done })
			if err == nil || g.answers != nil || completed || strings.Contains(g.failure(err).Error(), "fixture-only-key") {
				t.Fatal("invalid output was returned, reported complete or disclosed private data")
			}
		})
	}
	g, err := replayBatch(t, 1, good, errors.New("fixture-only-key"), nil)
	if err == nil || g.answers != nil || strings.Contains(err.Error(), "fixture-only-key") || g.stats.CostUSD != .75 || g.stats.InputTokens != 10 {
		t.Fatal("failed process exposed output or lost measured usage")
	}
}

func TestBatchBijectionAndMaximum(t *testing.T) {
	const count = 256
	var body strings.Builder
	ids := make([]string, count)
	for i := count - 1; i >= 0; i-- {
		id := fmt.Sprintf("worker-%03d", i)
		ids[i] = id
		fmt.Fprintf(&body, `{"type":"argus_started","agent":%q,"index":%d}
{"type":"text","agent":%q,"text":%q}
{"type":"response","agent":%q,"usage":{"input_tokens":2,"output_tokens":1}}
`, id, i, id, id, id)
	}
	beforeLedger := body.String()
	ledger := func(agents []string) string {
		raw, _ := json.Marshal(agents)
		return beforeLedger + `{"type":"argus_batch","agents":` + string(raw) + `,"cost_usd":0}`
	}
	var final Activity
	g, err := replayBatch(t, count, ledger(ids), nil, func(a Activity) { final = a })
	if err != nil || g.stats.CheckMixed(count) != nil || g.stats.Workers != count ||
		!slices.Equal(g.batch.ordered(g.answers), ids) || !final.Done || final.Started != count ||
		final.Active != 0 || final.Expected != count || len(final.Agents) != count {
		t.Fatalf("maximum team lost assigned work: %v", err)
	}
	swapped := slices.Clone(ids)
	swapped[0], swapped[1] = swapped[1], swapped[0]
	for _, bad := range []string{
		ledger(swapped),
		strings.Replace(ledger(ids), `"index":255`, `"index":254`, 1),
		strings.Replace(ledger(ids), ids[255], ids[254], 1),
	} {
		if g, err := replayBatch(t, count, bad, nil, nil); err == nil || g.answers != nil {
			t.Fatal("a worker ID or task index was reassigned")
		}
	}
}

func TestBatchInterruptedAfterTwentyReplies(t *testing.T) {
	const n = 128
	var buf strings.Builder
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("r%d", i)
		fmt.Fprintf(&buf, `{"type":"argus_started","agent":%q,"index":%d}`+"\n", ids[i], i)
	}
	for i, id := range ids {
		if i == 20 {
			fmt.Fprintf(&buf, `{"type":"response","agent":%q,"usage":{"input_tokens":10,"output_tokens":8192},"stop":"max_tokens"}`+"\n", id)
		}
		fmt.Fprintf(&buf, `{"type":"text","agent":%q,"text":%q}
{"type":"response","agent":%q,"usage":{"input_tokens":5,"output_tokens":6},"stop":"end_turn"}
`, id, id, id)
	}
	roster, _ := json.Marshal(ids)
	fmt.Fprintf(&buf, `{"type":"argus_batch","agents":%s,"cost_usd":0.75}`, roster)
	cfg := batchTestConfig(n)
	var last Activity
	cfg.Progress = func(a Activity) { last = a }
	calls := 0
	answers, stats, err := runBatchAttempts(t.Context(), cfg, ids, func(c Config, tasks []string) ([]string, Stats, error) {
		calls++
		body := buf.String()
		if calls > 1 {
			if calls != 2 || !slices.Equal(tasks, []string{"r20"}) || c.Team != 1 || c.Budget != .25 {
				t.Fatal("wrong retry")
			}
			body = batchStart + strings.Replace(batchText, "first answer", "replacement", 1) + batchReply + strings.Replace(batchLedger, "0.75", "0.125", 1)
		}
		g, err := replayBatch(t, c.Team, body, nil, c.Progress)
		if err != nil {
			t.Fatal(err)
		}
		return g.batch.ordered(g.answers), g.stats, nil
	})
	if err != nil || calls != 2 || stats.Workers != n || stats.CostUSD != .875 || stats.OutputTokens != n*6+8192+2 || !last.Done || last.Active != 0 || last.Retrying != 1 || last.Workers != n || last.Started != n {
		t.Fatalf("recovery failed: %v %+v", err, stats)
	}
	ids[20] = "replacement"
	if !slices.Equal(answers, ids) {
		t.Fatal("changed an unrelated slot or accepted the continuation")
	}
}

func TestBatchPartialLedger(t *testing.T) {
	prefix := batchStart + batchText + batchReply + `{"type":"argus_started","agent":"r2","index":1}
{"type":"text","agent":"r2","text":"uncommitted"}
`
	ledger := `{"type":"argus_partial","agents":["r1","r2"],"failed":["r2"],"cost_usd":0.5}`
	g, err := replayBatch(t, 2, prefix+ledger, nil, nil)
	if err != nil || g.stats.Workers != 1 || !slices.Equal(g.batch.ordered(g.answers), []string{"first answer", ""}) {
		t.Fatalf("partial roster %v", err)
	}
	for _, bad := range []string{"", strings.Replace(ledger, "argus_partial", "argus_batch", 1), strings.Replace(ledger, `["r2"]`, `["r1"]`, 1), strings.Replace(ledger, `["r2"]`, `["unknown"]`, 1), strings.Replace(ledger, `["r2"]`, `["r2","r2"]`, 1)} {
		if _, e := replayBatch(t, 2, prefix+bad, nil, nil); e == nil {
			t.Fatal("accepted inconsistent roster")
		}
	}
}

func TestBatchNeverReplaysUnreconciledOrExhaustedSession(t *testing.T) {
	for _, first := range []error{errStream, errDrift, context.Canceled, nil} {
		calls := 0
		_, _, err := runBatchAttempts(t.Context(), batchTestConfig(2), []string{"a", "b"}, func(Config, []string) ([]string, Stats, error) {
			calls++
			return []string{"ok", ""}, Stats{CostUSD: 1, Workers: 1}, first
		})
		if calls != 1 || !errors.Is(err, first) {
			t.Fatal("retried without budget or successful ledger")
		}
	}
}
