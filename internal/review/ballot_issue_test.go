package review

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

// Frozen pre-diagnostic contract. The comparison below includes the decoded
// value so a change that accepts a ballot but silently edits it also fails.
func originalBallot(raw string) (ballot, bool) {
	var b ballot
	if len(raw) > 64<<10 {
		return ballot{}, false
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") && strings.HasSuffix(raw, "```") {
		_, raw, _ = strings.Cut(raw, "\n")
		raw = strings.TrimSpace(strings.TrimSuffix(raw, "```"))
	}
	if json.Unmarshal([]byte(raw), &b) != nil || len(b.Checked) == 0 || len(b.Checked) > 512 || b.Findings == nil || len(b.Findings) > 100 {
		return ballot{}, false
	}
	for _, f := range b.Findings {
		if f.Line <= 0 || !slices.Contains(b.Checked, f.Path) ||
			strings.TrimSpace(f.Claim) == "" || strings.TrimSpace(f.Title) == "" || strings.TrimSpace(f.Fix) == "" ||
			len(f.Title) > 512 || len(f.Claim) > 4096 || len(f.Fix) > 4096 || len(f.Category) > 96 {
			return ballot{}, false
		}
		switch strings.ToLower(f.Severity) {
		case "critical", "high", "medium", "low":
		default:
			return ballot{}, false
		}
	}
	return b, true
}

func compareBallotDecoders(t *testing.T, raw string) ballotIssue {
	t.Helper()
	want, accepted := originalBallot(raw)
	got, ok := decodeAnswer(raw)
	detailed, issue := decodeAnswerDetailed(raw)
	if ok != accepted || (issue == ballotOK) != accepted || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(detailed, want) {
		t.Fatal("diagnostics changed acceptance or decoded contents")
	}
	return issue
}

func TestBallotIssueBoundaries(t *testing.T) {
	base := observation{Path: "changed.go", Line: 2, Severity: "MeDIuM", Category: "custom", Claim: "case", Title: "effect", Fix: "change"}
	encode := func(checked []string, findings []observation) string {
		t.Helper()
		data, err := json.Marshal(ballot{Checked: checked, Findings: findings})
		if err != nil {
			t.Fatal("invalid test fixture")
		}
		return string(data)
	}
	mutate := func(edit func(*observation)) string {
		v := base
		edit(&v)
		return encode([]string{base.Path}, []observation{v})
	}
	count := func(paths, findings int) string {
		return encode(slices.Repeat([]string{base.Path}, paths), slices.Repeat([]observation{base}, findings))
	}
	clean := encode([]string{base.Path}, []observation{})
	exactSize := clean + strings.Repeat(" ", (64<<10)-len(clean))
	cfg := Config{Team: 8, Depth: "standard", Panel: true}
	diff := changes.Diff{Files: []changes.File{{Path: base.Path}}}
	votes := make(map[string]string, cfg.Team)
	for i := range cfg.Team {
		votes[strconv.Itoa(i)] = clean
	}
	for i, tc := range []struct {
		raw  string
		want harness.PanelRejectionReason
	}{
		{clean, ""},
		{exactSize, ""},
		{exactSize + " ", "malformed_size"},
		{"```json\n" + clean + "\n```", ""},
		{"synthetic-marker", "malformed_json"},
		{clean + clean, "malformed_json"},
		{`{"checked":[42],"findings":[]}`, "malformed_schema"},
		{`{"checked":["changed.go"],"findings":[{"line":"2"}]}`, "malformed_schema"},
		{`{"checked":[],"findings":[]}`, "malformed_checked_empty"},
		{`{"findings":[]}`, "malformed_checked_empty"},
		{count(512, 1), ""},
		{count(513, 1), "malformed_checked_limit"},
		{`{"checked":["changed.go"]}`, "malformed_findings_missing"},
		{`{"checked":["changed.go"],"findings":null}`, "malformed_findings_missing"},
		{count(1, 100), ""},
		{count(1, 101), "malformed_findings_limit"},
		{mutate(func(v *observation) { v.Line = 0 }), "malformed_line"},
		{mutate(func(v *observation) { v.Line, v.Path = -1, "other.go" }), "malformed_line"},
		{mutate(func(v *observation) { v.Path = "synthetic-marker" }), "malformed_unchecked_path"},
		{mutate(func(v *observation) { v.Claim = "\u2003" }), "malformed_claim_empty"},
		{mutate(func(v *observation) { v.Title = "" }), "malformed_title_empty"},
		{mutate(func(v *observation) { v.Fix = "  " }), "malformed_fix_empty"},
		{mutate(func(v *observation) {
			v.Title, v.Category = strings.Repeat("é", 256), strings.Repeat("m", 96)
			v.Claim, v.Fix = strings.Repeat("x", 4096), strings.Repeat("y", 4096)
		}), ""},
		{mutate(func(v *observation) { v.Title = strings.Repeat("é", 256) + "x" }), "malformed_title_limit"},
		{mutate(func(v *observation) { v.Claim = strings.Repeat("x", 4097) }), "malformed_claim_limit"},
		{mutate(func(v *observation) { v.Fix = strings.Repeat("y", 4097) }), "malformed_fix_limit"},
		{mutate(func(v *observation) { v.Category = strings.Repeat("m", 97) }), "malformed_category_limit"},
		{mutate(func(v *observation) { v.Severity = " high" }), "malformed_severity"},
		{mutate(func(v *observation) { v.Severity, v.Category = "HIGH", "" }), ""},
	} {
		issue := compareBallotDecoders(t, tc.raw)
		if ballotReasons[issue] != tc.want {
			t.Fatalf("case %d: expected %q, got %q", i, tc.want, ballotReasons[issue])
		}
		if tc.want != "" {
			votes["0"] = tc.raw
			goal, err := panelCoordinator(cfg, diff, "source", votes)
			expectPanelRejection(t, goal, err, tc.want, 7)
		}
	}
}

func TestBallotIssueDifferential(t *testing.T) {
	// Exercise valid and invalid changes to every field, punctuation and
	// number, plus partial documents. Use only local synthetic text.
	const seed = `{"checked":["x"],"findings":[{"path":"x","line":1,"severity":"LOW","title":"a","claim":"b","fix":"c"}]}`
	for i := range len(seed) {
		compareBallotDecoders(t, seed[:i])
		compareBallotDecoders(t, seed[:i]+seed[i+1:])
		for _, replacement := range []string{"0", " ", "\x00", "\xff", "\"", "}", ",", "[]", "null"} {
			compareBallotDecoders(t, seed[:i]+replacement+seed[i+1:])
		}
	}
	for _, raw := range []string{
		`{"checked":["x"],"checked":["y"],"findings":[]}`,
		`{"CHECKED":["x"],"FINDINGS":[],"extra":true}`,
		`{"checked":[""],"findings":[]}`, "null", "[]", "```",
		"```other\n" + seed + "\n```", "\n" + seed + "\t", "sample " + seed,
	} {
		compareBallotDecoders(t, raw)
	}
}
