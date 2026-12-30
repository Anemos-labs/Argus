package testcoverage

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestPythonCoverageScopesHitsAndDropsIdentifiers(t *testing.T) {
	const costs = "tests/test_cost.py"
	const credits = "tests/test_credit.py"
	src := []Source{
		{Path: "prices.py", Lines: 6, Selected: true, Changes: [][2]int{{2, 3}, {5, 5}}},
		{Path: costs, Test: true}, {Path: credits, Test: true}, {Path: "internal/helper.py"},
	}
	observed := `{"meta":{"format":3,"version":"7.18.1","branch_coverage":false,"show_contexts":true},
	  "files":{"prices.py":{"executed_lines":[1,2,3,4,6],"missing_lines":[5],"excluded_lines":[],
	    "contexts":{
	      "1":[""],
	      "2":["tests/test_credit.py::test_free|run","tests/test_cost.py::test_total[private-param]|run","tests/test_cost.py::test_total[x]|run","internal/helper.py::fake|run","/other/tests/test_credit.py::test_x|run"],
	      "3":["tests/test_credit.py::test_free|run","tests/test_cost.py::test_setup|setup"],
	      "4":["tests/test_cost.py::test_total[private-param]|run"],"6":["private-unknown"]},
	    "functions":{"private":{}}}}}`
	for _, reports := range [][]string{{observed}, {observed, observed}} {
		r := read(t, src, reports...)
		if r.Lines != (Counts{Hit: 2, Missed: 1}) || len(r.Files) != 1 || !reflect.DeepEqual(r.TestPaths, []string{costs, credits}) ||
			!reflect.DeepEqual(r.Files[0].Tests, []TestHit{{Test: 1, First: 2, Lines: 2}, {Test: 0, First: 2, Lines: 1}}) {
			t.Fatalf("wrong edited lines or test attribution %#v", r)
		}
		raw, _ := json.Marshal(r)
		for _, term := range []string{"private", "test_total", "setup", "helper.py", "other/", "test_free"} {
			if strings.Contains(string(raw), term) {
				t.Fatalf("included a context or unmatched path %s", term)
			}
		}
	}
}

func TestCoverageAssociatesOnlyPositiveMeasurementsFromThatTest(t *testing.T) {
	src := []Source{{Path: "src/view.js", Lines: 12, Selected: true}, {Path: "tests/cart.cjs", Test: true},
		{Path: "app.go", Lines: 12, Selected: true}, {Path: "app_test.go", Test: true}}
	a := write(t, "SF:src/view.js\nDA:3,1\nDA:7,0\nend_of_record")
	b := write(t, "SF:src/view.js\nDA:3,0\nDA:7,1\nend_of_record")
	g := write(t, "mode: count\napp.go:1.1,6.2 2 1\napp.go:7.1,8.2 1 0\n")
	files := []Input{{File: b}, {File: a, Test: "tests/cart.cjs"}, {File: g, Test: "app_test.go"}}
	r, err := Read(t.Context(), "/project", src, files)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.TestPaths, []string{"app_test.go", "tests/cart.cjs"}) ||
		!reflect.DeepEqual(r.Files[0].Tests, []TestHit{{Test: 0, First: 1, Blocks: 1}}) ||
		!reflect.DeepEqual(r.Files[1].Tests, []TestHit{{Test: 1, First: 3, Lines: 1}}) || r.Lines.Hit != 2 {
		t.Fatalf("mixed suite and specific hits %+v", r)
	}
	src[0].Lines = 5
	r, err = Read(t.Context(), "/project", src, files)
	if err != nil || r.OutOfRange != 1 || len(r.TestPaths) != 1 || len(r.Files[1].Tests) > 0 {
		t.Fatal("a stale source retained test credit")
	}
	for _, name := range []string{"not-visible.cjs", "../tests/cart.cjs", "src/view.js", "/another/tests/cart.cjs"} {
		if _, err = Read(t.Context(), "/project", src, []Input{{File: a, Test: name}}); !errors.Is(err, errTest) || strings.Contains(err.Error(), name) {
			t.Fatal("invalid test selected")
		}
	}
}

