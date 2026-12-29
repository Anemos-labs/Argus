package mapproof

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

// A hub deliberately exceeds every display cap. In particular, all tests
// sort after enough source consumers to disappear from the caller sample.
func TestWideFanout(t *testing.T) {
	files := tree{}
	for _, group := range []string{"active", "archive", "sandbox", "standby"} {
		p := plan{"limit": rule(1)}
		for i := range 192 {
			p[fmt.Sprintf("screen%03d", i)] = rule(i+1, "limit")
		}
		for i := range 64 {
			p[fmt.Sprintf("zone%03d", i)] = check("limit")
		}
		maps.Copy(files, module{"TypeScript", group}.render(p))
	}
	h := &history{}
	h.main = h.add("main", nil, files)
	head := h.add("topic/high-use", h.main, edit(files, "active", "limit", 2, "TypeScript"))
	pr := proposal{"high-use", h.main, h.main, head}
	h.cases = []proposal{pr}
	h.build(t)
	req := request(h, t.TempDir(), pr)
	cold := analyze(t, req)
	checkWork(t, pr, nil, cold)
	warm := analyze(t, req)
	checkWork(t, pr, h.main.files, warm)
	equivalent(t, pr.name, warm, cold)
	o := expectations(pr)
	score := newScores()
	score.record(t, pr.name, o, warm, true)
	if warm.Impacted != 256 || len(warm.Links) != 160 || !warm.Truncated || len(o.tests) != 64 {
		t.Fatalf("unexpected count or truncation: %d consumers, %d links, %d expected tests", warm.Impacted, len(warm.Links), len(o.tests))
	}
	for _, p := range warm.TestPaths {
		if slices.Contains(warm.ImpactedPaths, p) {
			t.Fatalf("test should lie outside the path sample: %s", p)
		}
	}
	for i, link := range warm.Links {
		if link.From != o.callers[i] || link.To != o.changed[0] || link.Kind != "imports" {
			t.Fatalf("unordered or irrelevant hub link %d: %+v", i, link)
		}
	}
	focus, err := codemap.Lookup(t.Context(), req, o.changed[0])
	if err != nil || focus.Focus != o.changed[0] || len(focus.Incoming) != 64 || len(focus.Outgoing) != 0 || !focus.Truncated || focus.Partial {
		t.Fatalf("unexpected search result %+v, %v", focus, err)
	}
	for i, link := range focus.Incoming {
		if link != warm.Links[i] {
			t.Fatalf("lookup diverged on incoming edge %d", i)
		}
	}
	score.log(t)
}

func TestInstallationBoundaries(t *testing.T) {
	h := ledgerHistory(t, 0, false)
	cache := t.TempDir()
	old, tip := h.cases[0], h.cases[1]
	alpha := request(h, cache, old)
	beta := request(h, cache, tip)
	beta.Installation++
	beta.Repo = "other/ledger"
	reusedName := alpha
	reusedName.RepositoryID++
	checkWork(t, old, nil, analyze(t, alpha))
	oldPath := "go/north/rate/value.go"
	newPath := "go/north/charge/value.go"
	missing := func(req codemap.Request) {
		t.Helper()
		if _, err := codemap.Lookup(t.Context(), req, oldPath); !errors.Is(err, codemap.ErrNoMap) {
			t.Fatalf("unavailable snapshot returned %v", err)
		}
	}
	sameCommit := beta
	sameCommit.Base = alpha.Base
	missing(sameCommit)
	missing(reusedName)
	checkWork(t, tip, nil, analyze(t, beta))
	checkWork(t, old, nil, analyze(t, reusedName))
	renamed := alpha
	renamed.Repo = "studio/renamed"
	checkWork(t, old, old.base.files, analyze(t, renamed))
	for _, tc := range []struct {
		req              codemap.Request
		existing, absent string
	}{{alpha, oldPath, newPath}, {renamed, oldPath, newPath}, {beta, newPath, oldPath}, {reusedName, oldPath, newPath}} {
		yes, err := codemap.Lookup(t.Context(), tc.req, tc.existing)
		if err != nil || yes.Total != 1 || yes.Focus != tc.existing || len(yes.Incoming) == 0 {
			t.Fatalf("unexpected current map for %q: %+v, %v", tc.req.Repo, yes, err)
		}
		no, err := codemap.Lookup(t.Context(), tc.req, tc.absent)
		if err != nil || no.Total != 0 {
			t.Fatalf("unexpected old or future path %q: %+v, %v", tc.absent, no, err)
		}
		for _, edge := range yes.Incoming {
			if !strings.HasPrefix(edge.From, "go/north/") {
				t.Fatalf("unexpected caller from a different region %s", edge.From)
			}
		}
	}
	// Publishing a new baseline within one scope must not affect its peers.
	forward := request(h, cache, tip)
	got := analyze(t, forward)
	checkWork(t, tip, old.base.files, got)
	missing(alpha)
	remaining := analyze(t, reusedName)
	checkWork(t, old, old.base.files, remaining)
	checkWork(t, tip, tip.base.files, analyze(t, beta))
}
