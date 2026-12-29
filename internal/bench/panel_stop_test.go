package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

func TestPanelStopSanitized(t *testing.T) {
	valid := &harness.PanelFailure{Role: "coordinator", Stage: "stream", Reason: "no_output"}
	got := panelStopFrom(fmt.Errorf("never-store-this: %w", valid))
	if got == nil || *got != panelStop(*valid) {
		t.Fatal("lost typed failure")
	}
	valid.Role = "never-store-this"
	if got.Role != "coordinator" {
		t.Fatal("stored a pointer into the original error")
	}
	for _, err := range []error{nil, errors.New("no_output"), harness.ErrPanelSession, valid} {
		if panelStopFrom(err) != nil {
			t.Fatal("accepted an untyped or malformed error")
		}
	}
	var decoded panelStop
	data, err := json.Marshal(got)
	if err != nil || bytes.Contains(data, []byte("never-store-this")) || json.Unmarshal(data, &decoded) != nil || decoded != *got {
		t.Fatal("bad private diagnostic round trip")
	}
	for _, raw := range []string{
		`{"role":"worker","stage":"stream","reason":"no_output","text":"untrusted"}`,
		`{"role":"worker","stage":"stream","reason":"no_output","role":"worker"}`,
		`{"role":"worker","Stage":"stream","reason":"no_output"}`,
		`{"role":"worker","stage":"stream","reason":"start"}`,
		`{"role":"worker","stage":"stream","reason":null}`,
		`{"role":"worker","stage":"stream"}`,
		`{"role":"worker","stage":"stream","reason":"untrusted"}`,
	} {
		if json.Unmarshal([]byte(raw), &decoded) == nil {
			t.Fatal("invalid or ambiguous panel stop accepted")
		}
	}
}

func TestPanelStopHistory(t *testing.T) {
	o := testOptions(t)
	o.Configs, o.Limit = "E", 2
	a := measured(t, o)
	if a.panelStops() != "" {
		t.Fatal("reported nonexistent session failures")
	}
	task := a.Plan.tasks()[0]
	k := task.key()
	ok := a.Trials[k][0]
	old := attempt{StartedAt: time.Now(), Failure: "panel_session"}
	recent := old
	recent.PanelStop = &panelStop{Role: "worker", Stage: "result", Reason: "unfinished"}
	a.Trials[k] = []attempt{old, recent, ok}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	root := testRoot(t, freeze(t, a))
	reloaded, err := loadArchive(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := reloaded.writeReports(root)
	if err != nil || s.Retries != 2 || s.Failed != 0 || s.Completed != 2 {
		t.Fatal("changed reliability after reloading", err)
	}
	b, err := root.ReadFile("report.md")
	if err != nil || !strings.Contains(string(b), "|E|worker|result|unfinished|1|") || !strings.Contains(string(b), "|E|Unclassified|—|—|1|") {
		t.Fatal("missing stop coverage", err)
	}
	checkMarkdownTables(t, string(b))
	summary, err := root.ReadFile("summary.json")
	if err != nil || bytes.Contains(summary, []byte("panel_stop")) || bytes.Contains(summary, []byte("unfinished")) || !bytes.Contains(summary, []byte("panel_session")) {
		t.Fatal("aggregate format changed")
	}
	requireRoundTrip(t, s)
	for _, code := range []string{"", "timeout", "panel_evidence", "cleanup"} {
		a.Trials[k] = []attempt{ok}
		a.Trials[k][0].PanelStop = recent.PanelStop
		if code != "" {
			a.Trials[k][0].Failure = code
			a.Trials[k][0].score = score{}
		}
		if a.validateCounters() == nil {
			t.Fatal("misattributed failure", code)
		}
	}
	recent.PanelStop.Reason = "untrusted"
	a.Trials[k] = []attempt{recent}
	if a.validateCounters() == nil {
		t.Fatal("unvalidated stop label")
	}
	if strings.Contains(a.panelStops(), "untrusted") {
		t.Fatal("unsafe report value")
	}
}

func TestPanelFailureTypedFromProcess(t *testing.T) {
	o := isolatedOptions(t, 0, "E")
	if err := os.WriteFile(filepath.Join(filepath.Dir(o.Binary), "no-result"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Run(t.Context(), o, nil)
	if err == nil || s.Failed != 2 {
		t.Fatal("expected failed panel processes", err)
	}
	a, err := loadArchive(testRoot(t, o.Out))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.panelStops(), "|E|worker|stream|no_output|2|") {
		t.Fatal("lost typed process failure", a.panelStops())
	}
}
