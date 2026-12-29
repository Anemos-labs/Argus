package mapproof

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/codemap"
)

// Decode the alternative format independently. Credit a path once, even
// when several typed relationships refer to it. A test needs a test role.
func balancedEvidence(t testing.TB, r codemap.Report, limit int) evidence {
	t.Helper()
	s := r.BalancedPrompt(limit)
	if len(s) > limit || !utf8.ValidString(s) || !strings.HasSuffix(s, "\n") || !strings.Contains(s, "untrusted") {
		t.Fatalf("invalid alternative prompt at %d bytes", limit)
	}
	ids := []string{""}
	got := evidence{paths: map[string]bool{}, tests: map[string]bool{}, links: map[edge]bool{}}
	for line := range strings.Lines(s) {
		if strings.HasPrefix(line, "Code map ") || strings.HasPrefix(line, "Base ") {
			continue
		}
		var row []json.RawMessage
		if json.Unmarshal([]byte(line), &row) != nil || len(row) != 3 {
			t.Fatalf("invalid triple %q", line)
		}
		var id int
		var value string
		if json.Unmarshal(row[0], &id) != nil || json.Unmarshal(row[2], &value) != nil || id < 1 {
			t.Fatalf("invalid key or value %q", line)
		}
		var role string
		if json.Unmarshal(row[1], &role) == nil {
			if id != len(ids) || got.paths[value] {
				t.Fatalf("duplicate path or out-of-order declaration %q", line)
			}
			ids = append(ids, value)
			got.paths[value] = true
			changed := slices.Contains(r.ChangedPaths, value)
			caller := slices.Contains(r.ImpactedPaths, value)
			test := slices.Contains(r.TestPaths, value)
			if strings.HasPrefix(role, "changed") != changed || strings.HasPrefix(role, "caller") != caller ||
				strings.HasSuffix(role, "test") != test {
				t.Fatalf("wrong role for %q", line)
			}
			if test {
				got.tests[value] = true
			}
			continue
		}
		var to int
		if json.Unmarshal(row[1], &to) != nil || to < 1 || id >= len(ids) || to >= len(ids) {
			t.Fatalf("unknown endpoint %q", line)
		}
		link := codemap.Link{From: ids[id], To: ids[to], Kind: value}
		if !slices.Contains(r.Links, link) {
			t.Fatalf("undeclared link %+v", link)
		}
		got.links[edge{link.From, link.To}] = true
	}
	return got
}

type budgetScore struct {
	score
	changes, changedHits, source, sourceHits, size int
}

func (v *budgetScore) record(o oracle, view evidence, size int) {
	v.size += size
	for _, p := range o.changed {
		v.changes++
		if view.paths[p] {
			v.changedHits++
		}
	}
	for _, p := range o.callers {
		v.callers++
		if view.paths[p] {
			v.callerHits++
		}
	}
	for _, p := range o.tests {
		v.tests++
		if view.tests[p] {
			v.testHits++
		}
	}
	for e := range o.required {
		v.links++
		if view.links[e] {
			v.linkHits++
		}
		if e.to != "go.mod" && !strings.HasSuffix(e.to, "/Cargo.toml") {
			v.source++
			if view.links[e] {
				v.sourceHits++
			}
		}
	}
}

// Mirror the 1,028-file pressure case from TestWideFanout, keeping the
// original report and context scorecard independent of this experiment.
func hubHistory(t testing.TB) *history {
	h := &history{}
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
	h.main = h.add("main", nil, files)
	head := h.add("topic/high-use", h.main, edit(files, "active", "limit", 2, "TypeScript"))
	h.cases = []proposal{{"high-use", h.main, h.main, head}}
	h.build(t)
	return h
}

func TestMapBudget(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) {
		h := ledgerHistory(t, 0, false)
		comparePrompts(t, h, h.cases[1:2])
	})
	t.Run("monorepo", func(t *testing.T) {
		h := ledgerHistory(t, 6, true)
		comparePrompts(t, h, h.cases[:len(h.cases)-1])
	})
	t.Run("fanout", func(t *testing.T) {
		h := hubHistory(t)
		comparePrompts(t, h, h.cases)
	})
}

func comparePrompts(t *testing.T, h *history, cases []proposal) {
	caps := []int{512, 1024, 2048, 4096, maxContext}
	current, alternate := make([]budgetScore, len(caps)), make([]budgetScore, len(caps))
	cache := t.TempDir()
	for _, p := range cases {
		r := analyze(t, request(h, cache, p))
		o := expectations(p)
		relevant := o.related()
		for i, n := range caps {
			a, b := parseEvidence(t, r, n), balancedEvidence(t, r, n)
			for path := range b.paths {
				if !relevant[path] {
					t.Fatalf("%s: unrelated path %q", p.name, path)
				}
			}
			if n == maxContext {
				for _, path := range slices.Concat(r.ChangedPaths, r.ImpactedPaths, r.TestPaths) {
					if !b.paths[path] {
						t.Fatalf("%s: full budget omitted %q", p.name, path)
					}
				}
				for _, l := range r.Links {
					if !b.links[edge{l.From, l.To}] {
						t.Fatalf("%s: full budget omitted %+v", p.name, l)
					}
				}
			}
			current[i].record(o, a, len(r.Context(n)))
			alternate[i].record(o, b, len(r.BalancedPrompt(n)))
		}
	}
	for i, n := range caps {
		a, b := current[i], alternate[i]
		t.Logf("%5d B × %d: changed %d→%d/%d, callers %d→%d/%d, tests %d→%d/%d, required links %d→%d/%d, source links %d→%d/%d, bytes %d→%d",
			n, len(cases), a.changedHits, b.changedHits, b.changes, a.callerHits, b.callerHits, b.callers,
			a.testHits, b.testHits, b.tests, a.linkHits, b.linkHits, b.links, a.sourceHits, b.sourceHits, b.source, a.size, b.size)
		if b.callerHits < a.callerHits || b.testHits < a.testHits || b.sourceHits < a.sourceHits ||
			b.linkHits < a.linkHits || n >= 1024 && b.changedHits < a.changedHits {
			t.Errorf("evidence coverage regression at %d bytes", n)
		}
		if n == 2048 && (b.callerHits == a.callerHits || b.testHits == a.testHits) {
			t.Error("2 KiB alternative should recover additional callers and test suggestions")
		}
		if n == maxContext && b.size >= a.size {
			t.Error("expected a smaller full-budget prompt")
		}
	}
}

func BenchmarkMapBudget(b *testing.B) {
	ledger, hub := ledgerHistory(b, 0, false), hubHistory(b)
	for _, scenario := range []struct {
		name string
		h    *history
		pr   proposal
	}{{"ordinary", ledger, ledger.cases[1]}, {"fanout", hub, hub.cases[0]}} {
		r := analyze(b, request(scenario.h, b.TempDir(), scenario.pr))
		for _, limit := range []int{2048, maxContext} {
			for _, format := range []struct {
				name string
				text func(int) string
			}{{"Context", r.Context}, {"Balanced", r.BalancedPrompt}} {
				b.Run(fmt.Sprintf("%s/%dKiB/%s", scenario.name, limit/1024, format.name), func(b *testing.B) {
					var got string
					want := format.text(limit)
					b.ReportAllocs()
					for b.Loop() {
						got = format.text(limit)
					}
					if got != want {
						b.Fatal("serialization changed between iterations")
					}
					b.ReportMetric(float64(len(got)), "prompt-bytes/op")
				})
			}
		}
	}
}
