package harness

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func nativeBatchReader(n int, progress func(Activity)) (*group, *Stream) {
	g := &group{config: Config{Team: n, Budget: 1, Depth: "standard", FileOnly: true, EvidenceOnly: true}, model: "heimdallm/example/batch", batch: newBatchEvidence(n)}
	g.batch.native = true
	return g, &Stream{mixedModel: g.model, mixedWorkers: n, batch: g.batch, Progress: progress}
}

// Docker's offline confined build passes the actual pinned session's output
// across the package boundary. No credentials, checkout, or network required.
func TestBatchNativeRelease(t *testing.T) {
	path := os.Getenv("ARGUS_NATIVE_REPLAY")
	if path == "" {
		t.Skip("provided by the confined image build")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var last Activity
	g, s := nativeBatchReader(128, func(a Activity) { last = a })
	if _, err = io.Copy(s, f); err != nil {
		t.Fatal(err)
	}
	if err = g.accept(s, []byte("synthetic-only-key"), nil); err != nil {
		t.Fatal(err)
	}
	if !last.Done || last.Active != 0 || last.Responses != 128 || last.Workers != 128 || g.stats.CostUSD != 128.0/1024 || g.stats.OutputTokens != 128*8 || g.stats.InputTokens != 128*20 {
		t.Fatal("correction counted incorrectly")
	}
	for i, a := range g.batch.ordered(g.answers) {
		if a != fmt.Sprintf(`{"checked":["src/file-%03d.go"],"findings":[]}`, i) {
			t.Fatal("incorrect assignment or provisional text")
		}
	}
}

func TestBatchNativeTurnsAreNotFinalAnswers(t *testing.T) {
	start := `{"type":"argus_started","agent":"r1","index":0}` + "\n"
	turn := `{"type":"argus_turn","agent":"r1","usage":{"input_tokens":12,"output_tokens":6}}` + "\n"
	answer := `{"type":"argus_answer","agent":"r1","text":"final"}` + "\n"
	ledger := `{"type":"argus_batch","agents":["r1"],"cost_usd":0.5}`
	g, s := nativeBatchReader(1, func(a Activity) {
		if a.Responses <= 2 && a.Events <= 3 && (a.Workers != 0 || a.Active != 1) {
			t.Error("intermediate turn credited")
		}
	})
	io.WriteString(s, start+turn+turn+answer+ledger)
	if err := g.accept(s, []byte("fixture-only-key"), nil); err != nil || g.stats.InputTokens != 24 || g.stats.OutputTokens != 12 || g.stats.Workers != 1 || g.answers["r1"] != "final" {
		t.Fatal("incorrect final response")
	}
	for _, body := range []string{answer, turn, turn + answer + answer, turn + answer + turn, turn + strings.Replace(answer, "r1", "r2", 1), turn + strings.Replace(answer, "argus_answer", "text", 1), turn + strings.Replace(answer, "final", "", 1)} {
		g, s := nativeBatchReader(1, nil)
		io.WriteString(s, start+body+ledger)
		if err := g.accept(s, []byte("fixture-only-key"), nil); err == nil || g.answers != nil {
			t.Fatal("invalid worker result accepted")
		}
	}
}
