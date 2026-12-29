package codemap

import (
	"fmt"
	"testing"
)

func TestExamples(t *testing.T) {
	var o oracle
	defer o.finish()
	type result struct {
		focus   string
		matches []string
		in, out int
	}
	check := func(paths []string, links []Link, query string) Neighborhood {
		t.Helper()
		files := map[string]*file{}
		for _, p := range paths {
			files[p] = &file{}
		}
		r, err := neighborhood(t.Context(), &snapshot{Files: files}, graph{paths: paths, links: links}, query)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	paths := []string{"FILE.go", "README.md", "docs/README.md", "notes.go", "readme.md", "src/File.go"}
	links := []Link{{From: "readme.md", To: "notes.go"}, {From: "docs/README.md", To: "README.md"}, {From: "FILE.go", To: "README.md"}}
	rows := []struct {
		query           string
		want, alternate result
	}{
		{"readme.md", result{"readme.md", []string{"readme.md", "README.md", "docs/README.md"}, 0, 1}, result{"readme.md", []string{"readme.md", "docs/README.md"}, 0, 1}},
		{"README.md", result{"README.md", []string{"README.md", "docs/README.md", "readme.md"}, 2, 0}, result{"README.md", []string{"README.md", "docs/README.md"}, 2, 0}},
		{"ReadMe.md", result{"README.md", []string{"README.md", "docs/README.md", "readme.md"}, 2, 0}, result{"docs/README.md", []string{"docs/README.md"}, 0, 1}},
		{"file.go", result{"FILE.go", []string{"FILE.go", "src/File.go"}, 0, 1}, result{"src/File.go", []string{"src/File.go"}, 0, 0}},
		{"NOTES.go", result{"notes.go", []string{"notes.go"}, 1, 0}, result{"", []string{}, 0, 0}},
		{"notes.go", result{"notes.go", []string{"notes.go"}, 1, 0}, result{"notes.go", []string{"notes.go"}, 1, 0}},
		{"src/", result{"src/File.go", []string{"src/File.go"}, 0, 0}, result{"src/File.go", []string{"src/File.go"}, 0, 0}},
		{"unknown", result{"", []string{}, 0, 0}, result{"", []string{}, 0, 0}},
	}
	for _, r := range rows {
		got := check(paths, links, r.query)
		if got.Total != len(got.Matches) || got.Truncated {
			t.Fatalf("%s unexpected truncation", r.query)
		}
		o.compare(t, r.query, result{got.Focus, got.Matches, len(got.Incoming), len(got.Outgoing)}, r.want, r.alternate)
	}
	many := []string{}
	for i := range 30 {
		many = append(many, fmt.Sprintf("src/page%02d.go", i))
	}
	r := check(many, nil, "page")
	if !r.Truncated || r.Total != 30 {
		t.Fatal("lost the total match count")
	}
	o.compare(t, "first page of paths", r.Matches, many[:24], many[:24])
}
