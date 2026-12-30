package codemap

import (
	"fmt"
	"slices"
	"testing"
)

func TestScanPrioritiesOrderIndependentSignals(t *testing.T) {
	files := []ScanFile{
		{Path: "a.ts", Consumers: 20, TestDistance: 3, RecentEdits: 50},
		{Path: "b.ts", Consumers: 3, TestDistance: 4, RecentEdits: 5},
		{Path: "c.ts", Consumers: 3},
		{Path: "d.ts", Consumers: 2, RecentEdits: 2},
		{Path: "e.ts", Consumers: 10, RecentEdits: 4},
		{Path: "f.ts", Consumers: 3, RecentEdits: 3},
		{Path: "g.ts", TestDistance: 1},
		{Path: "h.test.ts", Test: true, Consumers: 11, RecentEdits: 7},
		{Path: "i.ts", Consumers: 3, RecentEdits: 3},
		{Path: "j.ts", RecentEdits: 6},
		{Path: "k.ts", RecentEdits: 3, Consumers: 4},
	}
	if got := TestPriorities(files, nil); !slices.Equal(got, []int{9, 4, 10, 5, 8, 2, 1}) {
		t.Fatalf("unexpected static order %v", got)
	}
	got := TestPriorities(files, map[string]TestEvidence{
		"a.ts":      {Measured: true},
		"c.ts":      {Lost: true},
		"d.ts":      {Measured: true, Lost: true},
		"e.ts":      {Measured: true},
		"f.ts":      {Measured: true, Missed: true, Lost: true},
		"g.ts":      {Measured: true, Missed: true},
		"h.test.ts": {Measured: true, Missed: true},
	})
	if !slices.Equal(got, []int{5, 6, 3, 2, 9, 10, 8, 1}) {
		t.Fatalf("unexpected order with coverage and comparison %v", got)
	}
	if files[0].Path != "a.ts" || files[6].Path != "g.ts" {
		t.Fatal("ranking reordered the graph")
	}
}

func TestScanEditsReachBeyondNavigationSample(t *testing.T) {
	// Omit one file to shift all the scan indices away from the history
	// order. Never include the omitted file in counts or suggestions.
	paths := []string{"a.js"}
	var files []ScanFile
	index := map[string]int{}
	w := &changeWindow{Compared: 5, Edits: []int{5}}
	for i := range 26 {
		p := fmt.Sprintf("file%02d.ts", i)
		paths = append(paths, p)
		w.Edits = append(w.Edits, 3)
		files = append(files, ScanFile{Path: p, TestDistance: 1})
		index[p] = i
	}
	files[25].TestDistance = 0
	history := w.scanPatterns(paths, index, files)
	if history == nil || len(history.Often) != 24 || !history.Limited || history.Often[0].Path != files[0].Path || files[0].RecentEdits != 3 {
		t.Fatal("navigation sample changed", history)
	}
	if got := TestPriorities(files, nil); !slices.Equal(got, []int{25}) {
		t.Fatal("omitted eligible file after the first 24", got)
	}
	fresh := []ScanFile{{Path: "a.js"}}
	if w.scanPatterns(paths[:1], map[string]int{"a.js": 0}, fresh) != nil || fresh[0].RecentEdits != 0 {
		t.Fatal("invalid history contributed edit counts")
	}
}

func BenchmarkTestPriorities(b *testing.B) {
	files := make([]ScanFile, maxFiles)
	for i := range files {
		files[i] = ScanFile{Path: fmt.Sprintf("src/part%05d.ts", i), Consumers: 3 + i%15, TestDistance: (i % 2) * 5}
	}
	for b.Loop() {
		if n := len(TestPriorities(files, nil)); n != len(files) {
			b.Fatal(n)
		}
	}
}
