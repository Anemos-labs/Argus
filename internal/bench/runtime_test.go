package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
)

func TestFileOnlyPlanAndCommand(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A,B,C,D,E"
	o.Limit = 2
	if o.FileOnly {
		t.Fatal("file-only must require opt-in")
	}
	ordinary := newTestArchive(t, o)
	dockerID, err := PlanID(o)
	if err != nil {
		t.Fatal(err)
	}
	o.FileOnly = true
	fileID, err := PlanID(o)
	if err != nil || fileID == dockerID {
		t.Fatal("runtime did not change plan identity", err)
	}
	a := newTestArchive(t, o)
	if !a.Plan.FileOnly || a.Plan.Corpus == ordinary.Plan.Corpus || identity(a.Plan).Fixtures != identity(ordinary.Plan).Fixtures {
		t.Fatal("runtime must change the plan while preserving fixture identity")
	}
	if a.Plan.Model != harness.Model || a.Plan.Effort != harness.Effort || len(a.Plan.tasks()) != 10 {
		t.Fatal("runtime changed the reviewer or trial count")
	}
	for _, task := range a.Plan.tasks() {
		cfg := task.reviewConfig(o)
		if task.sample.Image != "" || !cfg.FileOnly || cfg.Sleipnir != harness.FileOnlyBinary || cfg.Image != "" || cfg.Panel != (task.arm.ID == "E") {
			t.Fatalf("%s routed incorrectly", task.arm.ID)
		}
		hc := cfg.Harness()
		args, err := hc.RunArgs("-")
		if err != nil {
			t.Fatal(err)
		}
		// Inspect the command without starting a process or reading credentials.
		cmd := hc.Command(t.Context(), cfg.Sleipnir, args)
		if cmd.Path != harness.FileOnlyLauncher || slices.Contains(cmd.Args, "--sandbox") || !slices.Contains(cmd.Args, harness.Model) || !slices.Contains(cmd.Args, harness.Effort) {
			t.Fatalf("unexpected worker command for %s", task.arm.ID)
		}
	}
	o.Binary = harness.FileOnlyBinary
	explicit, err := PlanID(o)
	if err != nil || fileID != explicit {
		t.Fatal("pinned binary changed the file-only identity", err)
	}
	for _, bad := range []string{"", "wrapper", "/other/sleipnir", "/usr/local/bin/../bin/sleipnir", "./sleipnir"} {
		o.Binary = bad
		if _, err := Preview(o); err == nil {
			t.Fatalf("accepted file-only override %q", bad)
		}
	}
	o.Binary = defaultBinary
	o.Image = harness.DefaultImage
	if _, err := PlanID(o); err == nil {
		t.Fatal("file-only and Docker image options cannot coexist")
	}
}

func TestFileOnlyCheckFailsClosed(t *testing.T) {
	o := testOptions(t)
	o.FileOnly = true
	blocked := errors.New("synthetic capability probe failed")
	called := 0
	probe := func(context.Context) error { called++; return blocked }
	// The login is absent. A failed probe must terminate preflight first.
	if _, err := o.preflight(t.Context(), probe); !errors.Is(err, blocked) || called != 1 {
		t.Fatalf("check skipped or fallback attempted: %v, calls %d", err, called)
	}
	o.FileOnly = false
	if _, err := o.preflight(t.Context(), probe); err == nil || errors.Is(err, blocked) || called != 1 {
		t.Fatal("ordinary worker invoked the optional file-only launcher or ignored missing login")
	}
}

