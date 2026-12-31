package briefing

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"
)

var navigation = flag.Bool("navigation", false, "score the public navigation study on stdin")

// Only benchmarks/reviewbench/navigation.py feeds this test. Keep the
// grammar packages, benchmark contents and source offsets out of Argus.
type navigationSample struct {
	Lang, Ext, Src string
	Decl           [][3]int // name start, name end, end of function
	Calls          [][2]int
}

type navigationScore struct {
	files, classified, declarations, falseDefs, calls, located, probes int
}

func (s navigationSample) measure(t *testing.T) navigationScore {
	t.Helper()
	data := []byte(s.Src)
	lang := languageGroup("file." + s.Ext)
	found := func(start, end int) bool {
		if start < 0 || end <= start || end > len(data) {
			t.Fatal("invalid name range")
		}
		rank := 1
		if callAfter(data[end:]) {
			rank = 3
		}
		_, declared := lookupScore(lang, data, start, rank)
		return declared
	}
	r := navigationScore{files: 1, declarations: len(s.Decl), calls: len(s.Calls)}
	for _, d := range s.Decl {
		if found(d[0], d[1]) {
			r.classified++
		}
		// Probe the start of the row containing the byte midpoint
		// between the name and end. Skip single-line and nested probes.
		if d[2] < d[1] || d[2] > len(data) {
			t.Fatal("invalid function extent")
		}
		mid := d[1] + (d[2]-d[1])/2
		if d[2]-d[1] < 5 || slices.ContainsFunc(s.Decl, func(c [3]int) bool {
			return d[0] < c[0] && c[0] <= mid && mid < c[2] && c[2] <= d[2]
		}) {
			continue
		}
		line := bytes.LastIndexByte(data[:mid], '\n') + 1
		if line < d[1] {
			continue
		}
		r.probes++
		if declarationNear(lang, data, line) == string(data[d[0]:d[1]]) {
			r.located++
		}
	}
	for _, c := range s.Calls {
		if found(c[0], c[1]) {
			r.falseDefs++
		}
	}
	return r
}

func TestNavigationStudy(t *testing.T) {
	if !*navigation {
		t.Skip("run benchmarks/reviewbench/navigation.py")
	}
	rows := bufio.NewScanner(os.Stdin)
	rows.Buffer(nil, 8<<20)
	results := map[string]navigationScore{}
	for rows.Scan() {
		var sample navigationSample
		if json.Unmarshal(rows.Bytes(), &sample) != nil || sample.Lang == "total" || !identifierName(sample.Lang) || !identifierName(sample.Ext) || len(sample.Src) > 300000 {
			t.Fatal("invalid navigation record")
		}
		s := sample.measure(t)
		for _, name := range []string{sample.Lang, "total"} {
			r := results[name]
			r.files += s.files
			r.declarations += s.declarations
			r.classified += s.classified
			r.falseDefs += s.falseDefs
			r.calls += s.calls
			r.located += s.located
			r.probes += s.probes
			results[name] = r
		}
	}
	if rows.Err() != nil || len(results) == 0 {
		t.Fatal("missing or incomplete navigation input")
	}
	fmt.Println("language files definitions_found/checked calls_mistaken/checked surrounding_function_found/probed")
	for _, lang := range slices.Sorted(maps.Keys(results)) {
		r := results[lang]
		fmt.Printf("%s %d %d/%d %d/%d %d/%d\n", lang, r.files, r.classified, r.declarations, r.falseDefs, r.calls, r.located, r.probes)
	}
}

func TestNavigationPositions(t *testing.T) {
	t.Parallel()
	src := "// café\r\nclass Cart {\r\n  amount() {\r\n    return this.price();\r\n  }\r\n}"
	start := bytes.Index([]byte(src), []byte("amount"))
	call := bytes.Index([]byte(src), []byte("price"))
	end := bytes.IndexByte([]byte(src), '}') + 1
	item := navigationSample{Ext: "ts", Src: src, Decl: [][3]int{{start, start + 6, end}}, Calls: [][2]int{{call, call + 5}}}
	if score := item.measure(t); score != (navigationScore{files: 1, classified: 1, declarations: 1, calls: 1, located: 1, probes: 1}) {
		t.Fatal(score)
	}
}
