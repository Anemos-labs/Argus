package review

import (
	"strings"
	"testing"
)

func TestCalibratedPreservesPanelContract(t *testing.T) {
	var guidance string
	for _, restricted := range []bool{false, true} {
		cfg := Config{Restricted: restricted, Panel: true, Calibrated: true, Team: 8, Depth: "deep"}
		got := panelInstructions(cfg)
		if got != calibratedInstructions(cfg) {
			t.Fatal("panel F did not select the calibrated instructions")
		}
		baseline := panelInstructions(Config{Restricted: restricted})
		added, ok := strings.CutSuffix(got, baseline)
		if !ok || added == "" || strings.Contains(added, baseline) {
			t.Fatalf("restricted=%t: expected one intact panel contract", restricted)
		}
		if guidance != "" && added != guidance {
			t.Fatal("calibration changed between evidence modes")
		}
		guidance = added
		if strings.Contains(got, evidenceRule) != restricted || (restricted && strings.Contains(got, "Consult the checkout")) {
			t.Fatalf("restricted=%t: conflicting evidence instructions", restricted)
		}
		// The example is also the response shape used by the existing decoder.
		lines := strings.Split(strings.TrimSpace(got), "\n")
		vote, ok := decodeAnswer(lines[len(lines)-1])
		if !ok || len(vote.Checked) != 1 || len(vote.Findings) != 1 || vote.Findings[0].Path != vote.Checked[0] {
			t.Fatalf("restricted=%t: example diverged from the panel ballot", restricted)
		}
	}
}

func TestCalibratedEvidenceAndAnchors(t *testing.T) {
	got := calibratedInstructions(Config{Restricted: true})
	for _, want := range []string{
		"supported inputs", "promised behavior", "examples as evidence for their specific cases", "Do not invent invariants",
		"same initial state", "guards and callers", "behavior-preserving refactors",
		"correct base result", "incorrect HEAD result", "Omit the reasoning narrative",
		"exactly the JSON keys", "reuse a checked path", "earliest causal +N HEAD line",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing guidance for %q", want)
		}
	}
}
