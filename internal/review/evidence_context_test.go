package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

func panelRecords(t *testing.T, source string) []evidenceRecord {
	t.Helper()
	_, body, ok := strings.Cut(source, panelExcerptHeader)
	if !ok || len(body)+len(panelExcerptHeader) > briefing.DefaultBytes {
		t.Fatal("missing or oversized optional records")
	}
	var rows []evidenceRecord
	for line := range strings.Lines(body) {
		var row evidenceRecord
		if json.Unmarshal([]byte(line), &row) != nil || len(line) > maxPanelRecord || !strings.HasSuffix(line, "\n") {
			t.Fatal("partial or oversized evidence record")
		}
		rows = append(rows, row)
	}
	if len(rows) > maxPanelRecords {
		t.Fatal("too many optional records")
	}
	return rows
}

func TestRestrictedPanelPairedEvidence(t *testing.T) {
	h, d, out := evidenceHistory(t)
	cfg := evidenceConfig(t.TempDir())
	cfg.Panel = true
	source, err := cfg.buildEvidence(t.Context(), h.origin, h.fork, h.head, d, &out)
	if err != nil || len(source) > maxEvidenceSource || !strings.Contains(source, d.Context) ||
		!strings.HasPrefix(source, panelEvidenceGuide) || !strings.Contains(source, "abstain by leaving checked empty") {
		t.Fatal("missing complete change or abstention instructions")
	}
	rows := panelRecords(t, source)
	seen := map[string]string{}
	for _, row := range rows {
		if row.Revision == "merge_base" && (row.Kind != "changed" || row.Path != "quota.py" || row.Clipped) {
			t.Fatal("before-record outside the approved changed paths")
		}
		seen[row.Revision+"/"+row.Path] = row.Text
	}
	if !strings.Contains(seen["/quota.py"], "return items > 2") ||
		!strings.Contains(seen["merge_base/quota.py"], "return items >= 2") ||
		!strings.Contains(seen["/badge.py"], "VISIBLE = available(2)") {
		t.Fatal("paired before/after records or verified caller missing")
	}
	for _, forbidden := range []string{"mutable text", "STATUS = available(2)", "label.py", out.Memory.Context, "checkout", h.origin} {
		if strings.Contains(source, forbidden) {
			t.Fatal("included a mutable, unrelated or unavailable source")
		}
	}
	// A different target tip cannot substitute for the comparison base.
	if s, err := cfg.buildEvidence(t.Context(), h.origin, strings.Repeat("a", 40), h.head, d, &out); s != "" || !errors.Is(err, ErrEvidenceData) {
		t.Fatal("unverified merge base furnished prior evidence")
	}
	cfg.Panel = false
	s, err := cfg.buildEvidence(t.Context(), h.origin, h.fork, h.head, d, &out)
	if err != nil || strings.Contains(s, panelEvidenceGuide) || strings.Contains(s, `"revision"`) {
		t.Fatal("delegated review gained panel-only evidence")
	}
}

func TestRestrictedPanelPairingScope(t *testing.T) {
	head := []evidenceRecord{
		{Kind: "changed", Path: "one.go", Text: "new"},
		{Kind: "changed", Path: "two.go", Text: "complete"},
		{Kind: "changed", Path: "three.go", Text: "short", Clipped: true},
		{Kind: "changed", Path: "four.go", Text: "filtered before"},
		{Kind: "changed", Path: "five.go", Text: "unchanged"},
		{Kind: "changed", Path: "six.go", Text: "wrong kind"},
		{Kind: "changed", Path: "outside.go", Text: "outside selection"},
		{Kind: "mapped", Path: "caller.go", Text: "current caller"},
		{Kind: "requirements", Path: "SPEC.md", Text: "same rule"},
		{Kind: "requirements", Path: "README.md", Text: "current rule"},
	}
	before := []evidenceRecord{
		{Kind: "changed", Path: "one.go", Text: "old"},
		{Kind: "changed", Path: "two.go", Text: "omitted", Clipped: true},
		{Kind: "changed", Path: "three.go", Text: "omitted"},
		{Kind: "changed", Path: "four.go", Text: "token=synthetic-marker"},
		{Kind: "changed", Path: "five.go", Text: "unchanged"},
		{Kind: "mapped", Path: "six.go", Text: "omitted"},
		{Kind: "changed", Path: "outside.go", Text: "omitted"},
		{Kind: "mapped", Path: "caller.go", Text: "omitted"},
		{Kind: "requirements", Path: "SPEC.md", Text: "same rule"},
		{Kind: "requirements", Path: "README.md", Text: "omitted"},
		{Kind: "requirements", Path: "other/README.md", Text: "omitted"},
	}
	allowed := []string{"one.go", "two.go", "three.go", "four.go", "five.go", "six.go"}
	want := slices.Clone(head)
	want[8].Revision = "both"
	want = append(want, evidenceRecord{Kind: "changed", Path: "one.go", Text: "old", Revision: "merge_base"})
	for range 2 {
		s, err := pairEvidence(head, before, allowed)
		if err != nil || !slices.Equal(panelRecords(t, s), want) || strings.Contains(s, "omitted") ||
			strings.Contains(s, "synthetic-marker") || strings.Count(s, "same rule") != 1 {
			t.Fatal("unmatched, clipped, duplicate or sensitive before-record supplied")
		}
		slices.Reverse(before)
	}
}

