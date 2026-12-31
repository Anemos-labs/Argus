package review

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

func TestCitationRequiresTwoLocationsInTheSameAssignment(t *testing.T) {
	t.Parallel()
	_, diff, _ := evidenceHistory(t)
	files := newContextTally(diff)
	prior := []briefing.Span{
		{Kind: "source", Path: "a.go", Start: 3, End: 7},
		{Kind: "guidance", Path: "docs.md", Start: 1, End: 2},
		{Kind: "earlier", Path: "old.go", Start: 1, End: 9, Revision: "earlier"},
		{Kind: "changed", Path: "quota.py", Start: 1, End: 5},
	}
	files.add(prior, 0)
	files.add([]briefing.Span{{Kind: "source", Path: "other.go", Start: 1, End: 5},
		{Kind: "source", Path: "old.go", Start: 1, End: 9}}, 0)
	r := reviewContext{files: files}
	ex := behaviorCase{caseLocation: caseLocation{"quota.py", 2}, Support: caseLocation{"a.go", 7},
		Input: "second item", Expected: "ok", Actual: "rejected", Result: "fail"}
	answer := func(items ...behaviorCase) string {
		data, err := json.Marshal(map[string]any{"cases": items, "checked": []string{"quota.py"}, "findings": []any{}})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	raw := answer(ex)
	job := batchPass{diff: diff, search: searchRoom{prior: prior}}
	for _, tc := range []struct {
		name   string
		change func(*behaviorCase)
	}{
		{"outside excerpt", func(c *behaviorCase) { c.Support.Line++ }},
		{"before excerpt", func(c *behaviorCase) { c.Support.Line = 2 }},
		{"other assignment", func(c *behaviorCase) { c.Support = caseLocation{"other.go", 1} }},
		{"earlier revision", func(c *behaviorCase) { c.Support = caseLocation{"old.go", 1} }},
		{"edited file", func(c *behaviorCase) { c.Support = c.caseLocation }},
		{"unchanged row", func(c *behaviorCase) { c.Line = 1 }},
		{"no example", func(c *behaviorCase) { c.Input = "  " }},
		{"unknown", func(c *behaviorCase) { c.Result = "unknown" }},
		{"missing expected result", func(c *behaviorCase) { c.Expected = "" }},
		{"missing actual result", func(c *behaviorCase) { c.Actual = "" }},
	} {
		item := ex
		tc.change(&item)
		job.workers = map[string]string{"m1/w0": answer(item), "m1/main": raw}
		r.recordCitations(&job)
		if r.cited.snapshot(files) != nil {
			t.Fatal(tc.name)
		}
	}
	for _, invalid := range []string{answer(ex, ex, ex, ex, ex, ex, ex), strings.Replace(raw, "[", "[1,", 1),
		strings.Replace(raw, `"checked":["quota.py"]`, `"checked":["other.py"]`, 1),
		raw + strings.Repeat(" ", 64<<10)} {
		job.workers = map[string]string{"m1/w0": invalid}
		r.recordCitations(&job)
		if r.cited.snapshot(files) != nil {
			t.Fatal("counted unsupported prediction")
		}
	}
	job.workers = map[string]string{"m1/w0": raw}
	job.diff.Files = []changes.File{{Path: "other.py"}}
	r.recordCitations(&job)
	if r.cited.snapshot(files) != nil {
		t.Fatal("quote outside assigned paths")
	}
	job.diff = diff
	ex.Support = caseLocation{"docs.md", 1}
	ex.Result = "pass"
	job.workers["m2/w0"] = "```json\n" + answer(ex, ex) + "\n```"
	r.recordCitations(&job)
	r.recordCitations(&job)
	first := r.cited.snapshot(files)
	if first == nil || *first != (ContextCitations{Edits: 1, Source: 1, Docs: 1}) {
		t.Fatalf("bad totals %+v", first)
	}
	files.add([]briefing.Span{{Path: "a.go", Kind: "test"}}, 0)
	second := r.cited.snapshot(files)
	if second.Tests != 1 || second.Source != 0 || first.Tests != 0 || first.Source != 1 {
		t.Fatal("file categorization drifted or snapshot changed")
	}
}

func TestBadPredictionsNeverInvalidateVotesOrProduceCitations(t *testing.T) {
	raw := `{"checked":["a.go"],"cases":"wrong type","findings":[]}`
	b, ok := decodeAnswer(raw)
	if !ok || len(b.Checked) != 1 || len(b.Findings) != 0 || len(examples(raw)) != 0 {
		t.Fatal("optional field changed a valid vote")
	}
	files := ContextFiles{Source: 1}
	base := extraSources(files, nil)
	for _, bad := range []ContextCitations{{Edits: -1, Source: 1}, {Edits: 1}, {Edits: 2, Tests: 1}, {Edits: 2, Source: 2}, {Edits: 2, Docs: -1}, {Edits: 1_000_001, Source: 1}} {
		if extraSources(files, &bad) != base {
			t.Error("inconsistent counts shown", bad)
		}
	}
}
