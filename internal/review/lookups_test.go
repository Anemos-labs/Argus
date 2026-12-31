package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
)

func TestLookupNeverVotesOrPublishesModelText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, plan           string
		matched, unavailable int
		failed               bool
	}{
		{"source only", `{"checked":[],"findings":[],"lookups":[{"path":"core/units.go","line":801},{"symbol":"MissingName"}]}`, 1, 0, false},
		{"partial request", `{"lookups":[{"path":"core/units.go","line":801},{"symbol":"MissingName","line":1}]}`, 1, 0, false},
		{"qualified call", `{"lookups":[{"symbol":"units.ConvertMeasure()"}]}`, 1, 0, false},
		{"four requests", `{"lookups":[{"symbol":"ConvertMeasure"},{"symbol":"units.ConvertMeasure()"},{"path":"core/units.go","line":801},{"symbol":"MissingName"}]}`, 1, 0, false},
		{"nothing needed", `{"lookups":[]}`, 0, 0, false},
		{"invalid vote", `{"checked":["docs/guide.md"],"findings":[],"lookups":[{"symbol":"MissingName"}]}`, 0, 1, false},
		{"malformed", `{"lookups":[],"extra":"MissingName"}`, 0, 1, false},
		{"cutoff", "", 0, 1, false},
		{"stopped before voting", "", 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "docs/guide.md"
			const content = "func ConvertMeasure() int { return 14 }"
			const call = "result := ConvertMeasure()"
			other := call + "\n" + strings.Repeat("// units\n", 799) + content + "\n"
			dir, base, head := replayHistory(t, replaySnapshot{path: "Earlier guidance.\n", "core/units.go": other}, replaySnapshot{path: "Updated instructions.\n", "core/units.go": other})
			d, err := changes.ReadReview(t.Context(), dir, base, head)
			if err != nil {
				t.Fatal(err)
			}
			passes, c := planPasses(d, batchPathBytes)
			out := Outcome{Base: base, Head: head}
			cfg := Config{Team: 128, Models: []string{"heimdallm/example/a"}, FileOnly: true, Work: t.TempDir(), Depth: "deep", Budget: 4, Timeout: time.Minute}
			var phases []string
			rn := Runner{Cfg: cfg.forReview(&out), Stage: func(stage string) { phases = append(phases, stage) }}
			rn.Cfg.live.scope(d, passes)
			launch := func(_ context.Context, h harness.Config, _, _, src, _, _ string, goals []string) ([]string, harness.Stats, error) {
				stats := harness.Stats{Workers: len(goals), InputTokens: 30, OutputTokens: 12, CostUSD: .125, ProviderTurns: len(goals)}
				if h.Team != len(goals) || h.Slots > 8 || !h.EvidenceOnly || src == dir {
					t.Error("workspace or slot limit changed")
				}
				if len(phases) == 1 {
					if h.Budget != .4 || len(goals) != 1 || !strings.HasPrefix(goals[0], searchInstructions) || strings.Contains(goals[0], content) {
						t.Error("unexpected initial search")
					}
					if tc.failed {
						return nil, stats, errors.New("failed")
					}
					if tc.name == "cutoff" {
						stats.Cutoffs, stats.Error, stats.Workers = 1, true, 0
						return nil, stats, harness.ErrBatchCutoff
					}
					return []string{tc.plan}, stats, nil
				}
				answers := make([]string, len(goals))
				for i, goal := range goals {
					if strings.Contains(goal, content) != (tc.matched > 0) || strings.Contains(goal, "MissingName") || !strings.Contains(goal, d.Context) || len(goal) > maxEvidencePrompt {
						t.Error("review did not receive only approved evidence")
					}
					if tc.name == "four requests" && (strings.Count(goal, call) != 1 || strings.Count(goal, content) != 1) {
						t.Error("did not share one definition and one caller")
					}
					answers[i] = `{"checked":["docs/guide.md"],"findings":[],"cases":[{"input":"ExampleRequest","expected":"14","actual":"14","result":"pass","path":"docs/guide.md","line":1,"support":{"path":"core/units.go","line":801}}]}`
				}
				return answers, stats, nil
			}
			result, err := rn.parallelPasses(t.Context(), dir, base, &out, passes, c, &Report{Base: base, Commit: head, Phase: "done"}, map[string]int{path: 1}, false, func(string) {}, launch)
			s := out.Sources
			if s == nil || s.SearchPlans != 1 || s.Matched != tc.matched || s.SearchUnavailable != tc.unavailable {
				t.Fatalf("lost search diagnostics %+v", s)
			}
			wantFiles := ContextFiles{Edited: 1, Source: tc.matched, LookupOnly: tc.matched}
			if s.Files == nil || *s.Files != wantFiles {
				t.Fatalf("two ranges in one file still count once: got %+v, want %+v", s.Files, wantFiles)
			}
			if s.Matched+s.IncludedLookups+s.RepeatedLookups+s.UnavailableLookups+s.LimitedLookups != s.Lookups ||
				tc.name == "four requests" && (s.IncludedLookups != 1 || s.RepeatedLookups != 1 || s.UnavailableLookups != 1 || s.Source != 2) {
				t.Fatalf("lookup counts did not match source records %+v", s)
			}
			expected := map[string]string{"invalid vote": "review", "malformed": "shape", "stopped before voting": "provider", "cutoff": "cutoff"}[tc.name]
			if s.SearchIssue != expected {
				t.Fatal("unexpected search failure category")
			}
			if (tc.name == "partial request") != (s.SkippedLookups == 1) {
				t.Fatal("invalid lookup count")
			}
			if tc.failed {
				if err == nil || out.CostUSD != .125 || out.Workers != 0 || len(phases) != 1 || out.Coverage.Verified != 0 {
					t.Error("dispatched after incomplete billing")
				}
				return
			}
			if err != nil || !complete(result) || !slices.Equal(phases, []string{"search", "review", "review", "synthesis"}) || out.Coverage.Verified != 1 {
				t.Fatal("review did not complete", err, phases)
			}
			if out.CostUSD != .5 || out.InputTokens != 120 || out.OutputTokens != 48 || out.ProviderTurns != 10 ||
				out.Workers != 8 || len(out.Teams) != 1 || out.Teams[0].Requested != 8 || out.Teams[0].Responded != 8 || out.Teams[0].Usable != 8 || out.Teams[0].CostUSD != .5 {
				t.Error("query confused with reviewer or excluded from usage")
			}
			js, err := json.Marshal(out)
			if tc.matched > 0 {
				if s.Citations == nil || *s.Citations != (ContextCitations{Edits: 1, Source: 1}) {
					t.Fatalf("missing lookup citation or counted a duplicate %+v", s.Citations)
				}
			} else if s.Citations != nil {
				t.Error("counted evidence never supplied in this pass")
			}
			if err != nil || strings.Contains(string(js), "ExampleRequest") || strings.Contains(string(js), "MissingName") || strings.Contains(string(js), content) || strings.Contains(string(js), "core/units.go") {
				t.Error("transient text or query in outcome")
			}
		})
	}
}

