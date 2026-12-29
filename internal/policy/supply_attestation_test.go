package policy

import (
	"slices"
	"strings"
	"testing"
)

func eachSupplyOrder[T any](values []T, visit func([]T)) {
	work := slices.Clone(values)
	var permute func(int)
	permute = func(start int) {
		if start == len(work) {
			visit(work)
			return
		}
		for i := start; i < len(work); i++ {
			work[start], work[i] = work[i], work[start]
			permute(start + 1)
			work[start], work[i] = work[i], work[start]
		}
	}
	permute(0)
}

func TestSupplyChecklistExhaustive(t *testing.T) {
	// Use the real classifier with independent expected IDs for each file.
	// In particular, its invalid path warning comes first in the input and
	// requires the last check in the output.
	inputs := []struct{ path, ids string }{
		{"service/go.sum", "publishers versions_integrity"},
		{"client/.npmrc", "registries"},
		{"Dockerfile", "build_sources"},
		{"vendor/library/value.go", "imported_code"},
		{"bad//path", "path_list"},
	}
	all := strings.Fields("full_diff publishers versions_integrity registries build_sources imported_code path_list")
	var categoryOrders, answerOrders, requiredOrders, accepted int
	for mask := 1; mask < 1<<len(inputs); mask++ {
		var paths []string
		want := []string{"full_diff"}
		for i, in := range inputs {
			if mask&(1<<i) != 0 {
				paths = append(paths, in.path)
				want = append(want, strings.Fields(in.ids)...)
			}
		}
		rows := SupplyChainWithGitlinks(paths, nil)
		if len(rows) != len(paths) {
			t.Fatalf("incomplete fixture for %v: %+v", paths, rows)
		}
		eachSupplyOrder(rows, func(input []Failure) {
			categoryOrders++
			before := slices.Clone(input)
			got := SupplyChecklist(input)
			if !slices.Equal(got, want) || !VerifiedSupply(input, want) {
				t.Fatalf("%v: got %v, want %v", input, got, want)
			}
			got[0], got[len(got)-1] = "edited", "edited"
			if !slices.Equal(input, before) || !slices.Equal(SupplyChecklist(input), want) {
				t.Fatal("a checklist shared mutable state with its inputs or another result")
			}
		})

		// Enumerate every sequence of distinct known IDs, including empty,
		// reordered partial answers and unrelated extra categories.
		for subset := 0; subset < 1<<len(all); subset++ {
			var candidate []string
			for i, id := range all {
				if subset&(1<<i) != 0 {
					candidate = append(candidate, id)
				}
			}
			required := slices.Equal(candidate, want)
			eachSupplyOrder(candidate, func(answers []string) {
				answerOrders++
				if required {
					requiredOrders++
				}
				before := slices.Clone(answers)
				ok := VerifiedSupply(rows, answers)
				if ok {
					accepted++
				}
				if ok != slices.Equal(before, want) || !slices.Equal(before, answers) {
					t.Fatalf("%v: incorrect verdict or input mutation for %v", paths, before)
				}
			})
		}
		for i, id := range want {
			for _, altered := range []string{"", strings.ToUpper(id), " " + id, id + "\t", id + "\x00", "future_check"} {
				answers := slices.Clone(want)
				answers[i] = altered
				if VerifiedSupply(rows, answers) {
					t.Fatalf("accepted altered answer %q", altered)
				}
			}
			if VerifiedSupply(rows, slices.Insert(slices.Clone(want), i, id)) {
				t.Fatalf("accepted repeated answer %q", id)
			}
		}
	}
	if categoryOrders != 325 || answerOrders != 424700 || requiredOrders != 9002 || accepted != 31 {
		t.Fatalf("checked %d input orders, %d answer orders, %d complete orders, accepted %d",
			categoryOrders, answerOrders, requiredOrders, accepted)
	}
}

func TestSupplyChecklistRejectsAmbiguousRows(t *testing.T) {
	all := SupplyChain([]string{"go.mod", ".npmrc", "Dockerfile", ".gitmodules", "../path"})
	complete := SupplyChecklist(all)
	if len(complete) != 7 {
		t.Fatal("fixture needs all categories")
	}
	reject := func(rows []Failure, plausible []string) {
		t.Helper()
		if SupplyChecklist(rows) != nil {
			t.Fatalf("usable checklist for invalid input %+v", rows)
		}
		for _, answers := range [][]string{nil, {}, {"full_diff"}, plausible, complete} {
			if VerifiedSupply(rows, answers) {
				t.Fatalf("accepted ambiguous input %+v with %v", rows, answers)
			}
		}
	}
	reject(nil, nil)
	reject(SupplyChain([]string{"README.md"}), nil)
	reject(make([]Failure, 64), complete)
	for _, row := range all {
		one := []Failure{row}
		valid := SupplyChecklist(one)
		duplicate := Failure{Name: row.Name, Path: "other", Reason: "different example"}
		reject([]Failure{row, duplicate}, valid)
		for _, name := range []string{"", " ", "Manual review", "Future category", strings.ToLower(row.Name),
			row.Name + " ", "\n" + row.Name, row.Name + "\u200b", "bad\xff"} {
			unknown := Failure{Name: name, Path: row.Name, Reason: row.Name}
			reject([]Failure{unknown}, valid)
			reject([]Failure{row, unknown}, valid)
		}
	}
}

func TestSupplyChecklistOverlapsAndPointers(t *testing.T) {
	for _, tc := range []struct {
		paths, pointers []string
		ids             string
	}{
		{[]string{"a/go.mod", "a/go.sum", "b/go.sum"}, nil, "full_diff publishers versions_integrity"},
		{[]string{".github/actions/build/package.json", "vendor/tool/.npmrc"}, nil,
			"full_diff publishers versions_integrity registries build_sources imported_code"},
		{nil, []string{"runtime/engine"}, "full_diff imported_code"},
		{nil, []string{""}, "full_diff imported_code"},
		{nil, []string{"bad\npath"}, "full_diff imported_code path_list"},
		{[]string{""}, nil, "full_diff path_list"},
	} {
		rows := SupplyChainWithGitlinks(tc.paths, tc.pointers)
		want := strings.Fields(tc.ids)
		if !slices.Equal(SupplyChecklist(rows), want) || !VerifiedSupply(rows, want) {
			t.Fatalf("unexpected checks for %v, %v", tc.paths, tc.pointers)
		}
	}
	// Keep this guard independent of the path fixtures. A new classifier
	// rule needs a deliberate operator decision before it can be supported.
	for _, rule := range supplyRules {
		if SupplyChecklist([]Failure{{Name: rule.Name}}) == nil {
			t.Errorf("review missing operator checks for %q", rule.Name)
		}
	}
}
