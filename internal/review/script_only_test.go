package review

import (
	"path/filepath"
	"slices"
	"testing"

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
