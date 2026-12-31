package policy

import (
	"maps"
	"slices"
	"testing"
)

func TestScriptOnlyClassificationRetainsOtherCategories(t *testing.T) {
	const script = "apps/web/package.json"
	const vendored = "vendor/ui/package.json"
	const lock = "apps/web/package-lock.json"
	paths := []string{script, vendored, lock, "nested/package.json", ".npmrc"}
	proofs := map[string]ScriptEdit{script: ScriptAutomation, vendored: ScriptAutomation, lock: ScriptAutomation}
	before := maps.Clone(proofs)
	got := SupplyChainWithScripts(paths, nil, proofs)
	want := []struct{ category, path string }{
		{"Dependency manifests and locks", lock},
		{"Package registry configuration", ".npmrc"},
		{"Build and release automation", script},
		{"Vendored code and submodules", vendored},
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected checks %+v", got)
	}
	for i, check := range want {
		if got[i].Name != check.category || got[i].Path != check.path {
			t.Errorf("check %d was %+v", i, got[i])
		}
	}
	slices.Reverse(paths)
	if !slices.Equal(got, SupplyChainWithScripts(paths, nil, proofs)) || !maps.Equal(proofs, before) {
		t.Fatal("ordering changed the checks or mutated the proof set")
	}
}

func TestScriptOnlyClassificationRequiresExactManifestProof(t *testing.T) {
	const manifest = "ui/package.json"
	names := []string{manifest}
	proofs := map[string]ScriptEdit{manifest: ScriptAutomation, "ui/Package.json": ScriptAutomation, "ui/go.mod": ScriptAutomation}
	original := SupplyChainWithGitlinks(names, nil)
	rows := SupplyChainWithScripts(names, nil, proofs)
	if len(rows) != 1 || rows[0].Name != "Build and release automation" || rows[0].Path != manifest ||
		len(original) != 1 || original[0].Name != "Dependency manifests and locks" {
		t.Fatal("script-only changes should be grouped with build changes")
	}
	if !slices.Equal(original, SupplyChainWithScripts(names, nil, map[string]ScriptEdit{manifest: 0})) {
		t.Fatal("false proof changed the categories")
	}
	other := []string{"other/package.json", "ui/Package.json", "ui/go.mod", "../bad"}
	if !slices.Equal(SupplyChainWithGitlinks(other, nil), SupplyChainWithScripts(other, nil, proofs)) {
		t.Fatal("non-matching paths changed classification")
	}
	if !slices.Equal(SupplyChainWithGitlinks(names, names), SupplyChainWithScripts(names, names, proofs)) || proofs[manifest] != ScriptAutomation {
		t.Fatal("a gitlink was treated as a regular script edit or the proof set was modified")
	}
}

func TestRemovedTestInputsDoNotClearOtherRequirements(t *testing.T) {
	const ui = "tests/ui/package.json"
	const pipeline = ".github/actions/check/package.json"
	const vendored = "vendor/tests/package.json"
	const lock = "tests/ui/package-lock.json"
	proofs := map[string]ScriptEdit{ui: RemovedTestInputs, pipeline: RemovedTestInputs, vendored: RemovedTestInputs, lock: RemovedTestInputs}
	if got := SupplyChainWithScripts([]string{ui}, nil, proofs); len(got) != 0 {
		t.Fatalf("unexpected flags %+v", got)
	}
	rows := SupplyChainWithScripts([]string{ui, pipeline, vendored, lock}, nil, proofs)
	if len(rows) != 3 || rows[0].Path != lock || rows[1].Path != pipeline || rows[2].Path != vendored {
		t.Fatalf("lost independent checks %+v", rows)
	}
	if rows := SupplyChainWithScripts([]string{ui}, []string{ui}, proofs); !slices.Equal(rows, SupplyChainWithGitlinks([]string{ui}, []string{ui})) {
		t.Fatal("unexpected gitlink exemption")
	}
	if rows := SupplyChainWithScripts([]string{ui}, nil, map[string]ScriptEdit{ui: 99}); !slices.Equal(rows, SupplyChainWithGitlinks([]string{ui}, nil)) {
		t.Fatal("unknown classification accepted")
	}
}
