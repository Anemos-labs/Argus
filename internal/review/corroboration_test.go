package review

import "testing"

func TestCorroborationRequiresCompatibleOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		agree      bool
	}{
		{"timing", "Cache expiry fires too early.", "Cache expiry fires too late.", false},
		{"timing synonym", "Cache expiry fires too late.", "Cache expiry fires too soon after refresh.", false},
		{"boolean result", "The cache lookup returns TRUE.", "The cache lookup returns false.", false},
		{"same subject", "The quota check accepts equal orders.", "The quota check rejects equal orders.", false},
		{"negated predicate", "The cache entry is active.", "The cache entry is not active.", false},
		{"negated action", "The quota check accepts equal orders.", "The quota check does not accept equal orders.", false},
		{"contraction", "The quota check rejects equal orders.", "The quota check doesn't reject equal orders.", false},
		{"paraphrase", "Cache expiry fires too early.", "Cache expiry fires too soon.", true},
		{"expected and actual", "Base accepts equal orders, HEAD rejects them.", "HEAD rejects equal orders.", true},
		{"boolean comparison", "Base returns true but HEAD returns false.", "HEAD returns false instead of true.", true},
		{"boolean inputs", "For true or false the cache lookup stalls.", "For false or true the cache lookup stalls.", true},
		{"same negative", "Cache expiry never fires.", "Cache expiry never fires after refresh.", true},
		{"insufficient overlap", "Cache stall.", "Cache error.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := observation{Path: "src/example.go", Line: 3, Claim: tc.a}
			b := observation{Path: a.Path, Line: a.Line, Claim: tc.b}
			for range 2 {
				if corroborates(a, b) != tc.agree || corroborates(b, a) != tc.agree {
					t.Fatalf("expected agreement %t between %q and %q", tc.agree, tc.a, tc.b)
				}
				a.Title, a.Claim, b.Title, b.Claim = a.Claim, "", b.Claim, ""
			}
		})
	}
	a := observation{Path: "cache.go", Line: 5, Claim: "Cache expiry fires too late."}
	b := a
	b.Line++
	if corroborates(a, b) {
		t.Fatal("different lines counted as agreement")
	}
	b.Path, b.Line = "other.go", a.Line
	if corroborates(a, b) {
		t.Fatal("different files counted as agreement")
	}
}

func TestOppositeWorkersCannotSupplyQuorum(t *testing.T) {
	h, diff, _ := evidenceHistory(t)
	claim := observation{Path: "quota.py", Line: 2, Severity: "high", Category: "correctness", Title: "Quota boundary", Claim: "The quota check rejects equal orders.", Fix: "Include equality."}
	opposite := claim
	opposite.Claim = "The quota check accepts equal orders."
	if got := (Config{}).distinctNominations([]observation{claim, opposite, claim}); len(got) != 2 {
		t.Fatal("opposite nominations were merged or a duplicate was retained")
	}
	vote := testNominations(t, claim)
	answers := map[string]string{"main": vote, "r1": vote, "r2": testNominations(t, opposite)}
	for _, want := range []int{1, 2} {
		report, err := assemble(Config{Team: 2, Depth: "standard"}, h.fork, h.head, diff, answers)
		if err != nil || len(report.Findings) != 1 || report.Findings[0].Confirms != want || report.Counts.Confirmed != want-1 {
			t.Fatalf("expected %d matching votes, err=%v", want, err)
		}
		answers["r2"] = vote
	}
}
