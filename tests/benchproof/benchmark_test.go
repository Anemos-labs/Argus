package benchproof

import (
	"testing"

	"github.com/anemos-labs/reviewer/internal/codemap"
	"github.com/anemos-labs/reviewer/internal/memory"
)

// BenchmarkReviewContext times the same PR and memory transition with three
// index starting points. The historical evidence is reset before every sample
// so even a warm graph must detect the three stale claims on every iteration.
func BenchmarkReviewContext(b *testing.B) {
	const unrelated = 200
	const files = 11 + 3*unrelated
	h := newHistory(b, unrelated)
	for _, mode := range []struct {
		name   string
		parsed int
	}{
		{"Rebuild", files},
		{"Warm", 0},
		{"Skipped", 5},
	} {
		b.Run(mode.name, func(b *testing.B) {
			f := newFixture(b, h)
			f.addNotes(b)
			if mode.name == "Warm" {
				f.analyze(b, h.current, "", false)
			}
			store := f.open(b)
			var r codemap.Report
			var m memory.Result
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				if mode.name == "Skipped" {
					f.analyze(b, h.old, "", false)
				}
				entries, err := store.List(f.scope)
				if err != nil {
					b.Fatal(err)
				}
				for _, entry := range entries {
					if entry.Status == memory.Stale {
						if _, err := store.Reconfirm(f.scope, entry.ID); err != nil {
							b.Fatal(err)
						}
					}
				}
				checkNotes(b, f.validate(b, h.old), 0, org, stable, changed, removed, partial)

				b.StartTimer()
				r = f.analyze(b, h.current, h.pr, mode.name == "Rebuild")
				ctx := r.Context(4096)
				m = f.validate(b, h.current)
				b.StopTimer()

				checkMap(b, r, files, mode.parsed, changedFiles, currentImpact)
				checkNotes(b, m, 3, org, stable)
				if len(ctx) == 0 || len(ctx) > 4096 {
					b.Fatalf("unexpected graph context length %d", len(ctx))
				}
				b.StartTimer()
			}
			b.ReportMetric(float64(r.Parsed), "base-parses/op")
			b.ReportMetric(float64(r.Reused), "reused/op")
			b.ReportMetric(float64(r.HeadParsed), "head-parses/op")
			b.ReportMetric(float64(r.Impacted), "affected/op")
			b.ReportMetric(float64(m.Stale), "stale/op")
		})
	}
}
