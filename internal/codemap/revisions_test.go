package codemap

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLocalScanRebindsMeasurementsToEachModule(t *testing.T) {
	r := synthetic(t)
	base := r.commit(map[string]string{
		"go.mod":    "module example.invalid/from\ngo 1.22\n",
		"lib/a.go":  "package lib\n\nfunc Add() int {return 1}",
		"page.html": "<p>First</p>\r\n<p>Second</p>\r\n",
	})
	head := r.commit(map[string]string{
		"lib/go.mod": "module example.invalid/into\ngo 1.22\n",
		"page.html":  "<p>Only</p>",
	})
	result, err := ScanRevisions(t.Context(), r.req.Dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scan      ScanReport
		module    string
		pageLines int
	}{
		{result.Before, "example.invalid/from/lib/a.go", 2},
		{result.After, "example.invalid/into/a.go", 1},
	} {
		files := tc.scan.Files
		if len(files) != 2 || files[0].Path != "lib/a.go" || files[0].GoFile != tc.module || files[0].SourceLines != 3 ||
			files[1].Path != "page.html" || files[1].GoFile != "" || files[1].SourceLines != tc.pageLines {
			t.Fatalf("invalid source bounds: %+v", files)
		}
		raw, err := json.Marshal(tc.scan)
		if err != nil || strings.Contains(string(raw), "example.invalid") || strings.Contains(string(raw), "SourceLines") {
			t.Fatal("local matching hints escaped scan")
		}
	}
}
