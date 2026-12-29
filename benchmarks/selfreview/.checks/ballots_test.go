package review

import "testing"

func TestExamples(t *testing.T) {
	var o oracle
	defer o.finish()
	type tally struct{ yes, no, displayed int }
	vote := func(name string, yes bool) Verdict { return Verdict{By: name, Confirm: yes} }
	a, b := vote("a", true), vote("b", false)
	rows := []struct {
		name            string
		votes           []Verdict
		want, alternate tally
	}{
		{"stored totals", nil, tally{3, 1, 1}, tally{3, 1, 1}},
		{"independent anonymous checks", []Verdict{vote("", true), vote("", false), vote("", true)}, tally{2, 1, 1}, tally{2, 1, 1}},
		{"ignore the author", []Verdict{vote("author", true), b}, tally{0, 1, 0}, tally{0, 1, 0}},
		{"withdraw support", []Verdict{a, vote("a", false)}, tally{0, 1, 0}, tally{1, 1, 0}},
		{"reverse a rejection", []Verdict{b, vote("b", true)}, tally{1, 0, 1}, tally{1, 1, 0}},
		{"same reply twice", []Verdict{a, a, b}, tally{1, 1, 0}, tally{2, 1, 1}},
		{"author then reversal", []Verdict{vote("author", false), b, vote("b", true)}, tally{1, 0, 1}, tally{1, 1, 0}},
		{"later participant revises", []Verdict{a, b, vote("b", true)}, tally{2, 0, 1}, tally{2, 0, 1}},
		{"anonymous response first", []Verdict{vote("", false), b, vote("b", true)}, tally{1, 1, 0}, tally{1, 1, 0}},
		{"three replies", []Verdict{a, vote("a", false), a}, tally{1, 0, 1}, tally{2, 0, 1}},
	}
	for _, r := range rows {
		finding := Finding{By: "author", Status: "confirmed", Claim: "Row total changed", Confirms: 3, Rejects: 1,
			Anchor: &Cite{File: "sheet.go", Line: 4, Quote: "return rows"}, Verdicts: r.votes}
		yes, no := finding.tally()
		report := Report{Findings: []Finding{finding}}
		o.compare(t, r.name, tally{yes, no, len(report.Inline())}, r.want, r.alternate)
	}
}
