package bench

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

func TestFailureCodesDoNotLeakOutput(t *testing.T) {
	stats := harness.Stats{Workers: 7}
	for _, tc := range []struct{ msg, code string }{
		{"The coordinator returned no valid structured assessment.", "coordinator_answer"},
		{"Only 5 of 8 required worker assessments were usable.", "worker_answers"},
		{"only 7 of 8 required review workers responded", "workers"},
		{"The read-only review process did not finish successfully.", "cli"},
		{"The checkout moved during review.", "checkout"},
		{"The isolated reviewer profile is unavailable.", "credentials"},
		{"No verifiable change was available.", "diff"},
		{"Sleipnir did not report the requested subscription route", "subscription"},
		{"Sleipnir did not report a complete run", "missing_result"},
		{"Sleipnir changed the requested model or effort", "model_drift"},
		{"Sleipnir recorded an error or unfinished work", "unfinished"},
		{"invalid Sleipnir event stream", "stream"},
		{"Only 5 of 8 required worker assessments were usable. raw provider detail", "run"},
		{"Only 8 of 8 required worker assessments were usable.", "run"},
		{"Only 5 of 99 required worker assessments were usable.", "run"},
		{"unexpected raw response with local paths", "run"},
	} {
		code, usable := classifyFailure(errors.New(tc.msg), stats, 8)
		if code != tc.code || ((code == "worker_answers") != (usable != nil)) || (usable != nil && *usable != 5) {
			t.Fatalf("expected %s, got %s %v", tc.code, code, usable)
		}
	}
	for err, code := range map[error]string{context.Canceled: "interrupted", context.DeadlineExceeded: "timeout"} {
		if got, _ := classifyFailure(err, stats, 8); got != code {
			t.Fatalf("expected %s, got %s", code, got)
		}
	}
}

func TestFailureCodeCheckpointCompatibility(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A"
	o.Limit = 1
	a := newTestArchive(t, o)
	task := a.Plan.tasks()[0]
	row := goodAttempt(task)
	row.score = score{}
	row.Failure = "run"
	next := row
	next.Failure, next.UsableWorkers = classifyFailure(errors.New("Only 5 of 8 required worker assessments were usable."), row.Stats, 8)
	a.Trials[task.key()] = []attempt{row, next}
	root := testRoot(t, o.Out)
	if err := saveJSON(root, "results.json", a); err != nil {
		t.Fatal(err)
	}
	check, err := loadArchive(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := check.writeReports(root)
	if err != nil {
		t.Fatal(err)
	}
	m := s.Configs[0]
	if m.Failures["run"] != 1 || m.Failures["worker_answers"] != 1 || m.Attempts != 2 || m.Failed != 1 {
		t.Fatal("failure counts lost")
	}
}

func TestPanelFailureCodes(t *testing.T) {
	o := testOptions(t)
	o.Configs = "E"
	a := newTestArchive(t, o)
	for sentinel, code := range map[error]string{
		harness.ErrPanelSession:  "panel_session",
		harness.ErrPanelEvidence: "panel_evidence",
		harness.ErrPanelWorkers:  "panel_workers",
	} {
		got, usable := classifyFailure(fmt.Errorf("untrusted stderr: %w", sentinel), harness.Stats{Error: true}, 8)
		if got != code || usable != nil || arms[3].validFailure(code, false) || !a.Plan.Arms[0].validFailure(code, false) {
			t.Fatal("panel failure escaped its route or had the wrong code", code)
		}
		key := a.Plan.tasks()[0].key()
		a.Trials[key] = append(a.Trials[key], attempt{Failure: code, StartedAt: time.Now()})
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	requireRoundTrip(t, a.summarize(time.Now()))
}
