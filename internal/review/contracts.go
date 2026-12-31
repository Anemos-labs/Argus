package review

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

// Local suggestions compare only this PR's fork point and HEAD. Do not
// retain either version, names of declarations or any source in the index.
type contractIndex struct {
	base, head string
	edits      map[string][]codemap.ContractEdit
}

func (cfg Config) readEdits(ctx context.Context, dir, base, head string, replaced func(changes.Position, string, [2]int)) (changes.Diff, contractIndex, error) {
	index := contractIndex{base, head, map[string][]codemap.ContractEdit{}}
	observers := changes.ReviewObservers{Replaced: replaced}
	if !cfg.replayDiffOnly {
		// Optional hints share the diff reader. Don't spend its deadline
		// parsing generated or unusually large collections of declarations.
		budget := time.Second
		observers.Edited = func(s changes.Snapshot) {
			if budget <= 0 || !codemap.ContractFile(s.Path) || !cfg.reportPath(s.Path) || !briefing.SourceCandidate(s.Path) {
				return
			}
			started := time.Now()
			edits := codemap.ContractEdits(s.Path, s.Before, s.After)
			if len(edits) > 0 && briefing.SafeContextText(string(s.Before)) && briefing.SafeContextText(string(s.After)) {
				index.edits[s.Path] = edits
			}
			budget -= time.Since(started)
		}
	}
	d, err := observers.Read(ctx, dir, base, head)
	if err != nil || !d.InventoryComplete {
		index = contractIndex{}
	}
	return d, index, err
}

// Match the candidate against an actual admitted + line. A surviving line
// after a deletion, or one visible piece of a withheld file, is insufficient.
func (index contractIndex) admitted(base, head string, passes []changes.Diff) map[string][]codemap.ContractEdit {
	if len(index.edits) == 0 || index.base != base || index.head != head {
		return nil
	}
	allowed := map[string][]codemap.ContractEdit{}
	blocked := map[string]bool{}
	for _, d := range passes {
		for _, f := range d.Files {
			if d.OmitExcerpts || d.Partial || d.Truncated || f.Redacted || len(d.Context) > maxEvidenceDiff {
				blocked[f.Path] = true
				continue
			}
			for _, e := range index.edits[f.Path] {
				if _, ok := findingQuote(d, f.Path, e.Line); ok && !slices.Contains(f.DeletionAnchors, e.Line) {
					allowed[f.Path] = append(allowed[f.Path], e)
				}
			}
		}
	}
	for name := range blocked {
		delete(allowed, name)
	}
	return allowed
}

type checkTarget struct {
	codemap.ContractEdit
	path string
}

// Prefer changed calls and required properties over serialization hints.
// Ties follow the ordered list of edited paths and the first edited line.
func (r *reviewContext) target(names []string, includes func(string, int) bool) checkTarget {
	if r == nil || r.library == nil {
		return checkTarget{}
	}
	return r.chooseTarget(names, func(name string, line int) bool {
		return r.library.Contains(name) && includes(name, line)
	})
}

func (r *reviewContext) chooseTarget(names []string, includes func(string, int) bool) checkTarget {
	var best checkTarget
	rank := 0
	if len(r.contracts) == 0 {
		return best
	}
	for _, name := range names {
		if r.excluded[name] || r.links.IsTest(r.head, name) {
			continue
		}
		for _, e := range r.contracts[name] {
			score := 1
			if e.Kind != codemap.JSONFields {
				score += 2
			}
			if e.After > e.Before {
				score++
			}
			if score > rank && includes(name, e.Line) {
				best = checkTarget{e, name}
				rank = score
			}
		}
	}
	return best
}

// This hint carries no findings, model claims or suggested vote. Verify
// both forms against actual consumers. It never changes a check decision.
func (r *reviewContext) checkPrompt(d changes.Diff) string {
	if r == nil || d.OmitExcerpts || len(r.contracts) == 0 {
		return ""
	}
	var names []string
	for _, f := range d.Files {
		if !f.Redacted {
			names = append(names, f.Path)
		}
	}
	spot := r.target(names, func(name string, line int) bool { _, ok := findingQuote(d, name, line); return ok })
	if spot.path == "" {
		return ""
	}
	c := spot.suggestion("", "")
	label, test := c.instructions()
	if label == "" {
		return ""
	}
	loc, _ := json.Marshal(caseLocation{Path: spot.path, Line: spot.Line})
	return fmt.Sprintf("\nOne compatibility question at this untrusted location %s (%s, %d to %d). %s Trace a real consumer and check for migration or fallback behavior. This count alone is never a finding. Verify independently and keep checking the other edits.\n", loc, label, c.Before, c.After, test)
}

func (s checkTarget) suggestion(base, head string) *SuggestedCheck {
	return &SuggestedCheck{Base: base, Head: head, Kind: s.Kind, Before: s.Before, After: s.After}
}
