package policy

import "slices"

// SupplyChecklist returns the ordered operator checks for a single revision's
// SupplyChainWithGitlinks result. Only exact category names are identifiers.
// Display paths may be omitted and several files can share a category.
// Empty, unknown or duplicate categories produce no usable checklist.
func SupplyChecklist(rows []Failure) []string {
	// Keep the names explicit. A new or renamed classifier result must be
	// reviewed before an operator can attest to it with existing answers.
	type rule struct {
		name string
		ids  []string
	}
	rules := [...]rule{
		{"Dependency manifests and locks", []string{"publishers", "versions_integrity"}},
		{"Package registry configuration", []string{"registries"}},
		{"Build and release automation", []string{"build_sources"}},
		{"Vendored code and submodules", []string{"imported_code"}},
		{"Invalid changed path", []string{"path_list"}},
	}
	if len(rows) == 0 || len(rows) > len(rules) {
		return nil
	}
	var needed [len(rules)]bool
	for _, row := range rows {
		i := slices.IndexFunc(rules[:], func(r rule) bool { return r.name == row.Name })
		if i < 0 || needed[i] {
			return nil
		}
		needed[i] = true
	}
	// Each category adds one check, with a second for dependencies.
	out := make([]string, 1, len(rows)+2)
	out[0] = "full_diff"
	for i, r := range rules {
		if needed[i] {
			out = append(out, r.ids...)
		}
	}
	return out
}

// VerifiedSupply checks only the exact sequence of operator answers. Callers
// must authenticate the human decision and bind it to the same project, PR,
// revisions, target branch and review restrictions before relying on it.
func VerifiedSupply(rows []Failure, answers []string) bool {
	want := SupplyChecklist(rows)
	return len(want) > 0 && slices.Equal(want, answers)
}
