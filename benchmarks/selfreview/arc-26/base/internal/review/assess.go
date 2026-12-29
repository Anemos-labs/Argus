package review

import (
	"encoding/json"
	"slices"
	"strings"
)

type ballot struct {
	Checked  []string      `json:"checked"`
	Findings []observation `json:"findings"`
}

type observation struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Category string `json:"category"`
	Title    string `json:"title"`
	Claim    string `json:"claim"`
	Fix      string `json:"fix"`
}

var sevOrder = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}

func decodeAnswer(raw string) (ballot, bool) {
	var a ballot
	if len(raw) > 64<<10 {
		return a, false
	}
	// Tolerate a markdown code fence, not unrelated JSON from tool calls.
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") && strings.HasSuffix(raw, "```") {
		_, raw, _ = strings.Cut(raw, "\n")
		raw = strings.TrimSpace(strings.TrimSuffix(raw, "```"))
	}
	if json.Unmarshal([]byte(raw), &a) != nil || len(a.Checked) == 0 || len(a.Checked) > 512 || a.Findings == nil || len(a.Findings) > 100 {
		return ballot{}, false
	}
	for _, v := range a.Findings {
		if v.Line <= 0 || !slices.Contains(a.Checked, v.Path) || strings.TrimSpace(v.Claim) == "" || strings.TrimSpace(v.Title) == "" || strings.TrimSpace(v.Fix) == "" || len(v.Title) > 512 || len(v.Claim) > 4096 || len(v.Fix) > 4096 || len(v.Category) > 96 {
			return ballot{}, false
		}
		if _, ok := sevOrder[strings.ToLower(v.Severity)]; !ok {
			return ballot{}, false
		}
	}
	return a, true
}

func corroborates(a, b observation) bool {
	if a.Line != b.Line || a.Path != b.Path {
		return false
	}
	common := 0
	terms := map[string]bool{}
	words := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') })
	}
	for _, w := range words(a.Title + " " + a.Claim) {
		if len(w) > 3 && !strings.Contains(" this that then with only should could which where when from return change before after value instead ", " "+w+" ") {
			terms[w] = true
		}
	}
	for _, w := range words(b.Title + " " + b.Claim) {
		if terms[w] {
			common++
			delete(terms, w)
		}
	}
	return common >= 2
}
