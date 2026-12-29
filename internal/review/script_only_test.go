package review

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestScriptOnlyReviewUsesSelectedCommitPair(t *testing.T) {
	dir := t.TempDir()
	run := supplyGit(t, "git", dir)
	run("init", "-q", "--template=")
	file := filepath.Join(dir, "package.json")
	revision := func(body string) string {
		t.Helper()
		pipelineWrite(t, file, body+"\n", 0600)
		run("add", "package.json")
		return run("commit-tree", run("write-tree"), "-m", "Synthetic npm manifest")
	}
	base := revision(`{"scripts":{"test":"first"},"dependencies":{"example":"1.2.3"}}`)
	scripts := revision(`{"dependencies":{"example":"1.2.3"},"scripts":{"test":"next"}}`)
	mixed := revision(`{"dependencies":{"example":"1.2.4"},"scripts":{"test":"next"}}`)
	opaque := revision(`{"devDependencies":{"example":"workspace:*"},"scripts":{"test":"first"}}`)
	opaqueScripts := revision(`{"devDependencies":{"example":"workspace:*"},"scripts":{"test":"next"}}`)
	opaqueMixed := revision(`{"devDependencies":{"example":"file:../example"},"scripts":{"test":"next"}}`)
	metadata := revision(`{"dependencies":{"example":"1.2.3"},"scripts":{"test":"next"},"private":true}`)
	invalid := revision(`{"dependencies":{"example":"1.2.3"},"scripts":{"test":"next","test":"ambiguous"}}`)
	// Neither the staged manifest nor the mutable working copy can prove
	// which fields were changed in the selected history.
	pipelineWrite(t, file, "{}\n", 0600)
	rn := Runner{Cfg: Config{Rules: []policy.Rule{{Name: "Companion", When: "package.json", Require: "validation.md"}}}}
	out := Outcome{Status: "running", BaseRef: "main"}
	for _, tc := range []struct {
		base, head    string
		scripts, rows int
		partial       bool
	}{
		{base, scripts, 1, 0, false},
		{base, mixed, 0, 1, false},
		{opaque, opaqueScripts, 1, 0, true},
		{opaque, opaqueMixed, 0, 0, true},
		{base, metadata, 0, 0, false},
		{base, invalid, 0, 0, true},
	} {
		out.Base, out.Head = tc.base, tc.head
		job := webhook.Job{Head: tc.head, Reason: "synchronize"}
		if !rn.requirements(t.Context(), dir, tc.base, job, &out) || !out.supplyPending() ||
			len(out.PolicyFailures) != 1 || out.PolicyFailures[0].Name != "Companion" {
			t.Fatal("manifest classification bypassed a required check")
		}
		want := []string{"full_diff", "publishers", "versions_integrity"}
		if tc.scripts != 0 {
			want = []string{"full_diff", "build_sources"}
		}
		if out.ScriptOnlyCount != tc.scripts || !slices.Equal(policy.SupplyChecklist(out.SupplyChain), want) {
			t.Fatalf("unexpected script count %d or required checks %+v", out.ScriptOnlyCount, out.SupplyChain)
		}
		s := out.Dependencies
		if s == nil || s.Partial != tc.partial || s.Total != tc.rows || len(s.Changes) != tc.rows {
			t.Fatal("dependency summary changed when classifying scripts")
		}
		if tc.rows == 1 && (s.Changes[0].Before != "1.2.3" || s.Changes[0].After != "1.2.4") {
			t.Fatal("the version delta must use the selected commits")
		}
	}
}

