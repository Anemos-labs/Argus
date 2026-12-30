package review

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
)

// FixPlan is an explicit local export. No finding titles, review messages,
// replies, ratings or source text are needed to locate a line.
type FixPlan struct {
	Format   string     `json:"format"`
	Repo     string     `json:"repo"`
	Number   int        `json:"number"`
	Head     string     `json:"head"`
	Findings []PlanItem `json:"findings"`
}

type PlanItem struct {
	changes.Position
	Severity string `json:"severity"`
}

func (p *FixPlan) Valid() bool {
	if p == nil || p.Format != "argus-plan-v1" || !github.ValidRepo(p.Repo) || p.Number < 1 ||
		p.Number > 1<<31-1 || len(p.Head) != 40 && len(p.Head) != 64 || strings.Trim(p.Head, "0") == "" || strings.Trim(p.Head, "0123456789abcdef") != "" ||
		len(p.Findings) == 0 || len(p.Findings) > MaxFindingSummaries {
		return false
	}
	for _, f := range p.Findings {
		switch f.Severity {
		case "critical", "high", "medium", "low", "other":
		default:
			return false
		}
		if len(f.Path) > 320-utf8.UTFMax || f.Path == "Sensitive text omitted" || strings.TrimSpace(f.Path) != f.Path || strings.ContainsAny(f.Path, "<>\uFFFD") ||
			!validCite(Cite{File: f.Path, Line: f.Line}) {
			return false
		}
		for part := range strings.SplitSeq(f.Path, "/") {
			if strings.EqualFold(part, ".git") {
				return false
			}
		}
	}
	return true
}

func (p *FixPlan) Positions() []changes.Position {
	result := make([]changes.Position, len(p.Findings))
	for i, item := range p.Findings {
		result[i] = item.Position
	}
	return result
}

// Only include coordinates already present in the rendered comment. Keep
// the section optional so no finding or link gets displaced by a plan.
func planSection(repo string, number int, head string, shown []PlanItem, remaining int) string {
	p := FixPlan{Format: "argus-plan-v1", Repo: repo, Number: number, Head: head, Findings: shown}
	if remaining <= 0 || !p.Valid() {
		return ""
	}
	for _, item := range shown {
		if !reportFieldOK(item.Path) || strings.ContainsAny(item.Path, "[]") {
			return ""
		}
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return ""
	}
	name := fmt.Sprintf("argus-%d-%.8s.json", number, head)
	body := fmt.Sprintf("\n<details>\n<summary>Check locally · %d %s</summary>\n\n"+
		"Check which lines changed and which tests might help. Save the JSON as `%s`, then run `argus check --plan %s` in your checkout. "+
		"This plan reflects the review at `%.8s`. Check for newer replies or changes before fixing anything.\n\n%s\n</details>\n",
		len(shown), plural(len(shown), "finding", "findings"), name, name, head, fence(string(raw), ""))
	if len(body) > remaining {
		return ""
	}
	return body
}

func locationItem(path string, line int, severity string) PlanItem {
	return PlanItem{Position: changes.Position{Path: path, Line: line}, Severity: severity}
}
