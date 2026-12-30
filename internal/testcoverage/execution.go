package testcoverage

import (
	"cmp"
	"slices"
)

// Test indexes Report.TestPaths. Counts are unique locations for that test.
// A line can be exercised by several tests, so these counts are not additive.
type TestHit struct {
	Test   int `json:"test"`
	First  int `json:"first"` // line or start of the first block
	Lines  int `json:"lines"`
	Blocks int `json:"blocks"`
}

type execution struct {
	test *target
	position
}

func (r *reader) testFile(raw string) *target {
	name, _ := r.relative(raw)
	if t := r.files[name]; t != nil && t.Test {
		return t
	}
	return nil
}

func (r *reader) attribute(t, test *target, p position) error {
	if t.hits == nil {
		t.hits = make(map[execution]struct{})
	}
	key := execution{test, p}
	if _, ok := t.hits[key]; ok {
		return nil
	}
	if r.associations >= maxRecords {
		return errContext
	}
	r.associations++
	t.hits[key] = struct{}{}
	return nil
}

// Index only tests with hits surviving the edit filter and any later
// mismatch. No raw context or unmatched test path belongs in the report.
func (r *reader) indexTests(files []*target) {
	if r.associations == 0 {
		return
	}
	r.testIndex = make(map[*target]int)
	var tests []*target
	for _, f := range files {
		for hit := range f.hits {
			if _, ok := r.testIndex[hit.test]; !ok {
				tests = append(tests, hit.test)
				r.testIndex[hit.test] = 0
			}
		}
	}
	slices.SortFunc(tests, func(a, b *target) int { return cmp.Compare(a.Path, b.Path) })
	for i, test := range tests {
		r.out.TestPaths = append(r.out.TestPaths, test.Path)
		r.testIndex[test] = i
	}
}

func (r *reader) testHits(t *target) []TestHit {
	if len(t.hits) == 0 {
		return nil
	}
	counts := map[int]TestHit{}
	for hit := range t.hits {
		id := r.testIndex[hit.test]
		entry := counts[id]
		entry.Test = id
		if entry.First == 0 || hit.start < entry.First {
			entry.First = hit.start
		}
		if hit.startColumn > 0 {
			entry.Blocks++
		} else {
			entry.Lines++
		}
		counts[id] = entry
	}
	result := make([]TestHit, 0, len(counts))
	for _, v := range counts {
		result = append(result, v)
	}
	slices.SortFunc(result, func(a, b TestHit) int {
		return cmp.Or(cmp.Compare(b.Lines, a.Lines), cmp.Compare(b.Blocks, a.Blocks), cmp.Compare(a.Test, b.Test))
	})
	return result
}