func TestFileOnlyReportsAndCompatibility(t *testing.T) {
	o := testOptions(t)
	o.Configs = "D,E"
	o.Limit = 2
	docker := measured(t, o)
	o.FileOnly = true
	files := measured(t, o)
	before := freeze(t, docker)
	after := freeze(t, files)
	encoded, err := json.Marshal(docker.Plan)
	if err != nil || bytes.Contains(encoded, []byte("file_only")) {
		t.Fatal("legacy checkpoint encoding changed")
	}
	legacy := docker.summarize(time.Now())
	requireRoundTrip(t, legacy)
	if legacy.Runtime != "" || bytes.Contains(summaryBytes(t, legacy), []byte(`"runtime"`)) {
		t.Fatal("legacy report gained a runtime field")
	}
	recorded, err := os.ReadFile(filepath.Join(after, "results.json"))
	if err != nil || !bytes.Contains(recorded, []byte(`"file_only": true`)) || !bytes.Contains(recorded, []byte(`"image": ""`)) {
		t.Fatal("file-only checkpoint is ambiguous")
	}
	// The recorded mode remains authoritative when offline regeneration is
	// requested with a different runtime on a machine without a launcher.
	o.Out = after
	o.FileOnly = false
	o.Report = true
	o.Binary = "missing-binary"
	s, err := Run(t.Context(), o, nil)
	if err != nil || s.Runtime != FileOnlyRuntime || s.PlanID != digest(files.Plan) {
		t.Fatal("offline report lost execution mode", err)
	}
	requireRoundTrip(t, s)
	raw := summaryBytes(t, s)
	for _, bad := range []string{`"runtime":""`, `"runtime":"Docker"`, `"runtime":null`, `"runtime":"file-only","runtime":"file-only"`, `"Runtime":"file-only"`, `"runtime":"untrusted"`} {
		changed := bytes.Replace(raw, []byte(`"runtime":"file-only"`), []byte(bad), 1)
		if _, err := DecodeSummary(changed); err == nil {
			t.Fatal("accepted invalid runtime", bad)
		}
	}
	text, err := os.ReadFile(filepath.Join(after, "report.md"))
	if err != nil || !strings.Contains(string(text), "Worker runtime · file-only") {
		t.Fatal("missing file-only designation in Markdown")
	}
	for _, tt := range []struct {
		before, after string
		reverse       bool
	}{{before, after, false}, {after, before, true}} {
		h, err := Compare(t.Context(), tt.before, tt.after)
		if err != nil || !h.Compatible || h.ControlsMatched || !h.Complete || !slices.Equal(h.Changes, []string{"runtime"}) || h.Configs[0].Paired.Pairs != 2 {
			t.Fatal("cross-runtime comparison lost its peers or omitted the confound", err, h.Changes)
		}
		if (h.Before.Runtime == FileOnlyRuntime) != tt.reverse || (h.After.Runtime == FileOnlyRuntime) == tt.reverse {
			t.Fatal("runtime labels reversed")
		}
		body := h.Markdown()
		if !strings.Contains(body, "Controls changed") || !strings.Contains(body, "file-only") || !strings.Contains(body, "Docker") {
			t.Fatal("comparison hides runtime difference")
		}
	}
	same, err := Compare(t.Context(), after, after)
	if err != nil || !same.ControlsMatched || !same.Compatible || len(same.Changes) != 0 {
		t.Fatal("matching workers reported as changed")
	}
}

func TestFileOnlyAndDockerCannotShareCheckpoints(t *testing.T) {
	for _, useFiles := range []bool{false, true} {
		o := testOptions(t)
		o.Limit = 2
		o.FileOnly = useFiles
		a := measured(t, o)
		o.Out = freeze(t, a)
		o.FileOnly = !o.FileOnly
		o.Live = true
		// Both checkpoints already contain every completed observation.
		// A runtime mismatch must still prevent a live resume.
		if _, err := Run(t.Context(), o, nil); err == nil || !strings.Contains(err.Error(), "matrix changed") {
			t.Fatal("wrong runtime resumed a saved matrix", err)
		}
		if useFiles {
			a.Plan.Samples[0].Image = harness.DefaultImage
		} else {
			a.Plan.Samples[0].Image = ""
		}
		a.Plan.Corpus = digest(a.Plan.Samples)
		if a.validateCounters() == nil {
			t.Fatal("counter archive accepted mixed runtimes")
		}
	}
}
