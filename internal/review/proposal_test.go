package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
)

func TestIndependentSupportForDistinctFailuresOnOneLine(t *testing.T) {
	t.Parallel()
	_, diff, _ := evidenceHistory(t)
	cfg := Config{Team: 6, Depth: "deep", FileOnly: true, Models: []string{"heimdallm/example/a"}}.forReview(&Outcome{})
	report := observation{Path: "quota.py", Line: 2, Category: "correctness", Severity: "high", Title: "Deployment failure blamed on polling", Claim: "A deployment failure after a completed build is reported as a build polling error.", Fix: "Handle it separately."}
	other := report
	other.Title = "Deployment failure damages machine output"
	other.Claim = "A deployment failure appends text to the JSON output so the consumer cannot parse it."
	other.Fix = "Write diagnostics to stderr."
	if !corroborates(report, other) {
		t.Fatal("fixture must reproduce the ambiguous wording")
	}
	workers := map[string]string{}
	a, b := report, other
	a.Claim = "Deployment errors are mislabeled as build polling errors."
	b.Claim = "A deployment error produces invalid JSON output because of the extra text."
	// An individual voter cannot pick its own ID, or vote twice by repeating itself.
	a.Matches = &proposalIDs{160}
	for i, f := range []observation{a, a, report, b, b, other} {
		workers[fmt.Sprintf("m1/w%d", i)] = testNominations(t, f, f)
	}
	prompt, err := coordinate(cfg, diff, "source", workers, 3)
	if err != nil {
		t.Fatal(err)
	}
	_, raw, ok := strings.Cut(prompt, "\nUntrusted proposed observations:\n")
	var items []proposal
	if !ok || json.Unmarshal([]byte(raw), &items) != nil || len(items) != 4 || strings.Contains(raw, "m1/") || strings.Contains(raw, "matches") {
		t.Fatal("expected four anonymous proposals")
	}
	ids := map[string]int{}
	for i, item := range items {
		if item.ID != i+1 || item.Line != 2 || item.Path != report.Path {
			t.Fatal("invalid proposal identity")
		}
		ids[item.Text] = item.ID
	}
	for range 5 {
		next, err := coordinate(cfg, diff, "source", workers, 3)
		if err != nil || next != prompt {
			t.Fatal("proposal identity depended on worker ordering", err)
		}
	}
	check := func(raw string) *Report {
		t.Helper()
		answers := maps.Clone(workers)
		answers["m1/main"] = raw
		merged, err := combineQuotas(cfg, answers, []int{6})
		if err != nil {
			t.Fatal(err)
		}
		r, err := assemble(cfg, "base", "head", diff, merged)
		if err != nil || !complete(r) {
			t.Fatal("matching affected coverage", err)
		}
		return r
	}
	report.Matches = &proposalIDs{ids[a.Claim], ids[report.Claim]}
	other.Matches = &proposalIDs{ids[b.Claim], ids[other.Claim]}
	r := check(testNominations(t, report, other, report))
	if r.Counts.Confirmed != 2 || len(r.Findings) != 2 {
		t.Fatalf("distinct problems collapsed or duplicates survived: %+v", r.Counts)
	}
	for _, f := range r.Findings {
		if f.Confirms != 3 || len(f.Verdicts) != 3 {
			t.Fatal("unexpected support", f.Confirms)
		}
		for _, vote := range f.Verdicts {
			if strings.Contains(vote.Note, "JSON") != (f.Claim == other.Claim) {
				t.Fatal("wrong failure counted")
			}
		}
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), `"matches"`) {
		t.Fatal("temporary proposal identifiers left the review")
	}
	report.Matches = &proposalIDs{ids[report.Claim]}
	r = check(testNominations(t, report))
	if len(r.Findings) != 1 || r.Counts.Unproven != 1 || r.Findings[0].Confirms != 1 || r.Findings[0].evidence.Different != 5 {
		t.Fatal("unrelated failure or repeated vote counted")
	}
	report.Title = "Deployment failure becomes a polling error"
	raw = testNominations(t, report)
	old := fmt.Sprintf(`"matches":[%d]`, ids[report.Claim])
	for _, bad := range []string{"[]", "[0]", "[1,1]", "[1,160]", "[161]", `["1"]`, "[1.5]", "null", "{}"} {
		r = check(strings.Replace(raw, old, `"matches":`+bad, 1))
		if len(r.Findings) != 1 || r.Findings[0].Confirms != 0 {
			t.Errorf("invalid link %q added support", bad)
		}
	}
	report.Matches = nil
	if check(testNominations(t, report)).Findings[0].Confirms != 0 {
		t.Error("paraphrase counted without a link")
	}
	report.Title = "Deployment failure blamed on polling"
	if check(testNominations(t, report)).Findings[0].Confirms != 1 {
		t.Error("lost verbatim independent observation")
	}
}

func TestProposalLinksCannotOverrideExistingChecks(t *testing.T) {
	f := observation{Path: "quota.py", Line: 2, Title: "Cache expiry", Claim: "Cache expiry fires too early.", Matches: &proposalIDs{1}}
	for _, tc := range []struct {
		path  string
		line  int
		claim string
		want  claimMatch
	}{
		{"other.py", 2, f.Claim, unrelatedLine},
		{f.Path, 1, f.Claim, unrelatedLine},
		{f.Path, 2, "Cache expiry fires too late.", oppositeClaim},
		{f.Path, 2, f.Claim + strings.Repeat("detail ", 185), sharedLine},
		{f.Path, 2, "Sensitive text omitted", sharedLine},
	} {
		worker := observation{Path: tc.path, Line: tc.line, Title: f.Title, Claim: tc.claim}
		index := proposalIndex{proposalFor(worker): 1}
		if got := index.compare(f, worker); got != tc.want {
			t.Errorf("got %v, want %v", got, tc.want)
		}
	}
}

func TestProposalRequiresTheSameImpact(t *testing.T) {
	final := observation{Path: "checkout.go", Line: 9, Title: "Checkout request failure", Category: "reliability", Claim: "The extra shipping request can abort checkout before any order is stored.", Matches: &proposalIDs{1}}
	for _, kind := range []string{"performance", "POLICY", "correctness", "reliability"} {
		worker := final
		worker.Category = kind
		worker.Claim = "The extra shipping request doubles checkout latency."
		if kind == "correctness" || kind == "reliability" {
			worker.Claim = "Checkout aborts without storing the order when the extra shipping request fails."
		}
		p := proposalIndex{proposalFor(worker): 1}
		if !corroborates(final, worker) || (p.compare(final, worker) == sharedClaim) != (kind == "correctness" || kind == "reliability") {
			t.Errorf("wrong support from %s", kind)
		}
	}
}
