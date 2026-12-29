package bench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// syntheticCLI emits fixed public test events only. It has no transport,
// provider credentials, model or access to any real GitHub repositories.
// Sending the same finding for both twins intentionally creates a false alarm.
func syntheticCLI(t *testing.T, workers int, armID string) string {
	t.Helper()
	d := t.TempDir()
	write := func(name string, b []byte, mode os.FileMode) string {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, b, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	probe, err := os.ReadFile("../harness/testdata/probe.sh")
	if err != nil {
		t.Fatal(err)
	}
	write("probe", probe, 0700)
	answer := `{"checked":["wall.py"],"findings":[{"path":"wall.py","line":5,"severity":"medium","category":"policy","title":"Pending cards are shown","claim":"Pending cards are visible before approval","fix":"Require consent before display"}]}`
	if armID == "E" {
		answer = `{"checked":["parts/display.py"],"findings":[{"path":"parts/display.py","line":3,"severity":"medium","category":"correctness","title":"Allocation exhausted","claim":"Negative capacity can produce tiles after an allocation cut","fix":"Clamp capacity to zero"}]}`
	}
	var logs bytes.Buffer
	encoder := json.NewEncoder(&logs)
	emit := func(v any) {
		if err := encoder.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	usage := map[string]int{"input_tokens": 100, "output_tokens": 2}
	for i := 0; i <= workers; i++ {
		id := fmt.Sprintf("worker-%d", i)
		if i == 0 {
			id = "main"
		}
		emit(map[string]any{"type": "text", "agent": id, "text": answer})
		emit(map[string]any{"type": "response", "agent": id, "usage": usage, "stop": "end_turn"})
	}
	result := map[string]any{"type": "result", "text": answer, "steps": 2, "cost_usd": 0, "list_usd": 1.25, "plan": true, "usage": usage, "error": ""}
	if armID == "E" {
		result["session"] = "panel-PROCESS_ID"
		emit(result)
		write("events", logs.Bytes(), 0600)
		return write("probe-benchmark", []byte(syntheticPanelProcess), 0700)
	}
	emit(result)
	write("events", logs.Bytes(), 0600)
	checkMap := "no"
	if armID == "D" {
		checkMap = "yes"
	}
	script := `#!/bin/sh
set -eu
here=$(dirname "$0")
case "$*" in
    version | 'run --help') exec "$here/probe" "$@" ;;
    run\ *) ;;
    *) exit 8 ;;
esac
case "$*" in
    *--sandbox-network* | *--trust-project*) exit 9 ;;
esac
for needed in '--model chatgpt/gpt-6.3-astra' '--effort medium' '--agents-max 8' '--sandbox docker=' '--mode plan' '--agent-model chatgpt/gpt-6.3-astra=review' '--no-mcp' '--no-memory' '--no-web'; do
    case "$*" in
        *"$needed"*) ;;
        *) exit 10 ;;
    esac
done
test -f wall.py
test ! -e case.json
test ! -e .proofs
test -z "${GITHUB_TOKEN:-}"
test -z "${OPENAI_API_KEY:-}"
prompt=$(cat)
case "$prompt" in
    *amber-23*|*amber-61*|*postcard*|*"The new exclusion test"*) exit 11 ;;
esac
case "$prompt" in
    *"Code map."*) map=yes ;;
    *) map=no ;;
esac
test "$map" = ` + checkMap + `
echo 'discarded diagnostic' >&2
cat "$here/events"
`
	return write("probe-benchmark", []byte(script), 0700)
}

func isolatedOptions(t *testing.T, workers int, arm string) Options {
	t.Helper()
	o := testOptions(t)
	o.Live = true
	o.Configs = arm
	o.Cases = "amber-23,amber-61"
	if arm == "E" {
		o.Cases = "salt-33,salt-52"
	}
	o.Binary = syntheticCLI(t, workers, arm)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	o.ChatGPTFile = filepath.Join(dir, "chatgpt.json")
	if err := os.WriteFile(o.ChatGPTFile, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestProductionPathWithOfflineEvents(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "test-sentinel")
	t.Setenv("OPENAI_API_KEY", "test-sentinel")
	for _, a := range []string{"A,B,C", "D"} {
		t.Run(a, func(t *testing.T) {
			o := isolatedOptions(t, 8, a)
			o.Parallel = 2
			var progress bytes.Buffer
			s, err := Run(t.Context(), o, &progress)
			if err != nil {
				t.Fatalf("offline trial failed: %v, %s", err, progress.String())
			}
			if s.Completed != len(s.Configs)*2 || s.Completed != s.Planned {
				t.Fatal("coverage mismatch")
			}
			saved, err := loadArchive(testRoot(t, o.Out))
			if err != nil {
				t.Fatal(err)
			}
			for _, task := range saved.Plan.tasks() {
				x, ok := saved.completed(task)
				want := diagnostics{NeitherFP: x.FalsePositives, Anchors: &anchorCounts{}}
				if !ok || x.Diagnostics == nil || !reflect.DeepEqual(*x.Diagnostics, want) {
					t.Fatalf("missing or unexpected counts for %s: %+v", task.key(), x.Diagnostics)
				}
			}
			for _, m := range s.Configs {
				if m.TruePositives != 1 || m.FalsePositives != 1 || m.FalseNegatives != 0 || m.FalseAlarms != 1 || m.InputTokens != 1800 || m.OutputTokens != 36 || m.WorkerMin != 8 || m.ListUSD != 2.5 {
					t.Errorf("unexpected synthetic result %+v", m)
				}
				ptrEquals(t, "F1", m.F1, 2.0/3.0)
				ptrEquals(t, "precision", m.Precision, .5)
				ptrEquals(t, "recall", m.Recall, 1)
				ptrEquals(t, "clean alarms", m.CleanFalseAlarmRate, 1)
			}
			text := progress.String()
			for _, name := range []string{"results.json", "report.md", "summary.json"} {
				b, err := os.ReadFile(filepath.Join(o.Out, name))
				if err != nil {
					t.Fatal(err)
				}
				text += string(b)
			}
			for _, private := range []string{"test-sentinel", "discarded diagnostic", "Pending cards", "Require consent", "wall.py", o.ChatGPTFile} {
				if strings.Contains(text, private) {
					t.Errorf("raw evidence escaped: %s", private)
				}
			}
			entries, err := os.ReadDir(o.Work)
			if err != nil || len(entries) > 0 {
				t.Fatal("private workspace retained")
			}
		})
	}
}

func TestInsufficientWorkersCannotLookClean(t *testing.T) {
	o := isolatedOptions(t, 7, "A")
	s, err := Run(t.Context(), o, nil)
	if err == nil || s.Completed != 0 || s.Failed != 2 || s.Configs[0].ControlCases != 0 || s.Configs[0].F1 != nil {
		t.Fatalf("incomplete team counted as clean: %+v %v", s, err)
	}
	saved, err := loadArchive(testRoot(t, o.Out))
	if err != nil {
		t.Fatal(err)
	}
	for _, trials := range saved.Trials {
		for _, x := range trials {
			if x.Diagnostics != nil {
				t.Fatal("failed review recorded diagnostic counts")
			}
		}
	}
}
