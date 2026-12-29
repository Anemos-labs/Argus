package codemap

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkAnalyze compares the same synthetic single-file PR against a
// 1,501-file mixed repository. Cold includes a full rebuild and durable write,
// warm reads that snapshot from disk, and advance alternates two target tips
// differing in one file. All include Git IO and impact analysis.
func BenchmarkAnalyze(b *testing.B) {
	r := synthetic(b)
	files := map[string]string{"go.mod": "module demo.invalid/test\n"}
	for i := range 500 {
		var goFile, tsFile, pyFile strings.Builder
		fmt.Fprintf(&goFile, "package p%d\n", i)
		if i > 0 {
			fmt.Fprintf(&goFile, "import p \"demo.invalid/test/pkg/p%d\"\nfunc Related() int { return p.N0() }\n", i-1)
			fmt.Fprintf(&tsFile, "export { x0 as related } from './m%d';\n", i-1)
			fmt.Fprintf(&pyFile, "from modules.m%d import x0 as related\n", i-1)
		}
		for k := range 24 {
			fmt.Fprintf(&goFile, "func N%d() int { return %d }\n", k, i+k)
			fmt.Fprintf(&tsFile, "export const x%d = %d;\n", k, i+k)
			fmt.Fprintf(&pyFile, "def x%d(): return %d\n", k, i+k)
		}
		files[fmt.Sprintf("pkg/p%d/n.go", i)] = goFile.String()
		files[fmt.Sprintf("src/m%d.ts", i)] = tsFile.String()
		files[fmt.Sprintf("modules/m%d.py", i)] = pyFile.String()
	}
	r.req.MergeBase = r.commit(files)
	r.req.Base = r.commit(map[string]string{"src/m370.ts": files["src/m370.ts"] + "\nexport const extra=1;\n"})
	r.git("checkout", "-q", "-b", "topic", r.req.MergeBase)
	r.req.Head = r.commit(map[string]string{"pkg/p240/n.go": files["pkg/p240/n.go"] + "\nfunc Extra() int { return 99 }\n"})
	readReport(b, r.req)
	for _, mode := range []string{"cold", "warm", "advance"} {
		b.Run(mode, func(b *testing.B) {
			req := r.req
			req.Rebuild = mode == "cold"
			b.ReportAllocs()
			var out Report
			for b.Loop() {
				if mode == "advance" {
					if req.Base == r.req.Base {
						req.Base = req.MergeBase
					} else {
						req.Base = r.req.Base
					}
				}
				out = readReport(b, req)
				if out.Files != len(files) || out.Changed != 1 || out.Impacted != 3 || out.HeadParsed != 1 {
					b.Fatal("incorrect benchmark report")
				}
			}
			want := map[string]int{"cold": len(files), "warm": 0, "advance": 1}[mode]
			if out.Parsed != want || out.Reused != len(files)-want {
				b.Fatal("incorrect benchmark counters")
			}
			b.ReportMetric(float64(out.Parsed+out.HeadParsed), "parsed/op")
			b.ReportMetric(float64(out.Reused), "reused/op")
		})
	}
}
