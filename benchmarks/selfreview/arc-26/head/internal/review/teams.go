package review

import (
	"fmt"
	"github.com/anemos-labs/argus/internal/harness"
	"strings"
)

type TeamEvidence struct {
	Model        string  `json:"model"`
	Focus        string  `json:"focus"`
	Requested    int     `json:"requested"`
	Responded    int     `json:"responded"`
	Usable       int     `json:"usable"`
	InputTokens  int     `json:"inputTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUsd"`
	Nominated    int     `json:"nominated"`
	Corroborated int     `json:"corroborated"`
}

func (out *Outcome) recordTeams(cfg Config, stats harness.Stats, answers map[string]string) {
	if out == nil {
		return
	}
	out.Teams = make([]TeamEvidence, 0, max(len(cfg.Models), 1))
	for i := range cap(out.Teams) {
		prefix, usage := "", stats
		t := TeamEvidence{Model: harness.Model, Focus: "Independent checks of changed behavior and documented policy.", Requested: cfg.Team}
		if len(cfg.Models) != 0 {
			t.Model = cfg.Models[i]
			t.Requested = harness.GroupSize(cfg.Team, len(cfg.Models), i)
			prefix, usage = fmt.Sprintf("m%d/", i+1), harness.Stats{}
			if stats.Groups != nil && i < len(stats.Groups.Items) {
				entry := stats.Groups.Items[i]
				t.Focus, usage = entry.Focus, entry.Usage
			}
		}
		t.InputTokens, t.OutputTokens, t.Responded, t.CostUSD = usage.InputTokens, usage.OutputTokens, usage.Workers, usage.CostUSD
		for id, raw := range answers {
			id, valid := strings.CutPrefix(id, prefix)
			if !valid || id == "" || strings.Contains(id, "/") {
				continue
			}
			b, valid := decodeAnswer(raw)
			if !valid {
				continue
			}
			if id == "main" {
				t.Nominated = len(distinctNominations(b.Findings))
			} else {
				t.Usable++
			}
		}
		out.Teams = append(out.Teams, t)
	}
}

func distinctNominations(findings []observation) []observation {
	var out []observation
next:
	for _, v := range findings {
		for _, other := range out {
			if corroborates(v, other) {
				continue next
			}
		}
		out = append(out, v)
	}
	return out
}
