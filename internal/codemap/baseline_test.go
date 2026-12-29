package codemap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func checkBase(t testing.TB, req Request, want bool, wantErr error) {
	t.Helper()
	ok, err := MatchesBase(t.Context(), req)
	if ok != want || !errors.Is(err, wantErr) {
		t.Fatalf("MatchesBase = %v, %v, want %v, %v", ok, err, want, wantErr)
	}
}

func TestMatchesBaseRejectsOverlays(t *testing.T) {
	r := synthetic(t)
	files := map[string]string{"core.ts": "export const x = 1"}
	for i := range maxPaths {
		files[fmt.Sprintf("caller%d.ts", i)] = "import './core';"
	}
	r.req.Base = r.commit(files)
	checkBase(t, r.req, false, nil)
	if report := readReport(t, r.req); report.Partial || !report.Truncated {
		t.Fatal("fixture must sample a complete map")
	}
	checkBase(t, r.req, true, nil)
	pr := r.req
	pr.Head = r.commit(map[string]string{"vendor/new.ts": "import '../core';"})
	if report := readReport(t, pr); !report.Partial {
		t.Fatal("fixture must have a partial overlay")
	}
	// The PR itself is never a maintenance baseline. Its limited overlay
	// also must not make the exact trusted base appear incomplete.
	t.Setenv("PATH", "")
	checkBase(t, pr, false, nil)
	checkBase(t, r.req, true, nil)
	for _, mutate := range []func(*Request){
		func(q *Request) { q.Base = pr.Head },
		func(q *Request) { q.Head = q.Base },
		func(q *Request) { q.MergeBase = q.Base },
		func(q *Request) { q.Rebuild = true },
		func(q *Request) { q.SupportingInputs = true },
		func(q *Request) { q.Base = "main" },
		func(q *Request) { q.Base = strings.Repeat("0", 40) },
		func(q *Request) { q.Installation++ },
		func(q *Request) { q.RepositoryID++ },
		func(q *Request) { q.RepositoryID = 0 },
	} {
		req := r.req
		mutate(&req)
		checkBase(t, req, false, nil)
	}
}

func TestMatchesBaseCoverage(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"README.md": "no supported source files"})
	if report := readReport(t, r.req); report.Partial || report.Files != 0 {
		t.Fatal("expected a complete empty baseline")
	}
	checkBase(t, r.req, true, nil)
	old := r.req
	r.req.Base = r.commit(map[string]string{"lib.ts": "export const x=2", "vendor/ignored.ts": "ignored"})
	if report := readReport(t, r.req); !report.Partial || report.Skipped != 1 {
		t.Fatal("expected a partial baseline")
	}
	checkBase(t, r.req, false, ErrPartialMap)
	checkBase(t, old, false, nil)
	if info, err := Lookup(t.Context(), r.req, "lib.ts"); err != nil || !info.Partial || info.Focus != "lib.ts" {
		t.Fatal("the limited map should remain searchable")
	}
	// Resolver limits have the same meaning even when no file was skipped.
	g := traceDiamond()
	g.partial = true
	checkBase(t, traceCache(t, g, nil), false, ErrPartialMap)
}

func TestMatchesBaseScopeReadOnlyAndIntegrity(t *testing.T) {
	req := traceCache(t, traceDiamond(), nil)
	store, err := openCache(req, "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	name := store.filename()
	data, err := store.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	req.Dir = filepath.Join(t.TempDir(), "absent")
	req.Repo = "sample/renamed"
	checkBase(t, req, true, nil)
	missing := req
	missing.CacheDir = filepath.Join(t.TempDir(), "missing")
	checkBase(t, missing, false, nil)
	for _, p := range []string{missing.CacheDir, req.Dir} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("maintenance created a checkout or cache directory")
		}
	}
	foreign := req
	foreign.RepositoryID++
	dst, err := openCache(foreign, "")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.WriteFile(dst.filename(), data, 0600); err != nil {
		t.Fatal(err)
	}
	checkBase(t, foreign, false, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := MatchesBase(ctx, req); ok || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled maintenance returned a healthy index")
	}
	// Damage to metadata outside the compact graph invalidates the checksum.
	data[len(data)-1] ^= 1
	if err := store.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	checkBase(t, req, false, nil)
	if after, err := store.ReadFile(name); err != nil || !bytes.Equal(data, after) {
		t.Fatal("the health check rewrote a damaged snapshot")
	}
	if err := store.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := store.Symlink(dst.filename(), name); err != nil {
		t.Fatal(err)
	}
	if ok, err := MatchesBase(t.Context(), req); ok || err == nil {
		t.Fatal("the health check followed a symlink")
	}
}

func TestMatchesBaseRejectsMalformedEdges(t *testing.T) {
	g := traceDiamond()
	g.links[1] = g.links[0]
	checkBase(t, traceCache(t, g, nil), false, nil)
	g = traceDiamond()
	g.links[0], g.links[1] = g.links[1], g.links[0]
	checkBase(t, traceCache(t, g, nil), false, nil)
	g = graph{paths: []string{"a.ts"}}
	for i := range maxFileEdges + 1 {
		to := fmt.Sprintf("z%03d.ts", i)
		g.paths = append(g.paths, to)
		g.links = append(g.links, Link{"a.ts", to, "imports"})
	}
	checkBase(t, traceCache(t, g, nil), false, nil)
}

func BenchmarkMatchesBase(b *testing.B) {
	for _, size := range []struct{ files, edges, symbols int }{
		{100, 200, 0}, {1501, 3000, 0}, {maxFiles, maxEdges, 0}, {maxFiles, maxEdges, 32},
	} {
		b.Run(fmt.Sprintf("%d_files_%d_symbols", size.files, size.symbols), func(b *testing.B) {
			width := size.files - 4
			g := traceFanout(width, size.edges-width-3)
			defs := make([]string, size.symbols)
			for i := range defs {
				defs[i] = fmt.Sprintf("SyntheticModuleExport%02d", i)
			}
			files := make(map[string]*file, len(g.paths))
			for i, p := range g.paths {
				files[p] = &file{OID: fmt.Sprintf("%040x", i+1), Defs: defs}
			}
			req := traceCache(b, g, files)
			store, err := openCache(req, "")
			if err != nil {
				b.Fatal(err)
			}
			fi, err := store.Stat(store.filename())
			store.Close()
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.SetBytes(fi.Size())
			for b.Loop() {
				if ok, err := MatchesBase(b.Context(), req); !ok || err != nil {
					b.Fatal("valid index rejected")
				}
			}
			b.ReportMetric(float64(fi.Size()), "snapshot_bytes")
		})
	}
}
