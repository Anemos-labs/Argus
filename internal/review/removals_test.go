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

func TestRemovalReferencesShareOneAllowanceWithSiblingNames(t *testing.T) {
	const file = "ui/deleted.js"
	d := changes.Diff{InventoryComplete: true, Files: []changes.File{{Path: file, Deleted: true}}}
	index := removalIndex{siblings: map[string][]string{}, mentions: map[string][]changedReference{file: {{File: "ui/app.js", Side: "removed"}}}}
	for i := range 120 {
		index.siblings["ui"] = append(index.siblings["ui"], fmt.Sprintf("ui/view-%d.js", i))
	}
	const src = "immutable evidence"
	got := index.context(d, src)
	if !strings.Contains(got, "ui/app.js") || !strings.Contains(got, "ui/view-0.js") || len(got)-len(src) > maxRemovalContext {
		t.Fatalf("supplement size %d exceeds combined allowance or dropped a reference", len(got)-len(src))
	}
}

func TestRemovalContextPreservesEvidenceLimits(t *testing.T) {
	index := removalIndex{siblings: make(map[string][]string)}
	for i := 0; i < 400; i++ {
		index.siblings["ui"] = append(index.siblings["ui"], fmt.Sprintf("ui/%d.js", i))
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

func TestWholeDeletionTradesOnlyOptionalExcerpts(t *testing.T) {
	const path = "ui/retired.js"
	before := replaySnapshot{
		path:         strings.Repeat("//"+strings.Repeat("a", 128)+"\n", 205) + "end();\n",
		"ui/menu.js": "import './retired.js';\nactive();\n",
		"ui/link.js": "active();\n",
	}
	after := replaySnapshot{"ui/menu.js": "active();\n", "ui/link.js": "load(\"./retired.js\");\nactive();\n"}
	dir, base, head := replayHistory(t, before, after)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 2 || c.Paths != 3 || c.Excluded != 0 || !deletedPass(passes[1]) {
		t.Fatalf("expected one intact deletion, got %+v", c)
	}
	del := passes[1]
	if len(del.Context) <= maxEvidenceDiff || len(del.Context) > changes.MaxExpandedBytes ||
		!strings.Contains(del.Context, "-1|//") || !strings.Contains(del.Context, "-206|end();") {
		t.Fatal("incomplete deletion")
	}
	cfg := evidenceConfig(t.TempDir())
	source, err := cfg.buildEvidence(t.Context(), dir, base, head, del, nil)
	if err != nil || !strings.Contains(source, del.Context) || strings.Contains(source, "Optional HEAD excerpts") {
		t.Fatal("unexpected evidence")
	}
	context := indexRemovals(passes).context(del, source)
	if len(context) > maxEvidenceSource || !strings.Contains(context, `{"file":"ui/menu.js","side":"removed"}`) ||
		!strings.Contains(context, `{"file":"ui/link.js","side":"added"}`) || strings.Contains(context, "active();") {
		t.Fatal("missing reference direction or leaked caller source")
	}
	// Live review still has room for current consumers. Its support
	// search never gains a deleted blob, history or a usable anchor.
	out := Outcome{Base: base, Head: head}
	live := Config{FileOnly: true, EarlierCode: true, Models: []string{"heimdallm/example/a"}}.forReview(&out)
	live.live.scope(d, passes)
	var search searchRoom
	withCallers, err := live.prepareEvidence(t.Context(), dir, base, head, del, &out, &search)
	if err != nil || !strings.Contains(withCallers, del.Context) || !strings.Contains(withCallers, "ui/link.js") ||
		search.budget < 128 || len(withCallers) > maxEvidenceSource || live.live.earlier != nil || live.live.library.Contains(path) {
		t.Fatal("live deletion lost callers, gained prior source or exceeded its allowance", err)
	}
	if _, ok := del.Quote(path, 1); ok {
		t.Fatal("deletion gained a HEAD anchor")
	}
	del.Context = strings.Repeat("x", changes.MaxExpandedBytes)
	if got, err := cfg.buildEvidence(t.Context(), dir, base, head, del, nil); err != nil || !strings.Contains(got, del.Context) || len(got) > maxEvidenceSource {
		t.Fatal("lost a deletion at the exact allowance")
	}
	for _, edit := range []func(*changes.Diff){
		func(d *changes.Diff) { d.InventoryComplete = false },
		func(d *changes.Diff) { d.Files = []changes.File{{Path: path}} },
		func(d *changes.Diff) { d.Files = []changes.File{{Path: path, Deleted: true, Gitlink: true}} },
		func(d *changes.Diff) { d.Files = []changes.File{{Path: path, Deleted: true}, {Path: "other.js"}} },
	} {
		invalid := del
		edit(&invalid)
		if _, err := cfg.buildEvidence(t.Context(), dir, base, head, invalid, nil); err != ErrEvidenceDiff {
			t.Fatal("ineligible change borrowed excerpt space")
		}
	}
	del.Context = strings.Repeat("x", changes.MaxExpandedBytes+1)
	if _, err = cfg.buildEvidence(t.Context(), dir, base, head, del, nil); err != ErrEvidenceDiff {
		t.Fatal("deletion exceeded evidence budget")
	}
}

func TestLargerDeletionStillUsesBoundedSections(t *testing.T) {
	dir, base, head := replayHistory(t, replaySnapshot{"old.js": strings.Repeat("retired();\n", 4000)}, replaySnapshot{})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) < 2 || c.Paths != 1 || c.Excluded != 0 {
		t.Fatal("large deletion was not split")
	}
	lines := 0
	for _, part := range passes {
		if !deletedPass(part) || len(part.Context) > maxEvidenceDiff {
			t.Fatal("invalid deletion fragment")
		}
		lines += strings.Count(part.Context, "|retired();")
	}
	if lines != 4000 {
		t.Fatalf("expected 4000 removed lines, got %d", lines)
	}
}