func TestLookupForm(t *testing.T) {
	t.Parallel()
	const accepted = `{"lookups":[{"symbol":"q.Snapshot()"},{"symbol":"cart::Rate"},{"path":"src/price.go","line":7}]}`
	want := []briefing.Lookup{{Symbol: "Snapshot"}, {Symbol: "Rate"}, {Path: "src/price.go", Line: 7}}
	for _, s := range []string{accepted, "```json\n" + accepted + "\n```", "  ```\r\n" + accepted + "\r\n```  "} {
		got, skipped, issue := parseSearch(s)
		if issue != "" || skipped != 0 || !slices.Equal(got, want) {
			t.Fatal("whole structured request rejected")
		}
	}
	for _, bad := range []string{`{"symbol":"Name","reason":"untrusted"}`, `{"symbol":"q..Snapshot"}`,
		`{"symbol":"f(x)"}`, `{"path":"../guide.md","line":1}`, `{"symbol":"folder/Rates"}`, `{"symbol":"7cart.Rate"}`,
		`{"symbol":"Rate","path":"p.go"}`, `{"path":"p.go","line":"1"}`, `{"symbol":"a.b"}`, `null`, `"value"`} {
		good, skipped, issue := parseSearch(`{"lookups":[` + bad + `,{"symbol":"Price"}]}`)
		if issue != "" || skipped != 1 || !slices.Equal(good, []briefing.Lookup{{Symbol: "Price"}}) {
			t.Fatal("one invalid location invalidated another or entered the result")
		}
		if _, n, issue := parseSearch(`{"lookups":[` + bad + `]}`); issue != "locations" || n != 1 {
			t.Fatal("wholly invalid request counted as usable")
		}
	}
	for _, bad := range []string{accepted + accepted, "prefix " + accepted, "```js\n" + accepted + "\n```",
		`{"lookups":null}`, `{"lookups":[],"findings":[{}]}`, `{"lookups":[{},{},{},{},{}]}`, strings.Repeat(" ", 4096) + accepted} {
		if got, _, issue := parseSearch(bad); issue == "" || len(got) != 0 {
			t.Fatal("accepted an invalid envelope")
		}
	}
}

