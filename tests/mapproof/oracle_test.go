package mapproof

import (
	"cmp"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/codemap"
)

const (
	impactSample = 80
	testSample   = 24
	maxContext   = 12288
)

var budgets = []int{2048, 4096, maxContext}

type edge struct{ from, to string }
type oracle struct {
	paths                   tree
	changed, callers, tests []string
	links, required         map[edge]bool
}

// Enumerate paths from each candidate consumer *toward* the edited nodes,
// using the fixture's declared dependencies. This independently derives the
// three-hop truth without parsing source or using codemap's reverse graph.
func expectations(pr proposal) oracle {
	base := pr.base.files
	delta := changed(pr.fork.files, pr.head.files)
	next := maps.Clone(base)
	touched := map[string]bool{}
	for _, p := range delta {
		touched[p] = true
		if item, ok := pr.head.files[p]; ok {
			next[p] = item
		} else {
			delete(next, p)
		}
	}
	o := oracle{paths: maps.Clone(base), changed: delta, links: map[edge]bool{}, required: map[edge]bool{}}
	maps.Copy(o.paths, pr.head.files)
	for _, world := range []tree{base, next} {
		for p, source := range world {
			for _, d := range source.deps {
				if _, ok := world[d]; ok {
					o.links[edge{p, d}] = true
				}
			}
		}
	}
	const missing = 100
	var distance func(string, int) int
	distance = func(p string, left int) int {
		if touched[p] {
			return 0
		}
		if left == 0 {
			return missing
		}
		best := missing
		for _, world := range []tree{base, next} {
			for _, dep := range world[p].deps {
				if _, ok := world[dep]; ok {
					best = min(best, 1+distance(dep, left-1))
				}
			}
		}
		return best
	}
	steps := map[string]int{}
	for p := range next {
		steps[p] = distance(p, 3)
		if steps[p] > 0 && steps[p] <= 3 {
			o.callers = append(o.callers, p)
		}
	}
	slices.SortFunc(o.callers, func(a, b string) int {
		if steps[a] != steps[b] {
			return cmp.Compare(steps[a], steps[b])
		}
		return strings.Compare(a, b)
	})
	for _, p := range slices.Concat(delta, o.callers) {
		if next[p].test {
			o.tests = append(o.tests, p)
		}
	}
	// Every link on a shortest caller route is a required witness. A changed
	// file's own outgoing links are also useful, including a deleted import.
	for e := range o.links {
		if touched[e.from] || steps[e.from] <= 3 && steps[e.from] == steps[e.to]+1 {
			o.required[e] = true
		}
	}
	return o
}

// Identical bytes within a parser family are reusable after a move. This
// model uses actual fixture bodies, independent of Git's object identifiers.
func parses(from, to tree, paths []string) int {
	type blob struct{ lang, body string }
	known := map[blob]bool{}
	for _, s := range from {
		known[blob{s.lang, s.body}] = true
	}
	n := 0
	for _, p := range paths {
		if f, ok := to[p]; ok && !known[blob{f.lang, f.body}] {
			n++
		}
	}
	return n
}

func checkWork(t testing.TB, pr proposal, prior tree, out codemap.Report) {
	t.Helper()
	base := pr.base.files
	parsed := parses(prior, base, slices.Collect(maps.Keys(base)))
	head := parses(base, pr.head.files, changed(pr.fork.files, pr.head.files))
	if out.Base != pr.base.oid || out.Head != pr.head.oid || out.Files != len(base) ||
		out.Parsed != parsed || out.Reused != len(base)-parsed || out.HeadParsed != head ||
		out.Partial || out.Skipped != 0 {
		t.Fatalf("%s: got %d indexed, %d parsed, %d reused, %d overlay parses, partial=%v skipped=%d; want %d/%d/%d/%d",
			pr.name, out.Files, out.Parsed, out.Reused, out.HeadParsed, out.Partial, out.Skipped, len(base), parsed, len(base)-parsed, head)
	}
}

func equivalent(t testing.TB, label string, got, cold codemap.Report) {
	t.Helper()
	got.Parsed, got.Reused = cold.Parsed, cold.Reused
	if !reflect.DeepEqual(got, cold) {
		t.Fatalf("%s: warm and cold reports differ", label)
	}
	for _, limit := range budgets {
		if got.Context(limit) != cold.Context(limit) {
			t.Fatalf("%s: prompt differs at %d bytes", label, limit)
		}
	}
}

type evidence struct {
	paths, tests map[string]bool
	links        map[edge]bool
}

func parseEvidence(t testing.TB, out codemap.Report, budget int) evidence {
	t.Helper()
	text := out.Context(budget)
	if text == "" || len(text) > budget || !utf8.ValidString(text) || !strings.HasSuffix(text, "\n") {
		t.Fatalf("broken prompt boundary, length %d budget %d", len(text), budget)
	}
	got := evidence{paths: map[string]bool{}, tests: map[string]bool{}, links: map[edge]bool{}}
	for line := range strings.Lines(text) {
		tag, raw, _ := strings.Cut(line, " ")
		switch tag {
		case "changed", "caller", "candidate_test":
			var p string
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				t.Fatalf("incomplete %s record: %v", tag, err)
			}
			switch tag {
			case "changed":
				if !slices.Contains(out.ChangedPaths, p) {
					t.Fatalf("unexpected changed label %q", p)
				}
			case "caller":
				if !slices.Contains(out.ImpactedPaths, p) {
					t.Fatalf("unexpected caller label %q", p)
				}
			case "candidate_test":
				if !slices.Contains(out.TestPaths, p) {
					t.Fatalf("unexpected test label %q", p)
				}
				got.tests[p] = true
			}
			got.paths[p] = true
		case "edge":
			var link codemap.Link
			if err := json.Unmarshal([]byte(raw), &link); err != nil || !slices.Contains(out.Links, link) {
				t.Fatalf("invalid or extra edge in context: %v", err)
			}
			got.links[edge{link.From, link.To}] = true
			got.paths[link.From] = true
			got.paths[link.To] = true
		}
	}
	return got
}

