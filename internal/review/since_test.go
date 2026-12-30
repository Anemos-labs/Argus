package review

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestReviewUpdateReviewsEveryFileWithoutSendingOldContext(t *testing.T) {
	t.Parallel()
	dir, base, previous := replayHistory(t, replaySnapshot{"old.txt": "start\n"},
		replaySnapshot{"old.txt": "previous text\n", "a.js": "let a = 7\n", "b.js": "let b = 8\n"})
	git := supplyGit(t, "git", dir)
	git("read-tree", previous)
	pipelineWrite(t, filepath.Join(dir, "old.txt"), "start\n", 0600)
	pipelineWrite(t, filepath.Join(dir, "b.js"), "let b = 9\n", 0600)
	git("add", "b.js", "old.txt")
	git("commit", "-qm", "Restore old file and update b")
	head := git("rev-parse", "HEAD")
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || len(d.Files) != 2 {
		t.Fatal("unexpected input", err)
	}
	j := webhook.Job{Repo: "org/example", Number: 11, Reason: "manual", Head: head, Approval: &webhook.Approval{Passes: 1}}
	previousReview := ReviewRevision{ID: "prior-run", Repo: j.Repo, Number: j.Number, Base: base, Head: previous, BaseRef: "main", Restricted: true}
	rn := Runner{Previous: &previousReview, Cfg: Config{FileOnly: true}}
	current := Outcome{Head: head, Base: base, BaseRef: "main", Restricted: true}
	out := current
	sent := 0
	check := func(ctx context.Context, cfg Config, _, _, base, head, _ string, part *Outcome, patch *changes.Diff) (*Report, harness.Stats, error) {
		sent++
		if !maps.Equal(cfg.live.updated, map[string]bool{"b.js": true}) {
			t.Fatal("carried a reverted path", cfg.live.updated)
		}
		packet, err := cfg.buildEvidence(ctx, dir, base, head, *patch, part)
		if err != nil || !strings.Contains(packet, "in file 2 (count from 1 in diff order)") || !strings.Contains(packet, "let a = 7") || !strings.Contains(packet, "let b = 9") {
			t.Fatal("missing full current evidence or priority", err)
		}
		for _, raw := range []string{previousReview.ID, previous, "old.txt", "previous text", "let b = 8"} {
			if strings.Contains(packet, raw) {
				t.Fatal("old history in request")
			}
		}
		return &Report{Phase: "done", Base: base, Commit: head, Counts: Counts{Files: 2, Shards: 2, Mapped: 2, Hunted: 2}}, harness.Stats{Workers: 8}, nil
	}
	report, err := rn.reviewPasses(t.Context(), dir, t.TempDir(), base, j, d, &out, func(string) {}, check)
	want := &ReviewUpdate{RunID: previousReview.ID, From: previous, Files: 2, Changed: 1, Dropped: 1, Paths: []string{"b.js"}}
	if err != nil || sent != 1 || !complete(report) || out.Coverage.Verified != 2 || !reflect.DeepEqual(out.SinceReview, want) {
		t.Fatal("lost review scope", err, sent, out.Coverage, out.SinceReview)
	}
	for _, alter := range []func(*ReviewRevision){
		func(p *ReviewRevision) { p.ID = "" },
		func(p *ReviewRevision) { p.Number++ },
		func(p *ReviewRevision) { p.Repo = "org/other" },
		func(p *ReviewRevision) { p.Restricted = false },
		func(p *ReviewRevision) { p.Head = head },
		func(p *ReviewRevision) { p.Head = strings.Repeat("b", 40) },
		func(p *ReviewRevision) { p.BaseRef = "different" },
	} {
		last, trial := previousReview, current
		alter(&last)
		rn.Previous = &last
		if got := rn.reviewUpdate(t.Context(), dir, base, j, &trial, d, d.Pieces); got != nil || trial.SinceReview != nil {
			t.Fatal("incomparable review", last)
		}
	}
	rn.Previous = &previousReview
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if got := rn.reviewUpdate(ctx, dir, base, j, &current, d, d.Pieces); got != nil || current.SinceReview != nil {
		t.Fatal("comparison on short deadline")
	}
}

func TestReviewUpdateCapsAndFiltersCurrentPaths(t *testing.T) {
	t.Parallel()
	dir, base, previous := replayHistory(t, replaySnapshot{"stable": "start"}, replaySnapshot{"stable": "kept"})
	git := supplyGit(t, "git", dir)
	git("read-tree", previous)
	for _, name := range []string{"src", "fixtures"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 17 {
		folder := "src"
		if i < 3 {
			folder = "fixtures"
		}
		pipelineWrite(t, filepath.Join(dir, folder, fmt.Sprintf("%02d.js", i)), "export {};\n", 0600)
	}
	git("add", "fixtures", "src")
	git("commit", "-qm", "Several changes")
	out := Outcome{Head: git("rev-parse", "HEAD"), Base: base, BaseRef: "main"}
	d, err := changes.ReadReview(t.Context(), dir, base, out.Head)
	if err != nil || len(d.Files) != 18 {
		t.Fatal("bad fixture", err, len(d.Files))
	}
	j := webhook.Job{Repo: "org/example", Number: 3}
	rn := Runner{Cfg: Config{FixturePaths: []string{"fixtures/**"}}, Previous: &ReviewRevision{ID: "prior-run", Repo: j.Repo, Number: j.Number, Base: base, BaseRef: "main", Head: previous}}
	passes := slices.DeleteFunc(slices.Clone(d.Pieces), func(p changes.Diff) bool { return p.Files[0].Path == "src/03.js" })
	rn.reviewUpdate(t.Context(), dir, base, j, &out, d, passes)
	u := out.SinceReview
	data, err := json.Marshal(u)
	if err != nil || u == nil || u.Changed != 17 || u.Files != 18 || len(u.Paths) != maxUpdatePaths ||
		strings.Contains(string(data), "fixture") || strings.Contains(string(data), "03.js") {
		t.Fatal(u, err)
	}
}

func TestPrioritizeUpdatesKeepsGroupsAndSplitSections(t *testing.T) {
	group := func(id string, paths ...string) changes.Diff {
		d := changes.Diff{Context: id}
		for _, p := range paths {
			d.Files = append(d.Files, changes.File{Path: p})
		}
		return d
	}
	in := []changes.Diff{
		group("a", "a.go"), group("b", "b.go", "b_test.go"), group("c", "c.go"),
		group("d1", "d.go"), group("d2", "d.go", "e.go"),
		group("f", "f.go"), group("g", "g.go"), group("h", "a_test.go"), group("i", "tests/i.js"), group("j", "docs/j.md"),
	}
	got := slices.Clone(in)
	prioritizeUpdates(got, map[string]bool{"b_test.go": true, "c.go": true, "e.go": true, "g.go": true, "tests/i.js": true, "docs/j.md": true})
	for i, want := range []int{1, 2, 0, 3, 4, 6, 5, 8, 7, 9} {
		if !reflect.DeepEqual(got[i], in[want]) {
			t.Fatal("wrong group", i, got[i])
		}
	}
	prioritized := slices.Clone(got)
	prioritizeUpdates(got, nil)
	if !reflect.DeepEqual(got, prioritized) {
		t.Fatal("changed order without comparison")
	}
}