func TestLookupFallbackKeepsWholeRecords(t *testing.T) {
	t.Parallel()
	const row = "{\"text\":\"tea\\ncoffee\"}\n"
	s := briefing.Selection{Context: row + row, Spans: []briefing.Span{{Path: "a.go", Kind: "source"}, {Path: "b.go", Kind: "test"}}}
	first, next := splitSelection(s, len(row)+1, maxPanelRecords)
	first.Spans = append(first.Spans, briefing.Span{Path: "earlier.go", Kind: "earlier"})
	if next.Context != row || len(next.Spans) != 1 || next.Spans[0].Path != "b.go" || first.Context != row {
		t.Fatal("lost fallback or changed its revision")
	}
	for _, tc := range []struct{ count, room, added int }{
		{maxPanelRecords, 512, 0}, {maxPanelRecords - 1, 512, 1}, {0, len(row) - 1, 0}, {0, len(row), 1}, {0, 512, 2},
	} {
		r := reviewContext{}
		job := batchPass{evidence: strings.Repeat(" ", maxEvidenceSource-len(extraHeader)-tc.room),
			search: searchRoom{prior: make([]briefing.Span, tc.count), budget: 1024, spare: s, recurring: []string{"b.go"}}}
		r.supplement(&job, briefing.Selection{}, 0)
		if r.counts.Together != max(0, tc.added-1) {
			t.Fatal("only count the recurring test if its excerpt fit")
		}
		if len(job.evidence) > maxEvidenceSource || strings.Count(job.evidence, row) != tc.added ||
			r.counts.Source+r.counts.Tests != tc.added || r.counts.Clipped != (tc.added < 2) {
			t.Fatal("invalid filler accounting", tc)
		}
	}
}

