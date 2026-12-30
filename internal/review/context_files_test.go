package review

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
)

func TestContextFilesAcrossPasses(t *testing.T) {
	t.Parallel()
	diff := changes.Diff{InventoryComplete: true, Files: []changes.File{
		{Path: "edit.go"}, {Path: "second.go"}, {Path: "no-excerpt.go"},
	}}
	passes := []struct {
		requested int
		spans     []briefing.Span
	}{
		{3, []briefing.Span{
			{Path: "second.go", Kind: "source"},
			{Path: "testhelper.go", Kind: "source"},
			{Path: "use.go", Kind: "source"},
			{Path: "edit.go", Kind: "changed"},
			{Path: "AGENTS.md", Kind: "guidance"},
		}},
		{1, []briefing.Span{
			{Path: "use.go", Kind: "source"},
			{Path: "testhelper.go", Kind: "test"},
			{Path: "second.go", Kind: "changed"},
			{Path: "docs.md", Kind: "docs"},
			{Path: "older.go", Kind: "earlier", Revision: "before_merge_base"},
		}},
	}
	for range 2 {
		files := newContextTally(diff)
		for _, pass := range passes {
			files.add(pass.spans, pass.requested)
			files.add(pass.spans, pass.requested)
		}
		got := files.snapshot()
		want := ContextFiles{Edited: 2, Source: 1, Tests: 1, Docs: 2, LookupOnly: 1}
		if got == nil || *got != want || got.Outside() != 4 {
			t.Fatalf("counts depend on order or repeats: %+v", got)
		}
		files.add([]briefing.Span{{Path: "use.go", Kind: "source"}}, 0)
		if *got != want || files.snapshot().LookupOnly != 0 {
			t.Fatal("automatic match changed the earlier snapshot or double-counted a request")
		}
		slices.Reverse(passes)
	}
}

func TestContextFilesCountOnlyIncludedLookups(t *testing.T) {
	t.Parallel()
	extra := briefing.Selection{Context: "a\nb\n", Spans: []briefing.Span{
		{Path: "spec.md", Kind: "docs"}, {Path: "used.go", Kind: "source"},
	}}
	for _, request := range []bool{false, true} {
		var r reviewContext
		r.scope(changes.Diff{InventoryComplete: true}, nil)
		job := batchPass{search: searchRoom{spare: extra, budget: 10}}
		var lookup briefing.Selection
		want := ContextFiles{Docs: 1, Source: 1}
		if request {
			lookup = briefing.Selection{Context: "x\n", Spans: []briefing.Span{{Path: "cart_test.go", Kind: "test"}}}
			want = ContextFiles{Docs: 1, Tests: 1, LookupOnly: 1}
		}
		r.supplement(&job, lookup, 1)
		if got := r.files.snapshot(); got == nil || *got != want {
			t.Fatalf("unused or fallback ranges counted as requested: %+v", got)
		}
	}
}

func TestContextFilesMissingAndEmpty(t *testing.T) {
	t.Parallel()
	incomplete := newContextTally(changes.Diff{})
	incomplete.add([]briefing.Span{{Path: "unknown.go", Kind: "source"}}, 0)
	if incomplete.snapshot() != nil {
		t.Fatal("cannot distinguish other files without the change list")
	}
	var old ReviewSources
	if err := json.Unmarshal([]byte(`{"searchable":3,"tests":2}`), &old); err != nil || old.Files != nil {
		t.Fatal("invented file counts on an older review")
	}
	empty := newContextTally(changes.Diff{InventoryComplete: true})
	body, err := json.Marshal(ReviewSources{Files: empty.snapshot()})
	if err != nil || !strings.Contains(string(body), `"files":{"edited":0,"source":0,"tests":0,"docs":0}`) {
		t.Fatal("measured zero is distinct from missing counts", string(body), err)
	}
}
