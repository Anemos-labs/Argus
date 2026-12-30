package review

import (
	"maps"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestBatchQualifiesWorkersIndividually(t *testing.T) {
	_, diff, _ := evidenceHistory(t)
	cfg := Config{Depth: "standard", Models: []string{"heimdallm/example/a", "heimdallm/example/b"}}
	finding := observation{Path: "quota.py", Line: 2, Severity: "medium", Category: "correctness", Title: "Equality dropped", Claim: "Quota excludes two items", Fix: "Include equality"}
	anchored := testNominations(t, finding)
	finding.Line = 1
	invalid := testNominations(t, finding)
	job := batchPass{diff: diff, team: 8, quotas: []int{4, 4}, workers: map[string]string{
		"m1/w16": anchored, "m1/w17": "", "m1/w18": "private-marker", "m1/w19": invalid,
		"m2/w4": testNominations(t), "m2/w5": `{"checked":["other.go"],"findings":[]}`,
		"m2/w6": `{"checked":[],"findings":[]}`,
	}}
	before := maps.Clone(job.workers)
	valid, quotas, counts, ok := qualifiedBatch(cfg, job)
	if !ok || !slices.Equal(quotas, []int{1, 1}) || counts != (ballotCounts{Missing: 2, Malformed: 1, Unanchored: 1, Incomplete: 2, Valid: 2}) {
		t.Fatalf("unexpected pass eligibility %v, quotas %v, counts %+v", ok, quotas, counts)
	}
	if !maps.Equal(valid, map[string]string{"m1/w16": anchored, "m2/w4": job.workers["m2/w4"]}) || !maps.Equal(before, job.workers) || !slices.Equal(job.quotas, []int{4, 4}) {
		t.Fatal("ballot assignment was altered")
	}
	cfg.Depth = "deep"
	if _, _, _, ok := qualifiedBatch(cfg, job); ok {
		t.Fatal("two readers passed a deep review")
	}
	job.workers["m1/w17"] = anchored
	if _, _, _, ok := qualifiedBatch(cfg, job); !ok {
		t.Fatal("third independent reader ignored")
	}
	job.workers["m2/w4"] = ""
	job.workers["m1/w18"] = anchored
	if _, _, _, ok := qualifiedBatch(cfg, job); ok {
		t.Fatal("three readers substituted for a missing model")
	}
}

func TestBatchRejectsAnAnchorOutsideTheAssignment(t *testing.T) {
	_, d, _ := evidenceHistory(t)
	// A retained quote from a broader diff does not authorize the worker
	// to nominate it or count the rest of that ballot toward coverage.
	f := observation{Path: "quota.py", Line: 2, Severity: "medium", Title: "Equality dropped", Claim: "Quota excludes two items", Fix: "Include equality"}
	if _, ok := findingQuote(d, f.Path, f.Line); !ok {
		t.Fatal("missing reference quote")
	}
	d.Files = []changes.File{{Path: "dates.go"}}
	cfg := Config{Depth: "standard", Models: []string{"heimdallm/example/a"}}
	job := batchPass{diff: d, team: 2, quotas: []int{2}, workers: map[string]string{
		"m1/w0": testNominations(t, f), "m1/w1": testNominations(t),
	}}
	valid, _, counts, ok := qualifiedBatch(cfg, job)
	if ok || counts.Valid != 1 || counts.Unanchored != 1 || len(valid) != 1 {
		t.Fatalf("out-of-scope vote counted: %+v", counts)
	}
}

func TestBatchQualificationIsPerPathAndPerReader(t *testing.T) {
	cfg := Config{Depth: "standard", Models: []string{"heimdallm/example/a"}}
	both := `{"checked":["one","two","two"],"findings":[]}`
	job := batchPass{diff: changes.Diff{Files: []changes.File{{Path: "one"}, {Path: "two"}}}, team: 3, quotas: []int{3}, workers: map[string]string{
		"m1/w0": both, "m1/w1": `{"checked":["one"],"findings":[]}`, "m1/w2": "",
	}}
	valid, _, _, eligible := qualifiedBatch(cfg, job)
	if !eligible {
		t.Fatal("the first path has two independent readers")
	}
	valid["main"] = both
	cfg.Team = 2
	rep, err := assemble(cfg, "base", "head", job.diff, valid)
	if err != nil || complete(rep) || rep.Counts.Hunted != 1 || rep.gaps["two"] != "readers" {
		t.Fatal("a repeated path counted as another reader", err)
	}
	delete(job.workers, "m1/w1")
	if _, _, _, ok := qualifiedBatch(cfg, job); ok {
		t.Fatal("a single worker qualified a group by repeating a path")
	}
	job.workers["m1/w1"] = `{"checked":["one"],"findings":[]}`
	job.workers["m1/w2"] = `{"checked":["two"],"findings":[]}`
	if _, _, _, ok := qualifiedBatch(cfg, job); !ok {
		t.Fatal("independent readers of both paths rejected")
	}
	for _, id := range []string{"m1/main", "m2/w0", "m1/w00", "m1/w0/other", "m1/w3"} {
		job.workers[id] = both
		if _, _, _, ok := qualifiedBatch(cfg, job); ok {
			t.Fatal("unassigned identity accepted")
		}
		delete(job.workers, id)
	}
	job.diff.Truncated = true
	if _, _, _, ok := qualifiedBatch(cfg, job); ok {
		t.Fatal("truncated evidence accepted")
	}
}