type score struct {
	callers, callerHits, tests, testHits, links, linkHits int
}

type scores struct {
	byLanguage map[string]*score
	byBudget   map[int]*score
}

func newScores() *scores {
	s := &scores{byLanguage: map[string]*score{}, byBudget: map[int]*score{}}
	for _, lang := range languages {
		s.byLanguage[lang] = &score{}
	}
	for _, b := range budgets {
		s.byBudget[b] = &score{}
	}
	return s
}

// The reviewer may show supporting edges beyond three hops. A source is
// relevant only if reachable downstream from a change or if it can reach a
// change upstream. Mixing directions would admit unrelated siblings.
func (o oracle) related() map[string]bool {
	forward, backward := map[string]bool{}, map[string]bool{}
	for _, p := range o.changed {
		forward[p], backward[p] = true, true
	}
	for {
		before := len(forward) + len(backward)
		for e := range o.links {
			if forward[e.from] {
				forward[e.to] = true
			}
			if backward[e.to] {
				backward[e.from] = true
			}
		}
		if before == len(forward)+len(backward) {
			break
		}
	}
	maps.Copy(forward, backward)
	return forward
}

func (s *scores) record(t testing.TB, label string, o oracle, out codemap.Report, wide bool) {
	t.Helper()
	if out.Changed != len(o.changed) || !slices.Equal(out.ChangedPaths, o.changed) {
		t.Fatalf("%s: got changed %v, want %v", label, out.ChangedPaths, o.changed)
	}
	wantCallers := o.callers[:min(len(o.callers), impactSample)]
	wantTests := o.tests[:min(len(o.tests), testSample)]
	if out.Impacted != len(o.callers) || !slices.Equal(wantCallers, out.ImpactedPaths) {
		t.Fatalf("%s: got %d callers %v, want %d %v", label, out.Impacted, out.ImpactedPaths, len(o.callers), wantCallers)
	}
	if !slices.Equal(wantTests, out.TestPaths) {
		t.Fatalf("%s: got tests %v, want %v", label, out.TestPaths, wantTests)
	}
	if len(wantCallers) < len(o.callers) || len(wantTests) < len(o.tests) {
		if !out.Truncated {
			t.Fatalf("%s: omitted paths without truncation flag", label)
		}
	}
	relevant := o.related()
	for _, p := range out.Paths {
		if !relevant[p] {
			t.Fatalf("%s: unrelated path %s", label, p)
		}
	}
	actual := map[edge]bool{}
	for _, link := range out.Links {
		if !relevant[link.From] || !relevant[link.To] {
			t.Fatalf("%s: unrelated evidence %+v", label, link)
		}
		e := edge{link.From, link.To}
		if !o.links[e] {
			t.Fatalf("%s: link absent in both declared graphs %+v", label, e)
		}
		actual[e] = true
	}
	for e := range o.required {
		if !actual[e] && !wide {
			t.Fatalf("%s: missing shortest-path evidence %+v", label, e)
		}
		v := s.byLanguage[o.paths[e.from].lang]
		v.links++
		if actual[e] {
			v.linkHits++
		}
	}
	for i, p := range o.callers {
		v := s.byLanguage[o.paths[p].lang]
		v.callers++
		if i < len(wantCallers) {
			v.callerHits++
		}
	}
	for i, p := range o.tests {
		v := s.byLanguage[o.paths[p].lang]
		v.tests++
		if i < len(wantTests) {
			v.testHits++
		}
	}
	for _, b := range budgets {
		evidence := parseEvidence(t, out, b)
		// Preserve a few explicit test suggestions at every budget. At
		// 12 KiB, the ordinary cases should fit every sampled suggestion
		// and all required evidence. The wide hub deliberately cannot.
		minTests := min(4, len(wantTests))
		complete := b == maxContext && !wide
		if complete {
			minTests = len(wantTests)
		}
		if len(evidence.tests) < minTests {
			t.Fatalf("%s: only %d of %d expected test records at %d bytes", label, len(evidence.tests), minTests, b)
		}
		if b == maxContext {
			for _, p := range o.changed {
				if !evidence.paths[p] {
					t.Fatalf("%s: missing changed path %s at %d bytes", label, p, b)
				}
			}
		}
		v := s.byBudget[b]
		for _, p := range o.callers {
			v.callers++
			if evidence.paths[p] {
				v.callerHits++
			} else if complete {
				t.Fatalf("%s: missing caller path %s at %d bytes", label, p, b)
			}
		}
		for _, p := range o.tests {
			v.tests++
			if evidence.tests[p] {
				v.testHits++
			}
		}
		for l := range o.required {
			v.links++
			if evidence.links[l] {
				v.linkHits++
			} else if complete {
				t.Fatalf("%s: missing witness %+v at %d bytes", label, l, b)
			}
		}
	}
}

func (s *scores) log(t *testing.T) {
	for _, lang := range languages {
		v := s.byLanguage[lang]
		if v.callers+v.tests+v.links == 0 {
			continue
		}
		t.Logf("%-10s callers %d/%d, tests %d/%d, witness edges %d/%d", lang, v.callerHits, v.callers, v.testHits, v.tests, v.linkHits, v.links)
	}
	for _, b := range budgets {
		v := s.byBudget[b]
		t.Logf("%5d bytes: caller paths %d/%d, explicit test records %d/%d, witness edges %d/%d", b, v.callerHits, v.callers, v.testHits, v.tests, v.linkHits, v.links)
	}
}