func TestRemovedTestCommandsRequireMatchingGitDeletions(t *testing.T) {
	const manifest = "tests/ui/package.json"
	const before = `{"scripts":{"test":"node --test --test-concurrency=1 keep.cjs old.cjs nested/drop.js"}}`
	const after = `{"scripts":{"test":"node --test --test-concurrency=1 keep.cjs"}}`
	original := replaySnapshot{manifest: before, "tests/ui/keep.cjs": "kept\n", "tests/ui/old.cjs": "old\n", "tests/ui/nested/drop.js": "drop\n", "nested/drop.js": "unrelated\n"}
	for _, tc := range []struct {
		name    string
		extra   replaySnapshot
		count   int
		pending bool
	}{
		{"deleted", nil, 2, false},
		{"one remains", replaySnapshot{"tests/ui/nested/drop.js": "drop\n"}, 0, true},
		{"one edited", replaySnapshot{"tests/ui/old.cjs": "edited\n"}, 0, true},
		{"changed flags", replaySnapshot{manifest: `{"scripts":{"test":"node --test --test-concurrency=2 keep.cjs"}}`}, 0, true},
		{"new script", replaySnapshot{manifest: `{"scripts":{"test":"node --test --test-concurrency=1 keep.cjs","build":"node compile.js"}}`}, 0, true},
		{"manifest change", replaySnapshot{manifest: `{"scripts":{"test":"node --test --test-concurrency=1 keep.cjs"},"private":true}`}, 0, true},
		{"workflow", replaySnapshot{".github/workflows/tests.yml": "name: Test\n"}, 2, true},
		{"lockfile", replaySnapshot{"tests/ui/package-lock.json": "{}\n"}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updated := replaySnapshot{manifest: after, "tests/ui/keep.cjs": "kept\n"}
			for p, s := range tc.extra {
				updated[p] = s
			}
			dir, base, head := replayHistory(t, original, updated)
			rn := Runner{}
			out := Outcome{Status: "running", Base: base, Head: head, BaseRef: "main", RemovedTestCount: 99}
			job := webhook.Job{Head: head, Reason: "synchronize"}
			if !rn.requirements(t.Context(), dir, base, job, &out) || out.RemovedTestCount != tc.count || out.supplyPending() != tc.pending || out.SupplyReviewed != "" {
				t.Fatalf("unexpected removal count %d, categories %+v", out.RemovedTestCount, out.SupplyChain)
			}
			out.Status = "completed"
			result, _ := gateResult("high", out)
			if (result == "success") == tc.pending {
				t.Fatalf("unexpected check %q", result)
			}
			if tc.name != "deleted" {
				return
			}
			if out.ScriptOnlyCount != 0 {
				t.Fatal("double counted test removal")
			}
			d, err := changes.ReadReview(t.Context(), dir, base, head)
			if err != nil {
				t.Fatal(err)
			}
			rn.Cfg.Rules = []policy.Rule{{Name: "Test policy", When: manifest, Require: "plan.md"}}
			if !rn.checkRequirements(t.Context(), dir, base, job, &out, d) || len(out.PolicyFailures) != 1 || out.supplyPending() {
				t.Fatal("lost project rule")
			}
			if conclusion, _ := gateResult("high", out); conclusion != "failure" {
				t.Fatal("ignored project rule")
			}
			d.Partial = true
			rn.checkRequirements(t.Context(), dir, base, job, &out, d)
			if !out.supplyPending() || out.RemovedTestCount != 0 {
				t.Fatal("partial diff classified as only test deletions")
			}
			d.Partial = false
			for i, f := range d.Files {
				if f.Path == manifest {
					d.Files[i].ModeChanged = true
				}
			}
			rn.checkRequirements(t.Context(), dir, base, job, &out, d)
			if !out.supplyPending() {
				t.Fatal("mode change lost")
			}
			report := savedReportExample()
			report.SupplyChain = nil
			report.RemovedTestCount = 2
			body, _, _, err := GitHubReportBody("o/r", 3, report, "summary")
			if err != nil || !strings.Contains(body, "**2** deleted test files") || strings.Contains(body, "Pending dependency or build checks") {
				t.Fatal("misleading GitHub summary")
			}
		})
	}
}

func TestRemovedTestCountUsesDistinctRepositoryPaths(t *testing.T) {
	const updated = `{"scripts":{"test":"node --test kept.js"}}`
	before := replaySnapshot{
		"package.json":    `{"scripts":{"test":"node --test kept.js ui/old.js"}}`,
		"ui/package.json": `{"scripts":{"test":"node --test old.js kept.js"}}`,
		"kept.js":         "root\n", "ui/kept.js": "nested\n", "ui/old.js": "removed\n",
	}
	after := replaySnapshot{"package.json": updated, "ui/package.json": updated, "kept.js": "root\n", "ui/kept.js": "nested\n"}
	dir, base, head := replayHistory(t, before, after)
	rn := Runner{}
	out := Outcome{Status: "running", Base: base, Head: head, BaseRef: "main"}
	if !rn.requirements(t.Context(), dir, base, webhook.Job{Head: head, Reason: "synchronize"}, &out) || out.RemovedTestCount != 1 || out.supplyPending() {
		t.Fatalf("one file referenced twice counted as %d deleted tests", out.RemovedTestCount)
	}
}
