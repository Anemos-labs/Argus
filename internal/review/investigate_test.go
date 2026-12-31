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
			for _, want := range []string{data, repositoryRule, focus, "consumes it", "new feature contract", "Never claim to have run tests.", `"support"`, "cases, checked and findings", "N|", "performance"} {
				if !strings.Contains(goal, want) {
					t.Errorf("missing %q for reader %d", want, i)
				}
			}
			if strings.Contains(goal, "Consult the checkout") || strings.Contains(goal, "no repository files") || strings.Contains(goal, "correct base result, the incorrect HEAD result") {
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
	w.Claim += " No panic occurs for that input. This proposal is incorrect."
	bad := testNominations(t, w)
	for _, s := range []string{"This is intended behavior, not a bug.", "This is the intended local limit, not a bug.", "Not a bug.", "NO BUG HERE.", "This is correct. No bug.", "Consistent. No bug found.", "No bug - both branches work.", "No bug here. The claim is incorrect.", " No regression confirmed. ", "I withdraw this finding!", "Retracting the original claim — matches the spec.", "No defect found - the guard handles it.", "No bug here — the check is redundant.",
		"Retracted as not a bug.", "This proposal is incorrect.", "This claim is incorrect.",
		"This finding is incorrect!", "No defect.", "No defect at this line.", "No regression demonstrated.",
		"No mismatch. Rejecting this proposal.", "I reject this proposal!", "Rejecting this finding.", "I reject this finding.",
		"Rejecting this observation — no data is lost.", "I reject this observation.", "Rejecting this finding - the input is validated.",
		"Retracting this finding after careful tracing.", "I withdraw this finding after further review.",
		"No regression.", "Withdrawing this finding.", "Retracting this finding.", "I retract this proposal.",
	} {
		if !withdrawn(observation{Claim: f.Claim + " " + s}) {
			t.Errorf("kept explicit retraction %q", s)
		}
	}
	for _, s := range []string{"The warning says this is the intended limit, but it skips the calculation, not a bug.", "This was not an issue.", "That input is not a bug.", "The message says 'Not a bug.'", "Not a bug. However, retry drops the order.", "No bug here if the user starts over.", "No bug - in the previous code. This edit newly accepts zero.", "No bug — on base, but the edit now skips retries.", "No bug - if all requests succeed.", "This is a performance problem, not a correctness defect.",
		"This proposal is incorrect for deleted users.", "This proposal is incorrect. The true trigger is a retry.",
		"This proposal is incorrect if the queue drains first.", "The status is 'No regression'.",
		"Rejecting this proposal breaks retries.", "The message says 'I reject this proposal'.", "I reject this finding. Retrying still fails.",
		"Rejecting this observation — on base, but now data is lost.", "Rejecting this observation causes a crash after review.",
		"I withdraw this finding after the patch is applied.", "The message reads 'Rejecting this observation — this is valid'.",
		"No regression on the default path.", "The output reads: This proposal is incorrect.",
	} {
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

func TestBusyReviewsDistributeAllStartingPointsAndPerspectives(t *testing.T) {
	t.Parallel()
	job := batchPass{quotas: []int{2, 2}}
	for _, file := range []string{"a.py", "b.py", "c.py", "d.py", "e.py", "f.py", "g.py", "h.py", "i.py"} {
		job.diff.Files = append(job.diff.Files, changes.File{Path: file, Lines: [][2]int{{1, 1}}})
	}
	var all string
	for slot := range 4 {
		all += job.interactionGuide(slot)
	}
	for _, f := range job.diff.Files {
		if strings.Count(all, `"`+f.Path+`"`) != 1 {
			t.Fatal("skipped or repeated a starting point", f.Path)
		}
	}
	if strings.Contains(all, `"line"`) {
		t.Fatal("used a reported range without a verified quote")
	}
	for _, focus := range investigationFocus {
		if strings.Count(all, focus) != 1 {
			t.Fatal("busy queue lost a perspective")
		}
	}
}

func TestExtraPairsRevisitDifferentHunks(t *testing.T) {
	t.Parallel()
	middle := strings.Repeat("    # leave this alone\n", 25)
	base := replaySnapshot{"fees.py": "first = 3\n" + middle + "second = 4\n"}
	next := replaySnapshot{"fees.py": "first = 30\n" + middle + "second = 40\n"}
	repo, b, h := replayHistory(t, base, next)
	diff, err := changes.ReadReview(t.Context(), repo, b, h)
	if err != nil {
		t.Fatal(err)
	}
	job := batchPass{diff: diff, quotas: []int{8}}
	for slot, want := range []string{`"line":1`, `"line":1`, `"line":27`, `"line":27`} {
		guide := job.interactionGuide(slot)
		if !strings.Contains(guide, want) || strings.Contains(guide, "first =") || strings.Contains(guide, "second =") {
			t.Fatal("invalid anchor or repeated source", slot)
		}
	}
}

func TestPerspectiveCoverageAcrossReaderSchedules(t *testing.T) {
	t.Parallel()
	// A large roster spans multiple passes. No pass gets more than
	// eight readers. Within the pass, slots start at zero across models.
	for _, models := range []int{1, 3, 8} {
		for _, team := range []int{8, 11, 32, 128, 256} {
			cfg := Config{Team: team, Models: make([]string, models), Depth: "deep", FileOnly: true}.forReview(&Outcome{})
			for _, n := range []int{1, 3, 9, 31, 32} {
				jobs := make([]batchPass, n)
				size := assignmentsForBatch(cfg, n)
				allocateBatch(jobs, size, models)
				views := make([]strings.Builder, n)
				for i := range jobs {
					if jobs[i].team > readersPerFile {
						t.Fatal("reader cap exceeded")
					}
					jobs[i].diff.Files = []changes.File{{Path: "order.go"}}
				}
				for _, round := range cfg.readerPlan(jobs, size, 5) {
					for _, group := range round {
						for _, a := range group {
							views[a.pass].WriteString(jobs[a.pass].interactionGuide(a.slot))
						}
					}
				}
				for i := range views {
					for _, f := range investigationFocus {
						if strings.Count(views[i].String(), f) != 1 {
							t.Fatalf("focus lost or repeated with %d readers, %d models and %d assignments", team, models, n)
						}
					}
				}
			}
		}
	}
}
