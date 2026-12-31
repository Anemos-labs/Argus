package codemap

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func savedReport(t testing.TB, req Request) ScanReport {
	t.Helper()
	req.Dir, req.Head, req.MergeBase, req.Rebuild = "", "", "", false
	scan, err := Scan(t.Context(), req, nil)
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

func TestScanComparesOnlyDefaultBranchMaps(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	r.req.SavedScan = &ScanFilter{Key: "main", Exclude: func(s string) bool { return strings.HasPrefix(s, "demo/") }}
	base := r.commit(map[string]string{
		"app.test.ts":        "import {run} from './cart'; run()",
		"cart.ts":            "import {price} from './price'; export function run(){return price}",
		"price.ts":           "export const price=1",
		"shipping.ts":        "export const ship=2",
		"retired.ts":         "export const offer=3",
		"gone.test.ts":       "import {offer} from './retired'; void offer",
		"demo/still.test.ts": "import {price} from '../price'; void price",
		"stable.ts":          "export const stay=4",
	})
	r.req.Base = base
	readReport(t, r.req)
	if savedReport(t, r.req).Changes != nil {
		t.Fatal("first scan compared")
	}
	r.git("mv", "retired.ts", "offers.ts")
	r.git("rm", "--quiet", "gone.test.ts")
	r.req.Base = r.commit(map[string]string{
		"app.test.ts": "import {ship} from './shipping'; void ship",
		"added.ts":    "import {ship} from './shipping'; export const cost=ship",
	})
	// A PR can refresh the reusable default branch, but never supplies
	// either side of the comparison with its proposed changes.
	pr := r.req
	pr.Head = r.commit(map[string]string{"pr.test.ts": "import {price} from './price'; void price"})
	pr.RecentChanges = true
	readReport(t, pr)
	s := savedReport(t, r.req)
	c := s.Changes
	if c == nil || c.Base != base || c.Files != 7 || c.Tests != 2 || c.Links != 3 || c.Partial || len(c.Rows) != 6 {
		t.Fatalf("unexpected comparison %+v", c)
	}
	// Compare with a freshly resolved checkout, including a byte-identical move.
	var lost, gained []string
	for _, row := range c.Rows {
		f := s.Files[row.File]
		if f.TestDistance == 0 && row.TestDistance != 0 {
			lost = append(lost, f.Path)
		}
		if f.TestDistance != 0 && row.TestDistance == 0 && row.Kind != "new" {
			gained = append(gained, f.Path)
		}
		via := ""
		if row.EarlierCaller != nil {
			via = s.Files[*row.EarlierCaller].Path
		}
		switch f.Path {
		case "added.ts":
			if row.Kind != "new" {
				t.Fatal(row)
			}
		case "app.test.ts":
			if row.Kind != "edited" || !row.Test {
				t.Fatal(row)
			}
		case "price.ts":
			if row.Kind != "" || row.TestDistance != 2 || via != "cart.ts" {
				t.Fatal(row, via)
			}
		case "cart.ts":
			if row.Kind != "" || row.TestDistance != 1 || via != "app.test.ts" {
				t.Fatal(row, via)
			}
		case "offers.ts":
			if row.Kind != "moved" || via != "" {
				t.Fatal(row, via)
			}
		case "shipping.ts":
			if row.Consumers != 0 || f.Consumers != 1 || row.Kind != "" {
				t.Fatal(row)
			}
		default:
			t.Fatal("unexpected row", f.Path)
		}
	}
	if !slices.Equal(lost, []string{"cart.ts", "offers.ts", "price.ts"}) || !slices.Equal(gained, []string{"shipping.ts"}) {
		t.Fatal(lost, gained)
	}
	maps, err := ScanRevisions(t.Context(), r.req.Dir, base, r.req.Base)
	if err != nil {
		t.Fatal(err)
	}
	// The local checkout also includes the project's excluded demo test.
	if got := maps.CompareTestLinks(); !slices.Equal(got.Lost, []string{"cart.ts", "offers.ts"}) || !slices.Equal(got.Gained, gained) {
		t.Fatal(got.Lost, got.Gained)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, snippet := range []string{"gone.test", "retired.ts", "demo/", "pr.test", pr.Head, "export const", "scanKey", "earlierSteps"} {
		if strings.Contains(string(data), snippet) {
			t.Fatal("unavailable data", snippet)
		}
	}
	readReport(t, r.req)
	if !reflect.DeepEqual(savedReport(t, r.req), s) {
		t.Fatal("warm scan discarded comparison")
	}
	r.req.Base = pr.Head
	readReport(t, r.req)
	if d := savedReport(t, r.req).Changes; d == nil || d.Base != s.Base || d.Files != len(s.Files) {
		t.Fatal("did not advance", d)
	}
	r.req.Rebuild = true
	readReport(t, r.req)
	if savedReport(t, r.req).Changes != nil {
		t.Fatal("forced rebuild reused older facts")
	}
}

func TestSavedScanScopeAndBounds(t *testing.T) {
	t.Parallel()
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"a.ts": "export const sum=10"})
	readReport(t, r.req) // earlier release
	r.req.SavedScan = &ScanFilter{Key: "main"}
	readReport(t, r.req) // tag the same revision
	r.req.Base = r.commit(map[string]string{"b.ts": "export const sum=11"})
	readReport(t, r.req)
	s := savedReport(t, r.req)
	if s.Changes == nil || len(s.Changes.Rows) != 1 {
		t.Fatal(s.Changes)
	}
	for _, filter := range []*ScanFilter{nil, {Key: "other"}, {Key: "main", Exclude: func(p string) bool { return p == "a.ts" }}} {
		q := r.req
		q.SavedScan = filter
		if savedReport(t, q).Changes != nil {
			t.Fatal("crossed filter")
		}
	}
	if report, err := Scan(t.Context(), r.req, func(string) bool { return false }); err != nil || report.Changes != nil {
		t.Fatal(err, report.Changes)
	}
	d := savedChanges{ScanChanges: *s.Changes, Index: scanIndex(s.Files)}
	if !d.valid(s) {
		t.Fatal("valid changes ignored")
	}
	bad := 0
	for _, row := range []ScanChange{
		{File: -1}, {File: 2}, {Kind: "other"}, {Kind: "new", Consumers: 1}, {Consumers: -1},
		{TestDistance: 3}, {TestViaEmbed: true}, {EarlierCaller: &bad},
	} {
		modified := d
		modified.Rows = []ScanChange{row}
		if modified.valid(s) {
			t.Fatal("accepted", row)
		}
	}
	r.req.SavedScan = &ScanFilter{Key: "feature"}
	readReport(t, r.req)
	if savedReport(t, r.req).Changes != nil {
		t.Fatal("scope change kept comparison")
	}
	r.req.Base = r.commit(map[string]string{"c.ts": "export const cost=1"})
	r.req.SavedScan = &ScanFilter{Key: "main"}
	readReport(t, r.req)
	if savedReport(t, r.req).Changes != nil {
		t.Fatal("compared across branches")
	}
	r.req.Base = r.commit(map[string]string{"readme.md": "text"})
	readReport(t, r.req)
	if c := savedReport(t, r.req).Changes; c == nil || len(c.Rows) != 0 {
		t.Fatal("expected unchanged sources", c)
	}
}

