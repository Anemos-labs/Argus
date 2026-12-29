package policy

import (
	"maps"
	"slices"
	"testing"
)

func TestScriptOnlyClassificationRetainsOtherSupplyChecks(t *testing.T) {
	const script = "apps/web/package.json"
	const vendored = "vendor/ui/package.json"
	const lock = "apps/web/package-lock.json"
	paths := []string{script, vendored, lock, "nested/package.json", ".npmrc"}
	proofs := map[string]bool{script: true, vendored: true, lock: true}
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
	proofs := map[string]bool{manifest: true, "ui/Package.json": true, "ui/go.mod": true}
	original := SupplyChainWithGitlinks(names, nil)
	rows := SupplyChainWithScripts(names, nil, proofs)
	if !slices.Equal(SupplyChecklist(rows), []string{"full_diff", "build_sources"}) ||
		VerifiedSupply(rows, SupplyChecklist(original)) || VerifiedSupply(original, SupplyChecklist(rows)) {
		t.Fatal("script changes need an independent build review")
	}
	if !slices.Equal(original, SupplyChainWithScripts(names, nil, map[string]bool{manifest: false})) {
		t.Fatal("false proof changed the required checks")
	}
	other := []string{"other/package.json", "ui/Package.json", "ui/go.mod", "../bad"}
	if !slices.Equal(SupplyChain(other), SupplyChainWithScripts(other, nil, proofs)) {
		t.Fatal("non-matching paths changed classification")
	}
	if !slices.Equal(SupplyChainWithGitlinks(names, names), SupplyChainWithScripts(names, names, proofs)) || !proofs[manifest] {
		t.Fatal("a gitlink was treated as a regular script edit or the proof set was modified")
	}
}
