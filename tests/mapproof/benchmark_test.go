package mapproof

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

// BenchmarkMapLifecycle measures the same six-file PR against one target tip
// with three cache starting points. Exclude synthetic history construction,
// state reset and oracle checks. Include local Git reads, cache IO, graph
// work and construction of the actual review context in each sample.
func BenchmarkMapLifecycle(b *testing.B) {
	h := ledgerHistory(b, 32, false)
	pr := h.cases[1] // Forked three pushes behind the release target.
	control := analyze(b, request(h, b.TempDir(), pr))
	checkWork(b, pr, nil, control)
	newScores().record(b, pr.name, expectations(pr), control, false)
	for _, mode := range []string{"Rebuild", "Warm", "MissedThree"} {
		b.Run(mode, func(b *testing.B) {
			req := request(h, b.TempDir(), pr)
			seed := req
			seed.Head, seed.MergeBase = "", ""
			var prior tree
			switch mode {
			case "Rebuild":
				req.Rebuild = true
			case "Warm":
				analyze(b, seed)
				prior = pr.base.files
			case "MissedThree":
				seed.Base = h.first.oid
				prior = h.first.files
			}
			want := parses(prior, pr.base.files, slices.Collect(maps.Keys(pr.base.files)))
			wantText := control.Context(maxContext)
			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				if mode == "MissedThree" {
					b.StopTimer()
					analyze(b, seed)
					b.StartTimer()
				}
				r, err := codemap.Analyze(ctx, req)
				text := r.Context(maxContext)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				if text != wantText || r.Parsed != want || r.Reused != control.Files-want {
					b.Fatalf("unexpected work or output in %s", mode)
				}
				equivalent(b, mode, r, control)
				b.StartTimer()
			}
			b.ReportMetric(float64(want), "base-parses/op")
			b.ReportMetric(float64(control.Files-want), "reused/op")
			b.ReportMetric(float64(control.HeadParsed), "head-parses/op")
			b.ReportMetric(float64(len(wantText)), "prompt-bytes/op")
		})
	}
}

// Isolate serialization from Git and cache work. These per-call retrieval
// counts are deterministic observations, not model-quality scores.
func BenchmarkMapPrompt(b *testing.B) {
	h := ledgerHistory(b, 0, false)
	pr := h.cases[1]
	out := analyze(b, request(h, b.TempDir(), pr))
	o := expectations(pr)
	for _, n := range budgets {
		b.Run(fmt.Sprintf("%dKiB", n/1024), func(b *testing.B) {
			view := parseEvidence(b, out, n)
			callers := 0
			for _, p := range o.callers {
				if view.paths[p] {
					callers++
				}
			}
			var text string
			b.ReportAllocs()
			for b.Loop() {
				text = out.Context(n)
			}
			b.ReportMetric(float64(len(text)), "prompt-bytes/op")
			b.ReportMetric(float64(callers), "callers/op")
			b.ReportMetric(float64(len(view.tests)), "test-labels/op")
		})
	}
}
