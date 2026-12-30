package testcoverage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, content string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "report")
	if err := os.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func read(t *testing.T, sources []Source, content ...string) *Report {
	t.Helper()
	var names []Input
	for _, s := range content {
		names = append(names, Input{File: write(t, s)})
	}
	r, err := Read(t.Context(), "/project", sources, names)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLineUnionIsScopedAndSourceFree(t *testing.T) {
	sources := []Source{
		{Path: "src/a.ts", Lines: 20, Selected: true, Changes: [][2]int{{3, 5}, {10, 14}}},
		{Path: "src/b.py", Lines: 4, Selected: true, Changes: [][2]int{{2, 2}}},
		{Path: "test_a.py", Lines: 10},
		{Path: "src/c.ts", Lines: 4, Selected: true},
	}
	first := "\ufeffTN:private-test\r\nSF:/project/src/a.ts\r\nFN:3,doSomething\r\nDA:2,1\r\nDA:3,0\r\nDA:4,1\r\nDA:5,0\r\nDA:6,0\r\nDA:11,0\r\nDA:12,0\r\nBRDA:12,0,0,-\r\nLF:7\r\nLH:2\r\nend_of_record\r\nSF:src/b.py\nDA:3,1\nend_of_record\n"
	second := "SF:src\\a.ts\nDA:3,9,private-checksum\nDA:4,0\nDA:15,0\nend_of_record\nSF:../private-outside.py\nDA:1,0\nend_of_record\nSF:test_a.py\nDA:2,0\nend_of_record\n"
	r := read(t, sources, first, second)
	if r.Reports != 2 || r.Unmatched != 1 || r.NoData != 2 || r.Lines != (Counts{2, 3}) || r.Blocks != (Counts{}) || len(r.Files) != 3 {
		t.Fatal(r)
	}
	want := []Region{{Start: 5, End: 5}, {Start: 11, End: 12}, {Start: 3, End: 4, Hit: true}}
	if !slices.Equal(r.Files[0].Regions, want) || r.Files[1].State != "no_overlap" || r.Files[2].State != "missing" {
		t.Fatal(r.Files)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "test_a.py") || strings.Contains(string(raw), "doSomething") || strings.Contains(string(raw), "/project") {
		t.Fatal("report leaked input")
	}
	reversed, _ := json.Marshal(read(t, sources, second, first))
	if string(raw) != string(reversed) {
		t.Fatal("report order changed the union")
	}
}

func TestGoBlockIntersections(t *testing.T) {
	src := []Source{{Path: "app/with space/lib.go", GoPath: "example.com/team/with space/lib.go", Lines: 90, Selected: true, Changes: [][2]int{{11, 12}, {26, 28}}}}
	r := read(t, src, `mode: atomic
example.com/team/with space/lib.go:2.1,11.1 2 8
example.com/team/with space/lib.go:11.1,20.8 3 0
example.com/team/with space/lib.go:11.3,11.6 1 0
example.com/team/with space/lib.go:12.12,12.12 0 9
example.com/team/with space/lib.go:12.14,12.14 0 0
example.com/team/with space/lib.go:14.1,16.22 2 7
example.com/team/with space/lib.go:17.11,31.9 1 0
example.com/team/with space/lib.go:26.12,28.2 0 0`, `mode: set
app/with space/lib.go:11.1,20.8 3 1`)
	if r.Lines != (Counts{}) || r.Blocks != (Counts{1, 2}) || r.Unmatched != 0 || r.OutOfRange != 0 {
		t.Fatal(r)
	}
	want := []Region{{11, 11, 3, 6, false}, {17, 31, 11, 9, false}, {11, 20, 1, 8, true}}
	if !slices.Equal(r.Files[0].Regions, want) {
		t.Fatal(r.Files)
	}
}

func xmlReport(roots, pkg, filename, lines string) string {
	return `<?xml version="1.0"?><coverage><sources>` + roots + `</sources><packages><package name="` + pkg + `"><classes><class filename="` + filename + `"><methods><method><lines><line number="6" hits="1"/></lines></method></methods><lines>` + lines + `</lines></class></classes></package></packages></coverage>`
}

func TestCoberturaPathsAndSameNamedFiles(t *testing.T) {
	sources := []Source{
		{Path: "cache.go", GoPath: "example.org/lib/cache.go", Lines: 12, Selected: true},
		{Path: "proto/cache.go", GoPath: "example.org/lib/proto/cache.go", Lines: 18, Selected: true},
		{Path: "other/cache.go", GoPath: "example.org/other/cache.go", Lines: 18},
		{Path: "src/Billing.cs", Lines: 30, Selected: true},
	}
	xml := func(roots, pkg, name string) string {
		return xmlReport(roots, pkg, name, `<line number="8" hits="0" branch="true"/>`)
	}
	r := read(t, sources,
		xml("<source>/project</source>", "example.org/lib/proto", "cache.go"),
		xml("<source>src</source>", "Billing", "Billing.cs"),
		xml("<source>other</source><source>proto</source>", "unknown", "cache.go"),
		xml("", "unknown", "cache.go"),
		xml("", "unknown", "/elsewhere/proto/cache.go"),
		"SF:./src/Billing.cs\nDA:8,1\nend_of_record\n")
	if r.Lines != (Counts{1, 1}) || r.Ambiguous != 2 || r.Unmatched != 1 || r.NoData != 1 || len(r.Files) != 3 ||
		r.Files[0].State != "missing" || r.Files[1].Lines.Missed != 1 || r.Files[2].Lines.Hit != 1 {
		t.Fatalf("paths %+v", r)
	}
}

func TestKnownMismatchesNeverCountAsHits(t *testing.T) {
	src := []Source{
		{Path: "a.go", GoPath: "example.org/x/a.go", Selected: true, Lines: 9},
		{Path: "duplicate/a.go", GoPath: "example.org/x/a.go", Lines: 9},
		{Path: "app.go", Selected: true, Lines: 4},
	}
	r := read(t, src, "mode: count\nexample.org/x/a.go:1.2,9.1 5 3\n", "SF:app.go\nDA:2,1\nDA:100,0\nend_of_record")
	if r.OutOfRange != 1 || r.NoData != 1 || r.Ambiguous != 1 || r.Files[1].State != "out_of_range" ||
		len(r.Files[1].Regions) != 0 || r.Blocks != (Counts{}) || r.Lines != (Counts{}) {
		t.Fatal(r)
	}
	for _, pair := range [][2]string{
		{"SF:app.go\nDA:2,1,FIRST\nend_of_record", "SF:app.go\nDA:2,0,OTHER\nend_of_record"},
		{"mode: set\napp.go:2.1,2.3 2 1", "mode: set\napp.go:2.1,2.3 1 0"},
	} {
		got, err := Read(t.Context(), "/project", src, []Input{{File: write(t, pair[0])}, {File: write(t, pair[1])}})
		if got != nil || !errors.Is(err, errConflict) {
			t.Errorf("mismatch accepted: %v", err)
		}
	}
}

func TestReportLimitsAndInvalidData(t *testing.T) {
	src := []Source{{Path: "lib.py", Selected: true, Lines: 4000}}
	var fixture strings.Builder
	fixture.WriteString("TN:\nSF:lib.py\n")
	for line := 1; line <= 1000; line++ {
		fmt.Fprintf(&fixture, "DA:%d,%d\n", line, line%2)
	}
	fixture.WriteString("end_of_record\n")
	r := read(t, src, fixture.String())
	if !r.Files[0].Truncated || len(r.Files[0].Regions) != maxFileRegions || r.Lines != (Counts{500, 500}) || r.Files[0].Regions[0].Hit {
		t.Fatal("sampling changed totals")
	}
	for _, invalid := range []string{
		"", "private-no-format", "SF:private\nDA:2,0", "SF:lib.py\nDA:-1,5\nend_of_record", "SF:lib.py\nDA:1,-1\nend_of_record",
		"SF:lib.py\nSF:a\nend_of_record", "DA:10,1\nend_of_record", "SF:a\nDA:2,1,bad,x\nend_of_record", "SF:a\nDA:1,2\x00\nend_of_record",
		"mode: private\nlib.py:2.3,3.4 1 0", "mode: count\ninvalid", "mode: set\nx:1.2,1.1 1 0", "mode: atomic\nx:1.0,1.8 1 0",
		"<coverage/>", "<coverage><packages>", "<other/>", xmlReport("", "unlisted", "a", `<line number="2" hits="-1"/>`),
		xmlReport("", "lib", "lib.py", `<line number="2"/>`), xmlReport("", "lib", "lib.py", "") + "<coverage/>",
	} {
		out, err := Read(t.Context(), "/project", src, []Input{{File: write(t, invalid)}})
		if out != nil || !errors.Is(err, errFormat) {
			t.Errorf("invalid report accepted %q: %v", invalid, err)
		}
	}
	if _, err := Read(t.Context(), "/project", nil, make([]Input, MaxReports+1)); !errors.Is(err, errLimit) {
		t.Fatal(err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(write(t, fixture.String()), link); err != nil {
		t.Fatal(err)
	}
	large := write(t, "")
	if err := os.Truncate(large, maxBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{dir, link, large, filepath.Join(dir, "private")} {
		if _, err := Read(t.Context(), "/project", nil, []Input{{File: bad}}); !errors.Is(err, errFile) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, "", nil, []Input{{File: "private"}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLargeScanSharesLocationBudget(t *testing.T) {
	var sources []Source
	var input strings.Builder
	for i := range 100 {
		name := fmt.Sprintf("src/%03d.js", i)
		sources = append(sources, Source{Path: name, Selected: true, Lines: 700})
		fmt.Fprintln(&input, "SF:"+name)
		for line := 1; line <= 600; line++ {
			fmt.Fprintf(&input, "DA:%d,%d\n", line, line%2)
		}
		fmt.Fprintln(&input, "end_of_record")
	}
	r := read(t, sources, input.String())
	if r.Lines != (Counts{30000, 30000}) {
		t.Fatal(r.Lines)
	}
	for _, f := range r.Files {
		if !f.Truncated || len(f.Regions) != maxRegions/len(sources) || f.Regions[0].Hit {
			t.Errorf("%s did not get a fair sample", f.Path)
		}
	}
}