func TestLookupFallbackUsesReservedSpace(t *testing.T) {
	t.Parallel()
	before := replaySnapshot{"price.go": "func CalculatePrice() int { return 4 }\n"}
	after := replaySnapshot{"price.go": "func CalculatePrice() int { return 5 }\n"}
	for i := range 18 {
		path := fmt.Sprintf("callers/cart%d.go", i)
		body := strings.Repeat("// item in the basket\n", 100) + fmt.Sprintf("var cart%d = CalculatePrice()\n", i) + strings.Repeat("// item in the basket\n", 100)
		before[path], after[path] = body, body
	}
	dir, base, head := replayHistory(t, before, after)
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, _ := planPasses(diff, batchPathBytes)
	if len(passes) != 1 {
		t.Fatal("expected one pass")
	}
	for _, answer := range []string{"", `{"lookups":[]}`, `{"lookups":[{"symbol":"UnknownRate"}]}`, "invalid"} {
		out := &Outcome{Base: base, Head: head}
		cfg := Config{Team: 128, Models: []string{"heimdallm/example/a"}, FileOnly: true, Depth: "standard", Budget: 4}
		rn := Runner{Cfg: cfg.forReview(out)}
		rn.Cfg.live.scope(diff, passes)
		work := []batchPass{{diff: passes[0]}}
		job := &work[0]
		job.evidence, err = rn.Cfg.prepareEvidence(t.Context(), dir, base, head, job.diff, out, &job.search)
		if err != nil || len(job.search.spare.Spans) == 0 || job.search.spare.Context == "" {
			t.Fatal("missing automatic selection", err)
		}
		initial := job.evidence
		if answer == "" {
			rn.Cfg.Budget = 0.000001
		}
		launch := func(_ context.Context, h harness.Config, _, _, _, _, _ string, tasks []string) ([]string, harness.Stats, error) {
			if answer == "" || len(tasks) != 1 || !strings.HasSuffix(tasks[0], searchResponse) || strings.Contains(tasks[0], job.search.spare.Context) {
				return nil, harness.Stats{}, errors.New("unexpected search dispatch")
			}
			return []string{answer}, harness.Stats{Workers: 1, CostUSD: .01}, nil
		}
		if err := rn.prepareLookups(t.Context(), workerInput{}, work, 9, out, func(string) {}, launch); err != nil {
			t.Fatal(err)
		}
		available := maxEvidenceSource - len(initial) - len(extraHeader) - len(job.search.spare.Context)
		fallback := job.search.spare.Numbered(available)
		if !strings.Contains(initial, "101|var cart") || len(initial)+len(fallback) <= briefing.MaxBytes {
			t.Fatal("missing numbered caller or larger selection")
		}
		if job.evidence != initial+extraHeader+fallback || len(job.evidence) > maxEvidenceSource ||
			out.Sources.Source+out.Sources.Changed != len(job.search.prior)+len(job.search.spare.Spans) ||
			(answer == "") != (out.Sources.SearchPlans == 0) || (answer == "invalid") != (out.Sources.SearchUnavailable == 1 && out.Sources.SearchIssue == "format") {
			t.Fatal("lost or double-counted automatic fallback")
		}
	}
}

