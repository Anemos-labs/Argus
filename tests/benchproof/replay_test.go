package benchproof

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/memory"
)

type fixture struct {
	history
	scope memory.Scope
	cache string
	notes string
}

func newFixture(t testing.TB, h history) fixture {
	t.Helper()
	root := t.TempDir()
	return fixture{
		history: h,
		scope:   memory.Scope{Installation: 71, RepositoryID: 101, Repo: "studio/board"},
		cache:   filepath.Join(root, "maps"),
		notes:   filepath.Join(root, "memory"),
	}
}

func (f fixture) request(base, head string, rebuild bool) codemap.Request {
	return codemap.Request{
		Dir: f.dir, CacheDir: f.cache, Repo: f.scope.Repo,
		Installation: f.scope.Installation, RepositoryID: f.scope.RepositoryID,
		Base: base, Head: head, Rebuild: rebuild,
	}
}

func (f fixture) analyze(t testing.TB, base, head string, rebuild bool) codemap.Report {
	t.Helper()
	r, err := codemap.Analyze(t.Context(), f.request(base, head, rebuild))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f fixture) open(t testing.TB) *memory.Store {
	t.Helper()
	s, err := memory.Open(f.notes)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f fixture) validate(t testing.TB, trusted string) memory.Result {
	t.Helper()
	r, err := f.open(t).ValidateFor(t.Context(), f.scope, f.dir, trusted, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const (
	org     = "Use consistent unit names."
	stable  = "Go and Python use the same default width."
	changed = "The UI uses a scale of ten."
	removed = "The Python export module provides a column count."
	partial = "The Go panel inherits the gate width."
)

func (f fixture) addNotes(t testing.TB) {
	t.Helper()
	s := f.open(t)
	for _, note := range []memory.Input{
		{Text: org, Org: true},
		{Text: stable, Paths: []string{gate, limits}},
		{Text: changed, Paths: []string{scale}},
		{Text: removed, Paths: []string{"export.py"}},
		{Text: partial, Paths: []string{"panel/panel.go", gate}},
	} {
		if _, err := s.Add(f.scope, note); err != nil {
			t.Fatal(err)
		}
	}
}

func checkNotes(t testing.TB, r memory.Result, stale int, included ...string) {
	t.Helper()
	if r.Active != len(included) || r.Included != len(included) || r.Stale != stale || r.Pending+r.Expired != 0 {
		t.Fatalf("memory counts: active=%d included=%d stale=%d pending=%d expired=%d, want %d included and %d stale",
			r.Active, r.Included, r.Stale, r.Pending, r.Expired, len(included), stale)
	}
	for _, text := range []string{org, stable, changed, removed, partial} {
		want := slices.Contains(included, text)
		if strings.Contains(r.Context, text) != want {
			t.Fatalf("review context inclusion of %q should be %v", text, want)
		}
	}
}

var (
	changedFiles   = []string{gate, scale, limits}
	originalImpact = []string{
		"panel/panel.go", "report/report.go", "web/form.ts", "web/widget.ts", "export.py", "batch.py",
	}
	currentImpact = []string{
		"preview/page.go", "web/form.ts", "web/widget.ts", "web/status.ts", "batch.py",
	}
)

func checkPaths(t testing.TB, label string, count int, got, want []string) {
	t.Helper()
	g, w := slices.Clone(got), slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	if count != len(w) || !slices.Equal(g, w) {
		t.Fatalf("%s: got %d paths %v, want %d %v", label, count, g, len(w), w)
	}
}

func checkMap(t testing.TB, r codemap.Report, files, parsed int, delta, impact []string) {
	t.Helper()
	if r.Partial || r.Truncated || r.Skipped != 0 || r.Files != files || r.Parsed != parsed ||
		r.Reused != files-parsed || r.HeadParsed != len(delta) {
		t.Fatalf("map counts: got files=%d parsed=%d reused=%d head=%d skipped=%d partial=%v truncated=%v, want %d/%d/%d/%d/0/false/false",
			r.Files, r.Parsed, r.Reused, r.HeadParsed, r.Skipped, r.Partial, r.Truncated, files, parsed, files-parsed, len(delta))
	}
	for _, lang := range []string{"Go", "TypeScript", "Python"} {
		if r.Languages[lang] == 0 {
			t.Fatalf("missing %s in language totals %v", lang, r.Languages)
		}
	}
	checkPaths(t, "changed", r.Changed, r.ChangedPaths, delta)
	checkPaths(t, "affected callers", r.Impacted, r.ImpactedPaths, impact)
	ctx := r.Context(4096)
	for _, p := range slices.Concat(delta, impact) {
		if !strings.Contains(ctx, p) {
			t.Fatalf("missing evidence path %q in context: %s", p, ctx)
		}
	}
	if len(impact) > 0 {
		for _, edge := range [][2]string{{"web/form.ts", "web/widget.ts"}, {"web/widget.ts", "web/form.ts"}} {
			if !slices.ContainsFunc(r.Links, func(l codemap.Link) bool {
				return l.From == edge[0] && l.To == edge[1]
			}) {
				t.Fatalf("missing edge %v in TypeScript cycle: %+v", edge, r.Links)
			}
		}
	}
}

// Reuse can change the work needed, never the graph or its prompt evidence.
func equivalent(t testing.TB, got, cold codemap.Report) {
	t.Helper()
	got.Parsed, got.Reused = cold.Parsed, cold.Reused
	if !reflect.DeepEqual(got, cold) || got.Context(4096) != cold.Context(4096) {
		t.Fatalf("incremental report differs from rebuild\ngot: %+v\nwant: %+v", got, cold)
	}
}

func TestRevisionReplay(t *testing.T) {
	const unrelated = 4
	const originalFiles = 10 + 3*unrelated // includes go.mod
	const currentFiles = originalFiles + 1 // two additions, one deletion
	f := newFixture(t, newHistory(t, unrelated))
	f.addNotes(t)
	cold := f.analyze(t, f.old, f.oldPR, false)
	checkMap(t, cold, originalFiles, originalFiles, changedFiles, originalImpact)
	checkNotes(t, f.validate(t, f.old), 0, org, stable, changed, removed, partial)
	warm := f.analyze(t, f.old, f.oldPR, false)
	checkMap(t, warm, originalFiles, 0, changedFiles, originalImpact)
	equivalent(t, warm, cold)

	// The current PR restores oldScale in the working tree. The trusted
	// commit still says 15. Even a complete map rebuild must leave it stale.
	delta := f.analyze(t, f.current, f.pr, false)
	checkMap(t, delta, currentFiles, 5, changedFiles, currentImpact)
	checkNotes(t, f.validate(t, f.current), 3, org, stable)
	rebuilt := f.analyze(t, f.current, f.pr, true)
	checkMap(t, rebuilt, currentFiles, currentFiles, changedFiles, currentImpact)
	equivalent(t, delta, rebuilt)
	checkNotes(t, f.validate(t, f.current), 3, org, stable)

	// A sibling PR against the same base must not inherit the first PR's
	// overlay or attach unrelated definitions that happen to share names.
	control := f.analyze(t, f.current, f.control, false)
	checkMap(t, control, currentFiles, 0, []string{"other/g0/view.go", "other/t0.ts", "other/p0.py"}, nil)
	again := f.analyze(t, f.current, f.pr, false)
	checkMap(t, again, currentFiles, 0, changedFiles, currentImpact)
	equivalent(t, again, rebuilt)
	t.Run("concurrent-reviews", func(t *testing.T) {
		for name, want := range map[string]codemap.Report{"proposal": rebuilt, "control": control} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				equivalent(t, f.analyze(t, f.current, want.Head, true), want)
				checkNotes(t, f.validate(t, f.current), 3, org, stable)
			})
		}
	})

	// An old PR can remain open while its target branch advances. A direct
	// comparison with the new tip would blame it for reversing all three
	// skipped commits. Only its actual edits should reach the current graph.
	request := f.request(f.current, f.oldPR, false)
	request.MergeBase = f.old
	behind, err := codemap.Analyze(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	checkMap(t, behind, currentFiles, 0, changedFiles, currentImpact)
	checkNotes(t, f.validate(t, f.current), 3, org, stable)

	entries, err := f.open(t).List(f.scope)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Text {
		case org:
			continue
		case stable:
			if e.Status != memory.Active || e.BaseSHA != f.current {
				t.Fatalf("stable evidence was not verified at the current base: %+v", e)
			}
		default:
			if e.Status != memory.Stale || e.BaseSHA != f.old || e.CheckedSHA != f.current {
				t.Fatalf("lost provenance of stale evidence: %+v", e)
			}
		}
	}
}

func TestRepositoryIdentity(t *testing.T) {
	// Reuse one synthetic Git tree to isolate tenant identity from blob IDs.
	f := newFixture(t, newHistory(t, 1))
	f.addNotes(t)
	f.analyze(t, f.old, f.oldPR, false)
	checkNotes(t, f.validate(t, f.old), 0, org, stable, changed, removed, partial)
	for _, c := range []struct {
		name    string
		scope   memory.Scope
		parsed  int
		visible []string
	}{
		{"rename", memory.Scope{Installation: 71, RepositoryID: 101, Repo: "studio/renamed"}, 0, []string{org, stable, changed, removed, partial}},
		{"recreated", memory.Scope{Installation: 71, RepositoryID: 102, Repo: "studio/board"}, 13, []string{org}},
		{"reinstalled", memory.Scope{Installation: 72, RepositoryID: 101, Repo: "studio/board"}, 13, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			other := f
			other.scope = c.scope
			checkMap(t, other.analyze(t, f.old, f.oldPR, false), 13, c.parsed, changedFiles, originalImpact)
			checkNotes(t, other.validate(t, f.old), 0, c.visible...)
		})
	}
}
