package codemap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLookupOnlyUsesMatchingBaseline(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{
		"lib/service.ts":     "export { thing } from './thing';",
		"lib/thing.ts":       "export const thing=1;",
		"aaa/lib/service.ts": "export const unrelated=1;",
	}
	for i := range 200 {
		files[fmt.Sprintf("consumers/use%d.ts", i)] = "import '../lib/service';"
	}
	r.req.Base = r.commit(files)
	r.req.Head = r.commit(map[string]string{"head-only.ts": "import './lib/service';"})
	report := readReport(t, r.req)
	if slices.Contains(report.Paths, "consumers/use0.ts") {
		t.Fatal("test must search beyond the PR sample")
	}
	// Neither a checkout nor Git is required for search. An exact match wins
	// even if another substring would have sorted ahead of it.
	r.req.Dir = ""
	t.Setenv("PATH", "")
	out, err := Lookup(t.Context(), r.req, "lib/service.ts")
	if err != nil {
		t.Fatal(err)
	}
	if out.Focus != "lib/service.ts" || out.Base != r.req.Base || !slices.Equal(out.Matches, []string{"lib/service.ts", "aaa/lib/service.ts"}) ||
		out.Total != 2 || len(out.Incoming) != maxNeighbors || len(out.Outgoing) != 1 || out.Outgoing[0].To != "lib/thing.ts" ||
		!out.Truncated || out.Partial {
		t.Fatalf("unexpected focus %+v", out)
	}
	consumers, err := Lookup(t.Context(), r.req, "CONSUMER")
	if err != nil || len(consumers.Matches) != maxMatches || consumers.Total != 200 || !consumers.Truncated {
		t.Fatalf("case-insensitive search %+v %v", consumers, err)
	}
	empty, err := Lookup(t.Context(), r.req, "head-only")
	if err != nil || empty.Focus != "" || empty.Total != 0 || empty.Matches == nil || empty.Incoming == nil || empty.Outgoing == nil {
		t.Fatalf("head material surfaced or arrays missing %+v %v", empty, err)
	}
	for _, mutate := range []func(*Request){
		func(req *Request) { req.Base = req.Head },
		func(req *Request) { req.Installation++ },
		func(req *Request) { req.RepositoryID++ },
		func(req *Request) { req.RepositoryID = 0 },
		func(req *Request) { req.CacheDir = filepath.Join(r.req.CacheDir, "missing") },
	} {
		req := r.req
		mutate(&req)
		if _, err := Lookup(t.Context(), req, "lib"); !errors.Is(err, ErrNoMap) {
			t.Fatalf("cache identity check failed %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(r.req.CacheDir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("lookup created storage")
	}
	for _, query := range []string{"", "   ", "one\nfile", "bad\u202e", strings.Repeat("a", maxPathBytes+1)} {
		if _, err := Lookup(t.Context(), r.req, query); !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("%q returned %v", query, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Lookup(ctx, r.req, "service"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup returned %v", err)
	}
}