func TestSharedLookupFanoutAndPolicy(t *testing.T) {
	t.Parallel()
	files := replaySnapshot{}
	for i := range 6 {
		files[fmt.Sprintf("ref%d.go", i)] = fmt.Sprintf("value = %d\n", i)
	}
	dir, _, head := replayHistory(t, files, files)
	lib, err := briefing.OpenLibrary(t.Context(), dir, head, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	models := []string{"heimdallm/example/a", "heimdallm/example/b"}
	cfg := Config{Team: 8, Models: models, FileOnly: true, Restricted: true, Depth: "deep", Budget: 5}
	for _, stop := range []bool{false, true} {
		out := &Outcome{Head: head}
		rn := Runner{Cfg: cfg.forReview(out)}
		rn.Cfg.live.library = lib
		checks := 0
		rn.PolicyCurrent = func() bool { checks++; return !stop || checks == 1 }
		work := make([]batchPass, 6)
		for i := range work {
			work[i].search.budget = 1024
			work[i].evidence = fmt.Sprintf("assignment %d", i)
			work[i].search.suggestions = []briefing.Suggestion{{Kind: "source", Path: fmt.Sprintf("ref%d.go", i), Line: 1}}
		}
		work[2].diff.OmitExcerpts = true
		run := func(_ context.Context, h harness.Config, _, _, _, _, model string, tasks []string) ([]string, harness.Stats, error) {
			var ids []int
			if model == models[0] {
				ids = []int{0, 3, 5}
			} else {
				ids = []int{1, 4}
			}
			responses := make([]string, len(tasks))
			if len(tasks) != len(ids) || h.Team != len(ids) || h.Budget != .25 {
				t.Error("unbalanced lookup dispatch")
				return nil, harness.Stats{}, errors.New("test failed")
			}
			for i, id := range ids {
				if !strings.Contains(tasks[i], fmt.Sprintf("assignment %d", id)) ||
					strings.Count(tasks[i], `"path":"ref`) != 1 ||
					!strings.Contains(tasks[i], fmt.Sprintf("ref%d.go", id)) {
					t.Error("unexpected assignment")
				}
				responses[i] = fmt.Sprintf(`{"lookups":[{"path":"ref%d.go","line":1}]}`, id)
			}
			return responses, harness.Stats{Workers: len(tasks), CostUSD: .125}, nil
		}
		err := rn.prepareLookups(t.Context(), workerInput{}, work, 45, out, func(string) {}, run)
		if stop != (err != nil) || checks != 2 || out.CostUSD != .25 || out.Workers != 0 || len(out.Teams) != 2 || out.Sources == nil ||
			out.Sources.SearchPlans != 5 || out.Sources.Matched != 5 ||
			out.Sources.SuggestedLocations != 5 || out.Sources.ChosenLocations != 5 || out.Sources.IncludedLocations != 5 {
			t.Fatalf("bad policy or cost accounting %v", err)
		}
		for i, w := range work {
			if strings.Contains(w.evidence, fmt.Sprintf("value = %d", i)) != (i != 2) || strings.Count(w.evidence, "value = ") > 1 {
				t.Error("crossed pass boundary")
			}
		}
	}
}

func TestLocationGuideOnlyCountsCompleteRequestsThatFit(t *testing.T) {
	t.Parallel()
	const start = "cart/é&\"x/"
	job := batchPass{}
	for i := range briefing.MaxSuggestions {
		job.search.suggestions = append(job.search.suggestions, briefing.Suggestion{
			Kind: "test", Path: fmt.Sprintf("%s%shandler%d_test.go", start, strings.Repeat("dir/", 30), i), Line: i + 1,
		})
	}
	job.search.suggestions = append(job.search.suggestions[:len(job.search.suggestions)-1],
		briefing.Suggestion{Kind: "caller", Path: "b.go", Line: 2})
	for _, limit := range []int{0, 64, 260, 1024, 1536, 4096} {
		job.search.budget = limit
		guide, choices := job.locationGuide()
		if len(guide) > min(limit, 1536) || (len(choices) == 0) != (guide == "") {
			t.Fatal("exceeded allowance or included an empty list", limit)
		}
		if limit < 100 {
			continue
		}
		rows := strings.Split(strings.TrimSpace(guide), "\n")[1:]
		if len(choices) == 0 || len(choices) >= briefing.MaxSuggestions || len(rows) != len(choices) {
			t.Fatal("counted locations outside the prompt", limit)
		}
		if limit == 260 && choices[0].Path != "b.go" {
			t.Fatal("a long path hid the later short choice")
		}
		for i, row := range rows {
			_, request, _ := strings.Cut(row, " ")
			parsed, skipped, issue := parseSearch(`{"lookups":[` + request + `]}`)
			if len(parsed) != 1 || skipped != 0 || issue != "" || parsed[0] != choices[i] {
				t.Fatal("offered an unusable request", limit, i)
			}
		}
	}
	job.evidence = strings.Repeat("x", maxEvidenceSource-len(extraHeader)-1)
	if guide, choices := job.locationGuide(); guide != "" || len(choices) > 0 {
		t.Fatal("ignored remaining prompt space")
	}
}

func TestSharedSearchOffersCoordinatesWithoutLeakingSource(t *testing.T) {
	t.Parallel()
	before := replaySnapshot{"price.go": "func CalculatePrice() int { return 4 }\n"}
	after := replaySnapshot{"price.go": "func CalculatePrice() int { return 5 }\n"}
	m := &codemap.Report{}
	for i := range 48 {
		name := fmt.Sprintf("cart/handler%02d.go", i)
		if i%2 == 1 {
			name = fmt.Sprintf("cart/handler%02d_test.go", i)
		}
		body := strings.Repeat("// other lines above the call\n", 85) + fmt.Sprintf("var consumer%02d = CalculatePrice()\n", i) + strings.Repeat("// other lines below the call\n", 85)
		before[name], after[name] = body, body
		m.Links = append(m.Links, codemap.Link{From: name, To: "price.go", Kind: "uses"})
	}
	dir, base, head := replayHistory(t, before, after)
	m.Head, m.Base = head, base
	diff, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, _ := planPasses(diff, batchPathBytes)
	for _, restricted := range []bool{true, false} {
		out := &Outcome{Head: head, Base: base, Map: m, Restricted: restricted}
		cfg := Config{Team: 8, Models: []string{"heimdallm/example/a"}, FileOnly: true, Restricted: restricted, Depth: "deep", Budget: 4}
		rn := Runner{Cfg: cfg.forReview(out)}
		rn.Cfg.live.scope(diff, passes)
		work := []batchPass{{diff: passes[0]}}
		job := &work[0]
		job.evidence, err = rn.Cfg.prepareEvidence(t.Context(), dir, base, head, job.diff, out, &job.search)
		if err != nil {
			t.Fatal(err)
		}
		initial := job.evidence
		guide, choices := job.locationGuide()
		if len(choices) != briefing.MaxSuggestions || len(guide) > 1536 || strings.Contains(guide, "CalculatePrice") {
			t.Fatal("missing exact choices or excess source", len(choices))
		}
		pick := choices[len(choices)-1]
		body := strings.TrimSpace(strings.Split(after[pick.Path], "\n")[85])
		if pick.Line != 86 || strings.Contains(initial, body) {
			t.Fatal("expected an unseen caller")
		}
		launch := func(_ context.Context, h harness.Config, _, _, _, _, _ string, tasks []string) ([]string, harness.Stats, error) {
			if len(tasks) != 1 || !strings.Contains(tasks[0], guide) || strings.Contains(tasks[0], body) || !h.EvidenceOnly || len(tasks[0]) > maxEvidencePrompt {
				return nil, harness.Stats{}, errors.New("search got source instead of locations")
			}
			match, _ := json.Marshal(pick)
			if !strings.Contains(guide, string(match)) {
				return nil, harness.Stats{}, errors.New("unusable location")
			}
			return []string{fmt.Sprintf(`{"lookups":[%s,%s]}`, match, match)}, harness.Stats{Workers: 1, CostUSD: .01}, nil
		}
		if err := rn.prepareLookups(t.Context(), workerInput{}, work, 9, out, func(string) {}, launch); err != nil {
			t.Fatal(err)
		}
		stats := out.Sources
		if !strings.HasPrefix(job.evidence, initial+extraHeader) || strings.Count(job.evidence, body) != 1 || strings.Contains(job.evidence, guide) ||
			len(job.evidence) > maxEvidenceSource+deepHeadBytes || stats.SearchPlans != 1 || stats.SuggestedLocations != len(choices) ||
			stats.ChosenLocations != 1 || stats.IncludedLocations != 1 || stats.RepeatedLookups != 1 || stats.Matched != 1 {
			t.Fatalf("wrong selection %+v", stats)
		}
		if raw, err := json.Marshal(stats); err != nil || strings.Contains(string(raw), "handler") || strings.Contains(string(raw), "consumer") {
			t.Fatal("stored a search or code excerpt")
		}
	}
}

func TestPartialLookupsUseRemainingSpaceForIndependentEvidence(t *testing.T) {
	t.Parallel()
	const found = "{\"text\":\"existing\"}\n"
	const overlap = "{\"text\":\"repeated\"}\n"
	const extra = "{\"text\":\"additional test\"}\n"
	const other = "{\"text\":\"caller\"}\n"
	spare := briefing.Selection{
		Context: overlap + extra + other,
		Spans: []briefing.Span{
			{Path: "price.go", Start: 15, End: 24, Kind: "source"},
			{Path: "price_test.go", Start: 1, End: 10, Kind: "test"},
			{Path: "checkout.go", Start: 10, End: 22, Kind: "source"},
		},
	}
	for _, tc := range []struct {
		missing, room, records int
		want                   string
	}{
		{0, 1024, 4, found}, {1, 1024, 4, found + extra}, {2, 1024, 4, found + extra + other},
		{2, 1024, 1, found}, {2, 1024, 2, found + extra}, {2, len(found + extra), 3, found + extra},
		{2, len(found+extra) - 1, 3, found + other},
	} {
		pack := briefing.Selection{Context: found, Spans: []briefing.Span{{Path: "price.go", Start: 10, End: 15, Kind: "source"}}}
		fillMissing(&pack, spare, tc.missing, tc.room, tc.records)
		if pack.Context != tc.want || len(pack.Spans) != strings.Count(tc.want, "\n") || !pack.Limited {
			t.Fatalf("unexpected partial selection %v for %#v", pack, tc)
		}
	}
}
