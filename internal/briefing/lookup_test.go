package briefing

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExactLookupsUseOnlyScreenedRevision(t *testing.T) {
	t.Parallel()
	d := newCheckout(t, map[string]string{
		"usage.go":         "rate := LocalRate()\n",
		"other.go":         "rate := LocalRateLimit()\n",
		"z/rates.go":       "// LocalRate() sets the local rate.\n" + strings.Repeat("// neighboring rules\n", 600) + "func LocalRate() float64 { return 1.5 }\n",
		"docs/behavior.md": strings.Repeat("unrelated behavior\n", 850) + "Rates are rounded down.\n",
		"excluded.ts":      "doNotInclude(LocalRate())\n",
		"tests/keys.go":    "doNotInclude(LocalRate())\n",
	})
	head := d.commit(t)
	l, err := OpenLibrary(t.Context(), string(d), head, nil, func(name string) bool { return name == "excluded.ts" })
	if err != nil {
		t.Fatal(err)
	}
	d.put(t, "usage.go", "edited working copy")
	prior := []Span{{Path: "z/rates.go", Start: 1, End: 13}}
	queries := []Lookup{{Symbol: "LocalRate"}, {Path: "docs/behavior.md", Line: 851}, {Symbol: "LocalRate"}, {Path: "excluded.ts", Line: 1}}
	s, n, err := l.Resolve(t.Context(), queries, prior, 6000)
	if err != nil || n != 2 || len(s.Spans) != 3 || len(s.Context) > 6000 || s.Spans[0].Path != "z/rates.go" ||
		!strings.Contains(s.Context, "return 1.5") || !strings.Contains(s.Context, "rounded down") ||
		!strings.Contains(s.Context, "rate := LocalRate()") || strings.Contains(s.Context, "doNotInclude") || strings.Contains(s.Context, "LocalRateLimit") {
		t.Fatalf("lookup coverage %v answered %d error %v", s.Spans, n, err)
	}
	for _, bad := range []Lookup{{}, {Path: "usage.go"}, {Path: "usage.go", Line: 2}, {Path: "../usage.go", Line: 1},
		{Path: "tests/keys.go", Line: 1}, {Path: "usage.go", Symbol: "LocalRate"}, {Symbol: "Rate"},
		{Symbol: "LocalRate()"}, {Symbol: "LocalRate", Line: 1}, {Symbol: strings.Repeat("a", 97)}} {
		if r, k, err := l.Resolve(t.Context(), []Lookup{bad}, nil, 1024); err != nil || r.Context != "" || k != 0 {
			t.Fatal("unexpected lookup match")
		}
	}
	if r, n, err := l.Resolve(t.Context(), append(queries, Lookup{Symbol: "LocalRate"}), nil, 6000); r.Context != "" || n != 0 || err != nil {
		t.Fatal("oversized request")
	}
	if r, n, err := l.Resolve(t.Context(), queries, nil, 50); r.Context != "" || n != 0 || err != nil {
		t.Fatal("short record")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, n, err := l.Resolve(ctx, queries, nil, 6000); r.Context != "" || n != 0 || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled lookup")
	}
}