func TestScanChangesAreOptional(t *testing.T) {
	due, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if scanDifferences(due, nil, nil, nil) != nil {
		t.Fatal("took time from the review")
	}
	old, now := sampleMaps(100)
	ctx, stop := context.WithCancel(t.Context())
	if c := scanDifferences(ctx, old, now, func(string) bool { stop(); return false }); c != nil {
		t.Fatal("returned canceled comparison")
	}
	old.Skipped = 1
	old.resolved.unresolved = 1
	checked := 0
	c := scanDifferences(t.Context(), old, now, func(string) bool { checked++; return false })
	if checked != 100 {
		t.Fatal("expected one check per distinct name", checked)
	}
	if c == nil || !c.Partial || !c.Uncertain || len(c.Rows) != 100 {
		t.Fatal(c)
	}
}

func sampleMaps(n int) (*snapshot, *snapshot) {
	old := &snapshot{Base: strings.Repeat("a", 40), Files: map[string]*file{}}
	now := &snapshot{Base: strings.Repeat("b", 40), Files: map[string]*file{}}
	for i := range n {
		name := fmt.Sprintf("src/item%05d.ts", i)
		if i == 0 {
			name = "a.test.ts"
		}
		old.resolved.paths = append(old.resolved.paths, name)
		old.Files[name] = &file{OID: old.Base}
		now.Files[name] = old.Files[name]
		if i > 0 {
			old.resolved.links = append(old.resolved.links, Link{old.resolved.paths[i-1], name, "imports"})
		}
	}
	now.resolved.paths = old.resolved.paths
	now.resolved.links = old.resolved.links[1:]
	now.Files[old.resolved.paths[0]] = &file{OID: now.Base}
	return old, now
}

func BenchmarkScanDifferences(b *testing.B) {
	old, now := sampleMaps(maxFiles)
	b.ReportAllocs()
	for b.Loop() {
		if c := scanDifferences(b.Context(), old, now, nil); c == nil || len(c.Rows) != maxFiles {
			b.Fatal("missing rows")
		}
	}
}
