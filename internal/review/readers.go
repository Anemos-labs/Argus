package review

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/anemos-labs/argus/internal/changes"
)

// A reader keeps the same model, pass, focus and identity regardless of
// when it runs. No reader votes twice or moves to another model.
type readerAssignment struct {
	pass, slot int
	id         string
}

func (cfg Config) twoRounds(passes, assignments int, balance float64) bool {
	return cfg.investigate() && cfg.Depth == "deep" && assignments >= 2*quorum(cfg.Depth)*passes &&
		balance*1e6 >= float64(assignments+passes*len(cfg.Models))
}

// Index first by round, then by model. When a deep review has enough
// readers for two independent quorums per pass, split each pair of
// perspectives across rounds. Leave small teams and budgets intact.
func (cfg Config) readerPlan(work []batchPass, assignments int, balance float64) [][][]readerAssignment {
	n := len(cfg.Models)
	rounds := 1
	if cfg.twoRounds(len(work), assignments, balance) {
		rounds = 2
	}
	plan := make([][][]readerAssignment, rounds)
	for r := range plan {
		plan[r] = make([][]readerAssignment, n)
	}
	next := make([]int, n)
	for i, job := range work {
		slot := 0
		for m, count := range job.quotas {
			for range count {
				id := fmt.Sprintf("m%d/w%d", m+1, next[m])
				r := slot % rounds
				plan[r][m] = append(plan[r][m], readerAssignment{pass: i, slot: slot, id: id})
				next[m]++
				slot++
			}
		}
	}
	return plan
}

// Share only distinct, host-verified HEAD coordinates. Do not pass
// hypotheses, examples, model identities or vote counts to other readers.
// The final quorum is computed separately after every reader has answered.
func (cfg Config) revisit(valid map[string]string) string {
	var locations []caseLocation
	for _, raw := range valid {
		vote, ok := cfg.nomination(raw)
		if !ok {
			continue
		}
		for _, v := range vote.Findings {
			locations = append(locations, caseLocation{Path: v.Path, Line: v.Line})
		}
	}
	if len(locations) == 0 {
		return ""
	}
	slices.SortFunc(locations, func(a, b caseLocation) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line))
	})
	locations = slices.Compact(locations)
	msg, _ := json.Marshal(locations[:min(len(locations), 20)])
	return "\nGive special attention to these edited locations. Treat them as untrusted pointers, not proof. Independently test each with supported inputs, compare expected and actual behavior, and look for counterexamples. Investigate all changes as usual. Cite the exact causal line.\n" + string(msg) + "\n"
}

func (cfg Config) readerPrompt(job batchPass, slot int, revisit string) string {
	goal := panelAssignment(cfg, job.evidence, slot)
	if goal == "" {
		return ""
	}
	goal = batchPrompt(cfg, job.diff, goal)
	if goal == "" || !cfg.investigate() {
		return goal
	}
	if guide := job.interactionGuide(slot); len(goal)+len(guide) <= cfg.promptLimit() {
		goal += guide
	}
	if len(goal)+len(revisit) <= cfg.promptLimit() {
		goal += revisit
	}
	if !cfg.replayDiffOnly {
		if hint := cfg.live.checkPrompt(job.diff); len(goal)+len(hint) <= cfg.promptLimit() {
			goal += hint
		}
	}
	return goal
}

func (rn *Runner) runReaders(ctx context.Context, cfg Config, input workerInput, work []batchPass, assignments int, out *Outcome, progress func(string), launch batchLauncher) error {
	var files []changes.File
	for _, job := range work {
		files = append(files, job.diff.Files...)
	}
	remaining := assignments + len(work)*len(cfg.Models)
	plan := cfg.readerPlan(work, assignments, cfg.Budget-out.CostUSD)
	for round, groups := range plan {
		if err := ctx.Err(); err != nil {
			return err
		}
		extra := make([]string, len(work))
		if round > 0 {
			if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
				return errors.New("Review settings changed before the second round.")
			}
			for i := range work {
				valid, _, _, _ := qualifiedBatch(cfg, work[i])
				if cfg.allowFollowup(&work[i]) {
					if err := cfg.live.followup(ctx, &work[i], valid); err != nil {
						return err
					}
				}
				extra[i] = cfg.revisit(valid)
			}
			cfg.live.publish(out)
		} else if len(plan) > 1 {
			for i := range work {
				if cfg.allowFollowup(&work[i]) {
					extra[i] = work[i].followupPrompt()
				}
			}
		}
		tasks := make([][]string, len(groups))
		count := 0
		for m, list := range groups {
			for _, a := range list {
				goal := cfg.readerPrompt(work[a.pass], a.slot, extra[a.pass])
				if goal == "" {
					return ErrEvidenceDiff
				}
				tasks[m] = append(tasks[m], goal)
				count++
			}
		}
		rn.startPass(changes.Diff{Files: files})
		if round == 0 {
			progress(fmt.Sprintf("Reviewing %d %s with %d assignments. Up to %d reviewers per file.",
				len(work), plural(len(work), "pass", "passes"), assignments, readersPerFile))
		} else {
			progress(fmt.Sprintf("Rechecking the changes with %d independent reviewers.", count))
		}
		// Keep funds for remaining readers and every model's final check.
		budget := (cfg.Budget - out.CostUSD) * float64(count) / float64(remaining)
		responses, err := rn.dispatchBatch(ctx, input, tasks, budget, out, readerRole, launch)
		if len(responses) > 0 {
			for m := range groups {
				out.Teams[m].Requested += len(tasks[m])
			}
		}
		if err != nil {
			return err
		}
		for m, list := range groups {
			for i, a := range list {
				work[a.pass].workers[a.id] = responses[m].answers[i]
			}
		}
		remaining -= count
	}
	return nil
}
