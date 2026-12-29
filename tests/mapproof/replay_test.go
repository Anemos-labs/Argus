package mapproof

import (
	"maps"
	"slices"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

func request(h *history, dir string, p proposal) codemap.Request {
	return codemap.Request{Dir: h.dir, CacheDir: dir, Installation: 508, RepositoryID: 1001, Repo: "studio/ledger",
		Base: p.base.oid, MergeBase: p.fork.oid, Head: p.head.oid}
}

func analyze(t testing.TB, req codemap.Request) codemap.Report {
	t.Helper()
	out, err := codemap.Analyze(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func replay(t *testing.T, h *history, cache, cold string, p proposal, prior tree) codemap.Report {
	t.Helper()
	req := request(h, cache, p)
	out := analyze(t, req)
	checkWork(t, p, prior, out)
	warm := analyze(t, req)
	checkWork(t, p, p.base.files, warm)
	req.CacheDir, req.Rebuild = cold, true
	fresh := analyze(t, req)
	checkWork(t, p, nil, fresh)
	equivalent(t, p.name, out, fresh)
	equivalent(t, p.name, warm, fresh)
	return out
}

func TestCrossLanguageReplay(t *testing.T) {
	h := ledgerHistory(t, 6, true)
	cache, cold := t.TempDir(), t.TempDir()
	score := newScores()
	var prior tree
	baselines := map[string]codemap.Report{}
	for _, p := range h.cases {
		out := replay(t, h, cache, cold, p, prior)
		prior = p.base.files
		if p.name != "return-to-release" {
			score.record(t, p.name, expectations(p), out, false)
		}
		switch p.name {
		case "behind-release", "switch-to-main", "other-region":
			baselines[p.name] = out
		case "return-to-release":
			equivalent(t, "replay after unrelated PRs", out, baselines["behind-release"])
		}
		t.Logf("%-18s files=%d parsed=%d reused=%d overlay=%d changed=%d callers=%d tests=%d",
			p.name, out.Files, out.Parsed, out.Reused, out.HeadParsed, out.Changed, out.Impacted, len(out.TestPaths))
	}
	score.log(t)
	// Cross-target writers can finish in either order. Compare each result
	// with its own isolated rebuild, regardless of who won the disk race.
	t.Run("overlapping-targets", func(t *testing.T) {
		for _, p := range h.cases {
			want, ok := baselines[p.name]
			if !ok {
				continue
			}
			t.Run(p.name, func(t *testing.T) {
				t.Parallel()
				got := analyze(t, request(h, cache, p))
				equivalent(t, p.name, got, want)
			})
		}
	})
}

// A broken release removes the six shared rules without updating their
// consumers. The deletion needs links from the old tree. The repair needs
// the opposite, including imports in consumers whose blobs did not change.
func TestRemoveAndRestore(t *testing.T) {
	files := baseline(3, 0)
	broken := maps.Clone(files)
	for _, lang := range languages {
		delete(broken, module{lang, "north"}.file("limit", false))
	}
	h := &history{}
	h.main = h.add("main", nil, files)
	cut := h.add("release/cut", h.main, broken)
	fix := h.add("topic/restore", cut, files)
	h.cases = []proposal{{"remove", h.main, h.main, cut}, {"restore", cut, cut, fix}}
	h.build(t)

	cache, cold := t.TempDir(), t.TempDir()
	score := newScores()
	var first codemap.Report
	var prior tree
	for i, p := range h.cases {
		out := replay(t, h, cache, cold, p, prior)
		prior = p.base.files
		score.record(t, p.name, expectations(p), out, false)
		if i == 0 {
			first = out
		} else if !slices.Equal(first.ImpactedPaths, out.ImpactedPaths) || !slices.Equal(first.TestPaths, out.TestPaths) {
			t.Fatal("removing and restoring the same files should find the same consumers and tests")
		}
		for _, path := range out.ChangedPaths {
			_, inBase := p.base.files[path]
			got, err := codemap.Lookup(t.Context(), request(h, cache, p), path)
			if err != nil || (got.Focus == path) != inBase {
				t.Fatalf("%s: baseline lookup for %s differs from target, focus %q, error %v", p.name, path, got.Focus, err)
			}
		}
		t.Logf("%s: changed %d, callers %d, suggested tests %d", p.name, out.Changed, out.Impacted, len(out.TestPaths))
	}
}
