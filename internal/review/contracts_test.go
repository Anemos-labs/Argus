package review

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func TestSuggestOneCheckForAVerifiedEdit(t *testing.T) {
	t.Parallel()
	const name = "app/calculate.ts"
	dir, base, head, tip := replayHistoryWithTarget(t,
		replaySnapshot{name: "export function bill(units:number) {return units}"},
		replaySnapshot{name: "// New input\nexport function bill(units:number,rate:number) {return units*rate}"},
		replaySnapshot{name: "export function bill(units:number) {return units}\n// newer target"})
	out := Outcome{Base: tip, Head: head, Restricted: true, Status: "completed", Coverage: &ReviewCoverage{Paths: 1, Verified: 1}}
	cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}, Depth: "deep"}.forReview(&out)
	d, index, err := cfg.readEdits(t.Context(), dir, base, head, nil)
	if err != nil {
		t.Fatal(err)
	}
	passes, _ := planPasses(d, batchPathBytes)
	if len(passes) != 1 {
		t.Fatal("expected one assignment")
	}
	if len(index.admitted(tip, head, passes))+len(index.admitted(base, tip, passes)) != 0 {
		t.Error("mixed revisions")
	}
	r := cfg.live
	r.scope(d, passes)
	r.contracts = index.admitted(base, head, passes)
	packet, err := cfg.prepareEvidence(t.Context(), dir, base, head, passes[0], &out, nil)
	if err != nil {
		t.Fatal(err)
	}
	job := batchPass{evidence: packet, diff: passes[0]}
	prompt := cfg.readerPrompt(job, 0, "")
	if !strings.Contains(prompt, `{"path":"app/calculate.ts","line":2}`) || !strings.Contains(prompt, "1 to 2") ||
		!strings.Contains(prompt, "real consumer") || len(prompt) > cfg.promptLimit() {
		t.Fatal("missing verified question")
	}
	control := cfg
	control.replayDiffOnly = true
	if strings.Contains(control.readerPrompt(job, 0, ""), "1 to 2") {
		t.Error("hint reached diff control")
	}
	report := &Report{Phase: "done", Commit: head, Base: base, Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1},
		Changes: []Change{{File: name, Lines: [][2]int{{1, 2}}}}}
	ready := map[string]int{name: 0}
	r.prepareTestFocus(report, &out, ready)
	want := SuggestedCheck{Base: tip, Head: head, Kind: codemap.TSParameters, Before: 1, After: 2}
	if out.SuggestedCheck == nil || *out.SuggestedCheck != want || report.brief.check != nil {
		t.Fatal("incorrect saved suggestion")
	}
	data, _ := json.Marshal(out.SuggestedCheck)
	if strings.Contains(string(data), "bill") || strings.Contains(string(data), "calculate") {
		t.Fatal("saved source information")
	}
	plan, err := GitHubThreadPlan("org/shop", 2, out)
	if err != nil {
		t.Fatal(err)
	}
	bodies := []string{plan.Body}
	for _, mode := range []string{"summary", "findings"} {
		body, n, _, err := GitHubReportBody("org/shop", 2, out, mode)
		if err != nil || n != 0 {
			t.Fatal(err)
		}
		bodies = append(bodies, body)
	}
	for _, body := range bodies {
		if strings.Count(body, "> [!TIP]") != 1 || !strings.Contains(body, "1 → 2") ||
			strings.Contains(body, name) || strings.Contains(body, "bill") || strings.Contains(body, "rate") || strings.Contains(body, base) {
			t.Error("wrong public suggestion", body)
		}
	}
	ordinary := out
	ordinary.Restricted = false
	r.prepareTestFocus(report, &ordinary, ready)
	r.prepareBrief(report, &ordinary)
	body := Walkthrough("org/shop", 2, report, "")
	if !strings.Contains(body, head+"/"+name+"#L2") || !strings.Contains(body, "1 → 2") || strings.Contains(body, "bill") {
		t.Error("missing private permalink", body)
	}
	for _, ledger := range []map[string]int{nil, {name: 1}} {
		r.prepareTestFocus(report, &out, ledger)
		if out.SuggestedCheck != nil || report.brief.check != nil {
			t.Error("unfinished edit")
		}
	}
	report.Changes[0].Lines = [][2]int{{1, 1}}
	r.prepareTestFocus(report, &out, ready)
	if out.SuggestedCheck != nil {
		t.Error("wrong line")
	}
	r.excluded[name] = true
	if r.checkPrompt(passes[0]) != "" {
		t.Error("hidden file")
	}
	for _, alter := range []func(*changes.Diff){
		func(d *changes.Diff) { d.OmitExcerpts = true },
		func(d *changes.Diff) { d.Files[0].Redacted = true },
		func(d *changes.Diff) { d.Files[0].DeletionAnchors = []int{2} },
	} {
		part := passes[0]
		part.Files = []changes.File{part.Files[0]}
		alter(&part)
		if len(index.admitted(base, head, []changes.Diff{part})) > 0 {
			t.Error("invalid anchor")
		}
	}
}

func TestContractPairMustPassBothScreens(t *testing.T) {
	const a = "export function show() {}\n"
	const b = "export function show(id:number) {}\n"
	// Git sees text, but the whole-source screen excludes a nonprinting character.
	const hidden = "// example\x1b\n"
	if len(codemap.ContractEdits("old.ts", []byte(hidden+a), []byte(b))) != 1 {
		t.Fatal("expected a change before screening")
	}
	dir, base, head := replayHistory(t, replaySnapshot{"old.ts": hidden + a, "new.ts": a, "fixtures/shop.ts": a, "real.ts": a},
		replaySnapshot{"old.ts": b, "new.ts": hidden + b, "fixtures/shop.ts": b, "real.ts": b})
	for _, control := range []bool{false, true} {
		cfg := Config{replayDiffOnly: control, FixturePaths: []string{"fixtures/**"}}
		_, index, err := cfg.readEdits(t.Context(), dir, base, head, nil)
		if err != nil {
			t.Fatal(err)
		}
		if (control && len(index.edits) > 0) || (!control && (len(index.edits) != 1 || len(index.edits["real.ts"]) != 1)) {
			t.Error("unexpected suggestions", index)
		}
	}
}

func TestSuggestedCheckCannotRenderUnverifiedData(t *testing.T) {
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, kind := range []string{codemap.GoParameters, codemap.TSParameters, codemap.JSONFields, codemap.TSProperties} {
		for _, n := range []int{0, 2} {
			c := SuggestedCheck{Base: base, Head: head, Kind: kind, Before: 1, After: n}
			body := c.section(base, head, 1, 1024, "")
			if body == "" || c.section(base, head, 1, len(body)-1, "") != "" || c.section(head, base, 1, 1024, "") != "" || c.section(base, head, 0, 1024, "") != "" {
				t.Error(kind)
			}
			c.After = c.Before
			if c.section(base, head, 1, 1024, "") != "" {
				t.Error("unchanged count")
			}
			c.After = -1
			if c.section(base, head, 1, 1024, "") != "" {
				t.Error("invalid count")
			}
			c.After = 2
			c.Kind = "arbitrary text"
			if c.section(base, head, 1, 1024, "") != "" {
				t.Error("unrecognized category")
			}
		}
	}
}
