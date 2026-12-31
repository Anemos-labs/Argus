package review

import (
	"fmt"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/harness"
)

// TeamEvidence is a job-local ledger of the work actually done. No provider
// answer, prompt, worker name or reviewer-supplied model name is persisted.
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
				t.Nominated = len(cfg.distinctNominations(b.Findings))
			} else {
				t.Usable++
			}
		}
		out.Teams = append(out.Teams, t)
	}
}

func (cfg Config) distinctNominations(findings []observation) []observation {
	var out []observation
next:
	for _, v := range findings {
		for _, other := range out {
			if !corroborates(v, other) {
				continue
			}
			if cfg.investigate() && !sameImpact(v, other) {
				continue
			}
			// Two problems can share terms and a line. Preserve separate
			// diagnoses when the coordinator tied them to disjoint proposals.
			// Never combine the lists of supporters from different leads.
			if cfg.investigate() && v.Claim != other.Claim &&
				v.Matches != nil && other.Matches != nil &&
				len(*v.Matches) != 0 && len(*other.Matches) != 0 &&
				!slices.ContainsFunc(*v.Matches, func(id int) bool { return slices.Contains(*other.Matches, id) }) {
				continue
			}
			continue next
		}
		out = append(out, v)
	}
	return out
}

// supportingModels counts each roster entry at most once for this finding.
// We use the harness namespace and the configured roster, never model text.
func (out *Outcome) supportingModels(f Finding) []string {
	var models []string
	for i := range out.Teams {
		t := &out.Teams[i]
		prefix := fmt.Sprintf("m%d/", i+1)
		for _, vote := range f.Verdicts {
			if !vote.Confirm || vote.By == "" || vote.By == "main" {
				continue
			}
			if t.Model == harness.Model {
				if strings.Contains(vote.By, "/") {
					continue
				}
			} else if id, ok := strings.CutPrefix(vote.By, prefix); !ok || id == "" || id == "main" || strings.Contains(id, "/") {
				continue
			}
			t.Corroborated++
			models = append(models, t.Model)
			break
		}
	}
	return models
}