func TestPythonReportVersionsAndPhases(t *testing.T) {
	src := []Source{{Path: "cost.py", Selected: true, Lines: 7}, {Path: "tests/test_cost.py", Test: true}, {Path: "test_other.py", Test: true}}
	for _, format := range []string{"", `"format": 2,`, `"format": 3,`} {
		// A static context can prefix the pytest node ID. Parameter
		// delimiters inside brackets do not begin a new file or phase.
		data := `{
		  "files": { "cost.py": {
		    "executed_lines": [ 1, 2, 3, 5 ],
		    "missing_lines": [6], "excluded_lines": [4],
		    "contexts": {
		      "1": ["py312|tests/test_cost.py::TestPrice::test_cost[a::b|c]|run"],
		      "2": ["test_other.py::test_other|setup", "test_other.py::test_other|teardown"],
		      "3": ["test_other.py::x|tests/test_cost.py::test_cost|run", "x|y|test_other.py::test_y|run", ""],
		      "4": ["test_other.py::test_other|run"],
		      "5": ["tests/test_cost.py::test_more|run"]
		    },
		    "functions":{"test_other":{"executed_lines":[4]}}
		  } },
		  "meta" : { ` + format + `"version":"7", "show_contexts":true }
		}`
		c := read(t, src, data)
		if c.TestReports != 1 || !reflect.DeepEqual(c.TestPaths, []string{"tests/test_cost.py"}) ||
			c.Lines != (Counts{Hit: 4, Missed: 1}) || !reflect.DeepEqual(c.Files[0].Tests, []TestHit{{Test: 0, First: 1, Lines: 2}}) {
			t.Fatalf("interpreted non-run contexts as tests: %+v", c)
		}
	}
	aggregate := `{"meta":{"version":"6.5"},"files":{"cost.py":{"executed_lines":[1,3],"missing_lines":[2]}}}`
	if c := read(t, src, aggregate); c.TestReports != 0 || len(c.TestPaths) > 0 || c.Lines != (Counts{Hit: 2, Missed: 1}) {
		t.Fatal(c)
	}
	withContexts := `{"meta":{"version":"7","show_contexts":true},"files":{"cost.py":{"executed_lines":[],"missing_lines":[1],"contexts":{"1":["test_other.py::test|run"]}}}}`
	for _, reports := range [][]string{{aggregate, withContexts}, {withContexts, aggregate}} {
		if c := read(t, src, reports...); c.TestReports != 1 || len(c.TestPaths) > 0 || c.Lines != (Counts{Hit: 2, Missed: 1}) {
			t.Fatal("credited a test with another run's hit")
		}
	}
	isolated := Input{Test: "tests/test_cost.py", File: write(t, aggregate)}
	c, err := Read(t.Context(), "/project", src, []Input{isolated})
	if err != nil || c.TestReports != 1 || !reflect.DeepEqual(c.Files[0].Tests, []TestHit{{First: 1, Lines: 2}}) {
		t.Fatal("isolated run was not credited", err)
	}
	if _, err = Read(t.Context(), "/project", src, []Input{{Test: isolated.Test, File: write(t, withContexts)}}); !errors.Is(err, errTestContexts) {
		t.Fatal("explicit assignment overrode report contexts")
	}
	for _, id := range []string{"", "test_other.py"} {
		if _, err = Read(t.Context(), "/project", src, []Input{isolated, {Test: id, File: isolated.File}}); !errors.Is(err, errTestConflict) {
			t.Fatal("double assignment allowed")
		}
	}
}

func TestMalformedPythonReportsAreRejectedWithoutIdentifiers(t *testing.T) {
	const valid = `{"meta":{"version":"7","format":3,"show_contexts":true},"files":{"file.py":{"executed_lines":[1],"missing_lines":[2],"contexts":{"1":["private"]}}}}`
	for _, invalid := range []string{
		`{"meta":{}}`, valid + "[]", valid[:len(valid)-1],
		`{"meta":false}`, `{"files":`,
		strings.Replace(valid, `"version":"7"`, `"version":7`, 1),
		strings.Replace(valid, `"show_contexts":true`, `"show_contexts":null`, 1),
		strings.Replace(valid, `"file.py":{`, `"file.py":{"executed_lines":[],`, 1),
		strings.Replace(valid, `"format":3`, `"format":4`, 1),
		strings.Replace(valid, `"format":3`, `"format":null`, 1),
		strings.Replace(valid, `"format":3`, `"format":3,"format":3`, 1),
		strings.Replace(valid, "true", "false", 1),
		strings.Replace(valid, `"missing_lines"`, `"other"`, 1),
		strings.Replace(valid, "[2]", "[1]", 1),
		strings.Replace(valid, "[2]", "[0]", 1),
		strings.Replace(valid, "[2]", "[1.5]", 1),
		strings.Replace(valid, "[2]", `["private"]`, 1),
		strings.Replace(valid, "[2]", `null`, 1),
		strings.Replace(valid, `"1":`, `"1":[],"1":`, 1),
		strings.Replace(valid, `"1":`, `"01":`, 1),
		strings.Replace(valid, `["private"]`, `[false]`, 1),
		strings.Replace(valid, `["private"]`, `"private"`, 1),
	} {
		c, err := Read(t.Context(), "/project", nil, []Input{{File: write(t, invalid)}})
		if c != nil || !errors.Is(err, errFormat) || strings.Contains(err.Error(), "private") {
			t.Errorf("invalid input produced a report or an unsafe error: %v", err)
		}
	}
	r := reader{ctx: t.Context(), contexts: maxRecords}
	if !errors.Is(r.python([]byte(valid)), errContext) {
		t.Fatal("context budget ignored for an unmatched file")
	}
}

func TestContextLimitsStopParsingBeforeReturningPartialResults(t *testing.T) {
	const data = `{"meta":{"version":"7","show_contexts":true},"files":{"cost.py":{"executed_lines":[1],"missing_lines":[],"contexts":{"1":["test_cost.py::test|run"]}}}}`
	for _, tc := range []struct {
		records, associations int
		want                  error
	}{{maxRecords, 0, errLimit}, {0, maxRecords, errContext}} {
		r := reader{ctx: t.Context(), records: tc.records, associations: tc.associations, files: map[string]*target{
			"cost.py":      {Source: Source{Path: "cost.py", Lines: 1, Selected: true}},
			"test_cost.py": {Source: Source{Path: "test_cost.py", Test: true}},
		}}
		if err := r.python([]byte(data)); !errors.Is(err, tc.want) {
			t.Fatalf("expected %v, got %v", tc.want, err)
		}
	}
}
