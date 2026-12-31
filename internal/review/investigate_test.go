package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestInteractionGuidePairsPerspectivesAndEscapesPaths(t *testing.T) {
	var job batchPass
	if job.interactionGuide(0) != "" {
		t.Fatal("invented a starting point")
	}
	job.diff = changes.Diff{Files: []changes.File{{Path: "cart.go"}, {Path: "test.go"}, {Path: "a\nb.go"}}}
	for i, name := range []string{`"cart.go"`, `"cart.go"`, `"test.go"`, `"test.go"`, `"a\nb.go"`, `"a\nb.go"`, `"cart.go"`, `"cart.go"`} {
		guide := job.interactionGuide(i)
		if !strings.Contains(guide, name) || !strings.Contains(guide, investigationFocus[i]) || !strings.Contains(guide, "every other assigned path") || strings.Contains(guide, "rejected uses") != (i%2 == 1) || strings.Contains(guide, "a\nb.go") {
			t.Errorf("incorrect starting point for reader %d", i)
		}
	}
}

func TestInvestigationsForBothModesKeepExamplesPrivate(t *testing.T) {
	t.Parallel()
	_, d, _ := evidenceHistory(t)
	for _, restricted := range []bool{true, false} {
		cfg := Config{Team: 8, FileOnly: true, Models: []string{"heimdallm/example/a"}}
		if panelInstructions(cfg) == investigationInstructions {
			t.Error("changed a standalone evaluation")
		}
		cfg = cfg.forReview(&Outcome{Restricted: restricted})
		const data = "synthetic evidence here"
		views := map[string]string{}
		for i, focus := range investigationFocus {
			goal := batchPrompt(cfg, d, panelAssignment(cfg, data, i))
			for _, want := range []string{data, evidenceRule, focus, "consumes it", "new feature contract", "Never claim to have run tests.", `"support"`, "cases, checked and findings", "N|", "performance"} {
				if !strings.Contains(goal, want) {
					t.Errorf("missing %q for reader %d", want, i)
				}
			}
			if strings.Contains(goal, "Consult the checkout") || strings.Contains(goal, "correct base result, the incorrect HEAD result") {
				t.Fatal("contradictory instructions")
			}
			views[focus] = `{"cases":[{"input":"privateExample","actual":"privateActual","expected":"privateExpectation","result":"pass","path":"quota.py","line":2,"support":{"path":"privateSupport","line":10}}],"checked":["quota.py"],"findings":[]}`
		}
		goal, err := coordinate(cfg, d, data, views, quorum(cfg.Depth))
		if err != nil || strings.Contains(goal, "privateExample") || strings.Contains(goal, "privateSupport") ||
			!strings.Contains(goal, "Recheck each trigger") || !strings.Contains(goal, data) {
			t.Fatal("prediction crossed the independent verification boundary", err)
		}
	}
}

func TestExplicitRetractionsCannotNominateOrConfirm(t *testing.T) {
	t.Parallel()
	_, diff, _ := evidenceHistory(t)
	cfg := Config{Team: 3, Depth: "deep", FileOnly: true, Models: []string{"heimdallm/example/a"}}
	live := cfg.forReview(&Outcome{})
	f := observation{Path: "quota.py", Line: 2, Title: "Equality dropped", Claim: "Quota excludes exactly two items.", Severity: "medium", Category: "correctness", Fix: "Include equality."}
	ok := testNominations(t, f)
	w := f
	w.Claim += " Retracted as not a bug."
	bad := testNominations(t, w)
	for _, s := range []string{"Not a bug.", "NO BUG HERE.", "This is correct. No bug.", "Consistent. No bug found.", "No bug - both branches work.", "No bug here. The claim is incorrect.", " No regression confirmed. ", "I withdraw this finding!", "Retracting the original claim — matches the spec.", "No defect found - the guard handles it.", "No bug here — the check is redundant."} {
		if !withdrawn(observation{Claim: f.Claim + " " + s}) {
			t.Errorf("kept explicit retraction %q", s)
		}
	}
	for _, s := range []string{"This was not an issue.", "That input is not a bug.", "The message says 'Not a bug.'", "Not a bug. However, retry drops the order.", "No bug here if the user starts over.", "No bug - in the previous code. This edit newly accepts zero.", "No bug — on base, but the edit now skips retries.", "No bug - if all requests succeed.", "This is a performance problem, not a correctness defect."} {
		if withdrawn(observation{Claim: f.Claim + " " + s}) {
			t.Errorf("lost qualified claim %q", s)
		}
	}
	vote, valid := live.nomination(testNominations(t, w, f))
	if !valid || len(vote.Findings) != 1 || vote.Findings[0] != f || len(vote.Checked) != 2 {
		t.Fatal("lost valid sibling or coverage")
	}
	if old, _ := cfg.nomination(bad); len(old.Findings) != 1 {
		t.Error("standalone ballot changed")
	}
	readers := map[string]string{"m1/w0": bad, "m1/w1": ok, "m1/w2": ok}
	goal, err := coordinate(live, diff, "source", readers, 3)
	if err != nil || strings.Contains(goal, w.Claim) || !strings.Contains(goal, f.Claim) {
		t.Fatal("withdrew the wrong nomination", err)
	}
	for _, lead := range []string{ok, bad} {
		readers["m1/main"] = lead
		merged, err := combineQuotas(live, readers, []int{3})
		if err != nil {
			t.Fatal(err)
		}
		r, err := assemble(live, "base", "head", diff, merged)
		if err != nil || r.Counts.Confirmed != 0 {
			t.Fatal("withdrawn vote counted", err)
		}
		if lead == ok && (len(r.Findings) != 1 || r.Findings[0].Confirms != 2) || lead == bad && len(r.Findings) != 0 {
			t.Fatal("incorrect result when a reviewer or coordinator withdraws")
		}
	}
}
