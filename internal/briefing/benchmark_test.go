package briefing

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// These are independently selected facts in a synthetic quantity display
// example. The measurement checks only whether complete source lines reach
// the model input. No expected answers are placed in the checkout.
var facts = []string{
	"    return 1 <= count <= 15",
	"    return values[:15]",
	"Display batches from one to fifteen items.",
	"Trimming must preserve input order.",
	"Render counts without rounding.",
	"    return visible(len(rows))",
	"assert visible(15)",
	"assert not visible(16)",
}

func quantityExample(t testing.TB) Request {
	t.Helper()
	var source, contracts, tests strings.Builder
	source.WriteString("def visible(count):\n    return 1 <= count <= 15\n\nLABELS = {\n")
	contracts.WriteString("Display batches from one to fifteen items.\n\n## Display sizes\n")
	tests.WriteString("from lib.visibility import visible\nassert visible(15)\n")
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&source, "    %d: {'singular': 'batch of %d', 'plural': 'batches of %d'},\n", i, i, i)
		fmt.Fprintf(&contracts, "- A batch of %d occupies %d columns in the overview.\n", i, (i+2)/3)
		fmt.Fprintf(&tests, "assert visible(%d)  # allowed batch size %d\n", i, i)
	}
	source.WriteString("}\n\ndef trim(values):\n    return values[:15]\n")
	contracts.WriteString("\nTrimming must preserve input order.\n")
	tests.WriteString("assert not visible(16)\n")
	d := newCheckout(t, map[string]string{
		"lib/visibility.py":   source.String(),
		"lib/REQUIREMENTS.md": contracts.String(),
		"README.md":           "Render counts without rounding.\n",
		"views/badge.py":      "from lib.visibility import visible\n\ndef show(rows):\n    return visible(len(rows))\n",
		"tests/boundary.py":   tests.String(),
	})
	return Request{Dir: string(d), Head: d.commit(t), Changed: []string{"lib/visibility.py"}, Mapped: []string{"views/badge.py", "tests/boundary.py"}}
}

func includedFacts(t testing.TB, p Pack) int {
	t.Helper()
	lines := map[string]bool{}
	_, records, _ := strings.Cut(p.Context, "\n")
	for line := range strings.Lines(records) {
		var r struct{ Text string }
		if json.Unmarshal([]byte(line), &r) != nil {
			t.Fatal("missing excerpt boundary")
		}
		for s := range strings.SplitSeq(r.Text, "\n") {
			lines[s] = true
		}
	}
	count := 0
	for _, s := range facts {
		if lines[s] {
			count++
		}
	}
	return count
}

func TestSourceLineCoverage(t *testing.T) {
	r := quantityExample(t)
	unmapped := r
	unmapped.Mapped = nil
	if got := includedFacts(t, build(t, unmapped)); got != 5 {
		t.Fatalf("without map: found %d/%d source lines, want 5", got, len(facts))
	}
	prev := 0
	for _, budget := range []int{1024, 2048, 4096, 8192} {
		r.MaxBytes = budget
		p := build(t, r)
		n := includedFacts(t, p)
		t.Logf("budget=%d bytes=%d paths=%d lines=%d/%d", budget, p.Bytes, len(p.Paths), n, len(facts))
		if n < prev {
			t.Error("larger budget dropped expected source lines")
		}
		prev = n
	}
	if prev != len(facts) {
		t.Fatal("missing source lines at the default budget")
	}
}

func BenchmarkBuild(b *testing.B) {
	small := quantityExample(b)
	noMap := small
	noMap.Mapped = nil
	b.Run("NoMap", func(b *testing.B) { measure(b, noMap, true) })
	for _, budget := range []int{1024, 2048, 4096, 8192} {
		b.Run(fmt.Sprintf("Mapped%d", budget), func(b *testing.B) {
			r := small
			r.MaxBytes = budget
			measure(b, r, true)
		})
	}
	b.Run("Files500", func(b *testing.B) { measure(b, largeRequest(b), false) })
}

func measure(b *testing.B, r Request, example bool) {
	b.Helper()
	var result Pack
	var err error
	b.ReportAllocs()
	for b.Loop() {
		result, err = Build(b.Context(), r)
		if err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(result.Bytes), "context-B/op")
	b.ReportMetric(float64(result.ReadBytes), "read-B/op")
	b.ReportMetric(float64(len(result.Paths)), "paths/op")
	if example {
		b.ReportMetric(float64(includedFacts(b, result)), "source-lines/op")
	}
}
