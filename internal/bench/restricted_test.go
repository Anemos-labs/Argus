package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

func TestLegacyFileOnlyIdentity(t *testing.T) {
	o := Defaults()
	o.Configs = "A,B,C,D,E"
	o.FileOnly = true
	o.Repeat = 2
	p, err := o.matrix([]fixture{{ID: "case-1", Pair: "postcard", Suite: "policy", Split: "dev", Language: "python", digest: strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	p.Assessment = "argus-readonly/v2"
	p.Protocol = "argus-bench/v1"
	p.Version = "v1.22.2"
	const prior = "dbf5b827586f97ddf06ea8d63d455b19af106f3bfc68cd3c34bf92864e417a9d"
	if got := digest(p); got != prior {
		t.Fatalf("file-only plan ID changed to %q", got)
	}
}

func TestRestrictedRequiresFileOnly(t *testing.T) {
	o := testOptions(t)
	if o.Restricted {
		t.Fatal("restricted mode must be explicit")
	}
	o.Configs = "A,B,C,D,E,F,G,H"
	o.Cases = "salt-33"
	o.Restricted = true
	if _, err := PlanID(o); err == nil || !strings.Contains(err.Error(), "-file-only") {
		t.Fatal("restricted plans cannot run as Docker workers", err)
	}
	o.FileOnly = true
	s, err := Preview(o)
	if err != nil || s.Runtime != EvidenceOnlyRuntime || s.Planned != 8 {
		t.Fatal("invalid restricted preview", err)
	}
	requireRoundTrip(t, s)
	p, cases, err := o.prepareMatrix()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	checkout, err := prepare(t.Context(), dir, cases[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range p.tasks() {
		cfg := task.reviewConfig(o)
		if !cfg.Restricted || !cfg.FileOnly || cfg.Image != "" || cfg.Sleipnir != harness.FileOnlyBinary || len(cfg.RelatedPaths) > 0 {
			t.Fatal("restricted trial received standard checkout configuration")
		}
		args, err := cfg.Harness().RunArgs("-")
		if err != nil || !slices.Contains(args, "--no-recon") {
			t.Fatal("restricted mode cannot request surveys")
		}
		mapping, err := task.analyze(t.Context(), checkout, dir)
		if err != nil || (mapping != nil) != task.arm.Impact {
			t.Fatal("wrong map selection for", task.arm.ID, err)
		}
		if !task.arm.Impact {
			continue
		}
		if mapping.Base != checkout.base || mapping.Head != checkout.head || !slices.Contains(mapping.ImpactedPaths, "mosaic.py") {
			t.Fatal("expected a revision-matched map of the synthetic caller")
		}
		for _, field := range []string{"base", "head"} {
			stale := *mapping
			if field == "base" {
				stale.Base = checkout.head
			} else {
				stale.Head = checkout.base
			}
			report, stats, err := assessTrial(t.Context(), cfg, checkout, dir, &stale)
			if !errors.Is(err, review.ErrEvidenceData) || report != nil || stats.Steps != 0 {
				t.Fatal("accepted stale evidence", field, err)
			}
		}
		cfg.FileOnly = false
		if _, _, err := assessTrial(t.Context(), cfg, checkout, dir, mapping); !errors.Is(err, review.ErrEvidenceMode) {
			t.Fatal("unconfined mode accepted for restricted trial")
		}
	}
}

func TestRestrictedRuntimeComparisonAndResume(t *testing.T) {
	o := testOptions(t)
	o.Configs = "D,E"
	o.Limit = 2
	docker := freeze(t, measured(t, o))
	o.FileOnly = true
	full := freeze(t, measured(t, o))
	o.Restricted = true
	a := measured(t, o)
	evidence := freeze(t, a)
	b, err := json.Marshal(a.Plan)
	if err != nil || !bytes.Contains(b, []byte(`"file_only":true`)) || !bytes.Contains(b, []byte(`"restricted":true`)) {
		t.Fatal("missing persistence of restricted runtime", err)
	}
	for _, prior := range []string{docker, full} {
		for _, dirs := range [][2]string{{prior, evidence}, {evidence, prior}} {
			h, err := Compare(t.Context(), dirs[0], dirs[1])
			if err != nil || !h.Complete || !h.Compatible || h.ControlsMatched || !slices.Equal(h.Changes, []string{"assessment", "runtime"}) ||
				h.Configs[0].Paired.Pairs != 2 || h.Before.PlanID == h.After.PlanID || h.Before.Runtime == h.After.Runtime ||
				!strings.Contains(h.Markdown(), "evidence-only") {
				t.Fatal("runtime drift went unidentified or lost matched costs", err, h.Changes)
			}
			resume := o
			resume.Out = dirs[0]
			resume.Live = true
			resume.Restricted = dirs[1] == evidence
			resume.FileOnly = dirs[1] != docker
			// All trials are already measured. Even an otherwise empty
			// resume must reject the wrong identity before preflight.
			if _, err := Run(t.Context(), resume, nil); err == nil || !strings.Contains(err.Error(), "matrix changed") {
				t.Fatal("mixed runtime resumed", err)
			}
		}
	}
	prior := o
	prior.Out = evidence
	prior.Report = true
	prior.Restricted = false
	prior.FileOnly = false
	s, err := Run(t.Context(), prior, nil)
	if err != nil || s.Runtime != EvidenceOnlyRuntime || s.PlanID != digest(a.Plan) {
		t.Fatal("offline reports lost restricted runtime", err)
	}
	requireRoundTrip(t, s)
	a.Plan.FileOnly = false
	for i := range a.Plan.Samples {
		a.Plan.Samples[i].Image = harness.DefaultImage
	}
	a.Plan.Corpus = digest(a.Plan.Samples)
	if a.validateCounters() == nil {
		t.Fatal("restricted archive accepted Docker image")
	}
}

func TestRestrictedToolChangeKeepsCountersButRejectsOldResume(t *testing.T) {
	o := Defaults()
	o.Configs = "D,E"
	o.FileOnly, o.Restricted = true, true
	p, err := o.matrix([]fixture{{ID: "case-1", Pair: "postcard", Suite: "policy", Split: "dev", Language: "python", digest: strings.Repeat("a", 64)}})
	if err != nil {
		t.Fatal(err)
	}
	current := archive{Plan: p, Trials: map[string][]attempt{}}
	for _, task := range p.tasks() {
		current.Trials[task.key()] = []attempt{goodAttempt(task)}
	}
	if current.Plan.Assessment != "argus-readonly/v4" || review.AssessmentVersion(false) != "argus-readonly/v2" {
		t.Fatalf("restricted assessment has no distinct identity: %s", current.Plan.Assessment)
	}
	after := freeze(t, current)
	for _, version := range []string{"argus-readonly/v2", "argus-readonly/v3"} {
		old := current
		old.Plan.Assessment = version
		if old.validateCounters() != nil || old.validate() == nil {
			t.Fatal("expected historical evidence-only counters to be readable but not resumable")
		}
		before := freeze(t, old)
		h, err := Compare(t.Context(), before, after)
		if err != nil || !h.Complete || !h.Compatible || !slices.Equal(h.Changes, []string{"assessment"}) ||
			h.Before.PlanID == h.After.PlanID || h.Before.Runtime != EvidenceOnlyRuntime || h.After.Runtime != EvidenceOnlyRuntime {
			t.Fatalf("historical evidence-only protocol change not identified: %v", err)
		}
	}
}

func TestRestrictedFailureCodes(t *testing.T) {
	for source, code := range map[error]string{
		review.ErrEvidenceMode: "evidence_mode",
		review.ErrEvidenceDiff: "evidence_diff",
		review.ErrEvidenceData: "evidence_data",
		review.ErrEvidenceJob:  "evidence_job",
	} {
		got, usable := classifyFailure(fmt.Errorf("private synthetic text: %w", source), harness.Stats{}, 8)
		if got != code || usable != nil || arms[0].validFailure(code, false) || !arms[0].validFailure(code, true) {
			t.Fatal("unexpected restricted failure classification", got)
		}
	}
}

// A prompt-only reader cannot fill in clipped changes. Exercise the actual
// production evidence gate with generated text, no login and no model.
func TestRestrictedTruncationCannotScoreClean(t *testing.T) {
	o := testOptions(t)
	o.Configs = "A,B,C,D,E,F,G,H"
	o.Restricted, o.FileOnly = true, true
	o.Cases = "amber-23,amber-61"
	_, cases, err := o.prepareMatrix()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]fixture{}
	for i := range cases {
		c := &cases[i]
		c.head["wall.py"] = append(c.head["wall.py"], bytes.Repeat([]byte("# ordinary synthetic change\n"), 1500)...)
		c.digest = digest([]any{*c, c.base, c.head})
		byID[c.ID] = *c
	}
	p, err := o.matrix(cases)
	if err != nil {
		t.Fatal(err)
	}
	a := archive{Plan: p, Trials: map[string][]attempt{}}
	sample, err := prepare(t.Context(), t.TempDir(), cases[0])
	if err != nil {
		t.Fatal(err)
	}
	d, err := changes.Read(t.Context(), sample.dir, sample.base, sample.head)
	if err != nil || !d.Truncated || d.Partial {
		t.Fatal("expected prompt truncation alone", err)
	}
	for _, task := range p.tasks() {
		x := execute(t.Context(), o, task, byID[task.sample.ID])
		if x.Failure != "evidence_diff" || x.score != (score{}) || x.Workers != 0 || x.Steps != 0 {
			t.Fatalf("clipped diff entered %s as %q", task.arm.ID, x.Failure)
		}
		a.Trials[task.key()] = []attempt{x}
	}
	entries, err := os.ReadDir(o.Work)
	if err != nil || len(entries) != 0 {
		t.Fatal("failed jobs left a checkout")
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	s := a.summarize(time.Now())
	if s.Failed != 16 || s.Completed != 0 || s.Runtime != EvidenceOnlyRuntime || o.Gate.Check(s) == nil {
		t.Fatal("incomplete evidence certified")
	}
	requireRoundTrip(t, s)
	for _, m := range s.Configs {
		if m.Failures["evidence_diff"] != 2 || m.ControlCases != 0 || m.F1 != nil || m.CleanFalseAlarmRate != nil {
			t.Fatal("failed evidence entered quality denominators")
		}
		ptrEquals(t, "recall floor", m.RecallFloor, 0)
	}
	s.Runtime = FileOnlyRuntime
	if _, err := DecodeSummary(summaryBytes(t, s)); err == nil {
		t.Fatal("evidence error counted outside restricted mode")
	}
	a.Plan.Restricted = false
	if a.validateCounters() == nil {
		t.Fatal("checkpoint accepted restricted errors under ordinary runtime")
	}
}

func TestRestrictedMapLimitsAreDescriptive(t *testing.T) {
	o := testOptions(t)
	o.FileOnly = true
	o.Restricted = true
	o.Configs = "A,D,E"
	o.Limit = 2
	a := measured(t, o)
	for _, task := range a.Plan.tasks() {
		if !task.arm.Impact {
			continue
		}
		key := task.key()
		a.Trials[key][0].MapLimited = true
		if task.arm.ID == "D" && task.sample.Expected == 0 {
			a.Trials[key] = append([]attempt{{Failure: "workers", StartedAt: time.Now(), MapLimited: true}}, a.Trials[key]...)
		}
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	s := a.summarize(time.Now())
	requireRoundTrip(t, s)
	if s.Completed != 6 || s.Failed != 0 || s.Retries != 1 || o.Gate.Check(s) != nil {
		t.Fatal("optional map limits changed completion or gates")
	}
	for i, want := range []int{0, 3, 2} {
		if s.Configs[i].LimitedMaps != want || s.Breakdown[i].LimitedMaps != want {
			t.Fatal("map limits lost a retry or entered an unmapped configuration")
		}
		ptrEquals(t, "F1", s.Configs[i].F1, 1)
	}
	report := s.markdown(a.familyReport())
	checkMarkdownTables(t, report)
	if !strings.Contains(report, "|D|3|0|0|3|") || !strings.Contains(report, "|A|2|0|0|—|") {
		t.Fatal("incorrect map coverage table")
	}
	for _, edit := range []func(*Summary){
		func(s *Summary) { s.Runtime = FileOnlyRuntime },
		func(s *Summary) { s.Configs[0].LimitedMaps = 1 },
		func(s *Summary) { s.Configs[1].LimitedMaps = -1 },
		func(s *Summary) { s.Configs[1].LimitedMaps = 4 },
		func(s *Summary) { s.Breakdown[1].LimitedMaps-- },
	} {
		changed := a.summarize(time.Now())
		edit(&changed)
		if _, err := DecodeSummary(summaryBytes(t, changed)); err == nil {
			t.Fatal("inconsistent map coverage imported")
		}
	}
	a.Plan.Restricted = false
	if a.validateCounters() == nil {
		t.Fatal("ordinary runtime imported restricted-only coverage")
	}
}
