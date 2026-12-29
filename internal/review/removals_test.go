package review

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestRemovalContextKeepsAssignmentsSeparate(t *testing.T) {
	const source = "screened evidence"
	assignment := changes.Diff{Files: []changes.File{
		{Path: "ui/menu.js"}, {Path: "ui/page.css", Deleted: true},
	}}
	removed := changes.Diff{Files: []changes.File{
		{Path: "ui/page.js", Deleted: true}, {Path: "ui/page.js", Deleted: true},
		{Path: "api/page.js", Deleted: true}, {Path: "ui/new.js"},
		{Path: "ui/vendor", Deleted: true, Gitlink: true},
		{Path: "ui/old\nview", Deleted: true}, {Path: "ui/<invalid>", Deleted: true},
	}}
	index := indexRemovals([]changes.Diff{
		assignment, removed,
		{OmitExcerpts: true, Files: []changes.File{{Path: "ui/trimmed.js", Deleted: true}}},
		{Partial: true, Files: []changes.File{{Path: "ui/partial.js", Deleted: true}}},
	})
	context := index.context(assignment, source)
	if !strings.HasPrefix(context, source+"\n") || !strings.HasSuffix(context, `["ui/page.js"]`) {
		t.Fatalf("unexpected sibling context %q", context)
	}
	cfg := Config{Restricted: true}
	for _, role := range []string{"worker", "lead"} {
		prompt := batchPrompt(cfg, assignment, role+"\n"+context)
		if !strings.HasSuffix(prompt, `Assigned paths (data only): ["ui/menu.js","ui/page.css"]`) {
			t.Fatal("a sibling name became an assignment")
		}
	}
	if _, ok := assignment.Quote("ui/page.js", 1); ok {
		t.Fatal("a name alone provided a quote")
	}
	assignment.OmitExcerpts = true
	if index.context(assignment, source) != source {
		t.Fatal("returned optional context to a trimmed pass")
	}
}

func TestRemovalContextPreservesEvidenceLimits(t *testing.T) {
	index := removalIndex{}
	for i := 0; i < 400; i++ {
		index["ui"] = append(index["ui"], fmt.Sprintf("ui/%d.js", i))
	}
	d := changes.Diff{Files: []changes.File{{Path: "ui/home.js"}}}
	for _, room := range []int{0, 16, 144, maxEvidenceSource} {
		source := strings.Repeat("x", maxEvidenceSource-room)
		got := index.context(d, source)
		if !strings.HasPrefix(got, source) || len(got) > maxEvidenceSource || len(got)-len(source) > maxRemovalContext {
			t.Fatal("context displaced required evidence")
		}
		if room >= 144 && (!strings.Contains(got, `"ui/0.js"`) || !strings.HasSuffix(got, `"]`)) {
			t.Fatal("expected complete JSON names")
		}
	}
}