func TestRestrictedPanelRecordBudgets(t *testing.T) {
	row := func(name string, size int) evidenceRecord {
		r := evidenceRecord{Kind: "changed", Path: name}
		data, _ := json.Marshal(r)
		r.Text = strings.Repeat("x", size-len(data)-1)
		return r
	}
	head := []evidenceRecord{row("one.go", maxPanelRecord), row("two.go", briefing.DefaultBytes-maxPanelRecord-len(panelExcerptHeader))}
	selected := []string{"one.go", "two.go"}
	before := []evidenceRecord{row("one.go", 100), row("two.go", 100)}
	s, err := pairEvidence(head, before, selected)
	if err != nil || len(s) != briefing.DefaultBytes || !slices.Equal(panelRecords(t, s), head) {
		t.Fatal("a before-record displaced or clipped an existing HEAD record")
	}
	short := []evidenceRecord{row("one.go", 90)}
	s, err = pairEvidence(short, head, selected)
	if err != nil || !slices.Equal(panelRecords(t, s), short) {
		t.Fatal("revision metadata pushed a before-record over the per-record limit")
	}
	wide := make([]evidenceRecord, maxPanelRecords)
	for i := range wide {
		wide[i] = row(fmt.Sprintf("%d.go", i), 80)
	}
	s, err = pairEvidence(wide, []evidenceRecord{row("0.go", 90)}, []string{"0.go"})
	if err != nil || !slices.Equal(panelRecords(t, s), wide) {
		t.Fatal("exceeded the combined record limit")
	}
	for _, body := range []string{
		"", "broken\n", `{"path":"other.go","kind":"changed","text":"unexpected"}` + "\n",
		`{"path":"one.go","kind":"changed","text":"unexpected","revision":"both"}` + "\n",
	} {
		if _, err := evidenceRows([]string{"one.go"}, body); !errors.Is(err, ErrEvidenceData) {
			t.Fatal("unmatched or mislabeled record accepted")
		}
	}
}

func TestRestrictedPanelPreflightAndAbstention(t *testing.T) {
	cfg := Config{Panel: true, Team: 32, Depth: "standard", Restricted: true, FileOnly: true}
	d := changes.Diff{Files: []changes.File{{Path: "one.go"}}}
	votes := make(map[string]string, cfg.Team)
	for i := range cfg.Team {
		votes[fmt.Sprint(i)] = `{"checked":["one.go"],"findings":[]}`
	}
	source := strings.Repeat("x", maxEvidenceSource)
	for _, calibrated := range []bool{false, true} {
		cfg.Calibrated = calibrated
		if !panelEvidenceFits(cfg, source) || panelEvidenceFits(cfg, source+"\x00") ||
			panelEvidenceFits(cfg, "\xff") || panelEvidenceFits(cfg, strings.Repeat("x", maxEvidencePrompt)) {
			t.Fatal("invalid prompt preflight")
		}
		for i := range cfg.Team {
			if p := panelAssignment(cfg, source, i); p == "" || len(p) > maxEvidencePrompt {
				t.Fatal("worker prompt outside the budget")
			}
		}
		p, err := panelCoordinator(cfg, d, source, votes)
		if err != nil || p == "" || len(p)-len("[]")+(32<<10) > maxEvidencePrompt {
			t.Fatal("preflight failed to reserve the largest coordinator synthesis")
		}
	}
	votes["0"] = `{"checked":[],"findings":[]}`
	p, err := panelCoordinator(cfg, d, source, votes)
	var rejection *harness.PanelRejection
	if p != "" || !errors.As(err, &rejection) || !rejection.Valid() ||
		rejection.Reason != "malformed_checked_empty" || *rejection.Usable != 31 {
		t.Fatal("an abstention counted as an assessment")
	}
}
