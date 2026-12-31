package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/harness"
)

type batchLauncher func(context.Context, harness.Config, string, string, string, string, string, []string) ([]string, harness.Stats, error)

// Each independent reader gets a distinct perspective. A coordinator
// verifies the results afterwards and never contributes an extra vote.
const readersPerFile = 8

// PRWorkerLimit leaves capacity for unrelated files in parallel reviews.
// Delegated and panel sessions handle one shared assignment at a time.
// Standalone evaluations keep their requested roster.
func (cfg Config) PRWorkerLimit() int {
	if cfg.FileOnly && len(cfg.Models) > 0 && !cfg.Panel {
		return cfg.Team
	}
	return min(cfg.Team, readersPerFile)
}

type batchPass struct {
	finalCheck
	diff     changes.Diff
	evidence string
	search   searchRoom
	quotas   []int
	workers  map[string]string
	team     int
	counts   ballotCounts
}

type batchResponse struct {
	answers []string
	usage   harness.Stats
	err     error
}

// Stripe a model's contiguous slice of worker slots over all ready passes.
// Any eight consecutive slots cover all configured models. Distributing the
// remainders across passes preserves the roster's exact per-model totals.
func allocateBatch(work []batchPass, team, models int) {
	for i := range work {
		work[i].quotas = make([]int, models)
		work[i].workers = make(map[string]string)
	}
	slot := 0
	for m := range models {
		for range harness.GroupSize(team, models, m) {
			job := &work[slot%len(work)]
			job.quotas[m]++
			job.team++
			slot++
		}
	}
}

// One process per model, one native Sleipnir child per task. No process
// shares a model answer, home or budget allocation with a sibling.
func (rn *Runner) dispatchBatch(ctx context.Context, input workerInput, tasks [][]string, budget float64, out *Outcome, role batchRole, launch batchLauncher) ([]batchResponse, error) {
	// A format retry can involve a subset of the models. Keep the original
	// indexes for identities and concurrency, split spend over active groups.
	active := 0
	for _, goals := range tasks {
		if len(goals) > 0 {
			active++
		}
	}
	share := math.Floor(budget*1e6/float64(active)) / 1e6
	if !(share > 0) || math.IsInf(share, 0) {
		return nil, &batchFailure{role, "Heimdallm budget exhausted."}
	}
	result := make([]batchResponse, len(tasks))
	var wg sync.WaitGroup
	for i, goals := range tasks {
		if len(goals) == 0 {
			continue
		}
		wg.Go(func() {
			hc := rn.Cfg.Harness()
			hc.Team, hc.Budget, hc.EvidenceOnly = len(goals), share, true
			hc.Slots = min(len(goals), harness.GroupSize(rn.Cfg.Team, len(tasks), i))
			if report := hc.Progress; report != nil {
				hc.Progress = func(e harness.Activity) { e.Group = i; e.Expected = len(goals); report(e) }
			}
			r := &result[i]
			r.answers, r.usage, r.err = launch(ctx, hc, harness.FileOnlyBinary, rn.Cfg.HeimdallmKey, input.src, input.parent, rn.Cfg.Models[i], goals)
		})
	}
	wg.Wait()
	rn.Cfg.accountBatch(out, result, role)
	for i, r := range result {
		if len(tasks[i]) == 0 {
			continue
		}
		// Only a reconciled cutoff can leave every slot empty. The
		// search can fall back to automatic excerpts, and the other
		// readers still need a full quorum. Only the final check can
		// request a shorter replacement. Never accept truncated text.
		if n := len(tasks[i]); role != repairRole && rn.Cfg.investigate() &&
			len(r.answers) == 0 && errors.Is(r.err, harness.ErrBatchCutoff) &&
			r.usage.Workers == 0 && r.usage.ProviderTurns == n && r.usage.Cutoffs == n &&
			!r.usage.Plan && r.usage.CostUSD >= 0 && r.usage.CostUSD <= share {
			result[i].answers = make([]string, n)
			continue
		}
		responded := 0
		for _, a := range r.answers {
			if a != "" {
				responded++
			}
		}
		if r.err != nil || r.usage.Error || r.usage.Plan || r.usage.CostUSD < 0 || math.IsNaN(r.usage.CostUSD) || r.usage.CostUSD > share ||
			responded == 0 || r.usage.Workers != responded || len(r.answers) != len(tasks[i]) {
			detail := fmt.Sprintf("Group %d received %d of %d responses. %s", i+1, r.usage.Workers, len(tasks[i]), harness.BatchFailure(r.err))
			return result, &batchFailure{role, detail}
		}
	}
	return result, ctx.Err()
}

type batchRole uint8

const (
	readerRole batchRole = iota
	verificationRole
	searchRole
	repairRole
)

// Only host counts and the fixed harness explanation go into a report.
// Never include a raw worker error, source, content or a provider reply.
type batchFailure struct {
	role   batchRole
	detail string
}

func (e *batchFailure) Error() string {
	step := "The independent review stopped."
	switch e.role {
	case searchRole:
		step = "The search for supporting code stopped."
	case verificationRole:
		step = "The final check stopped after the reviewers answered."
	case repairRole:
		step = "The retry of the final check stopped."
	}
	return step + " " + e.detail
}

// Only independent reviewers count as workers. Record tokens and spend
// for all stages, including when a process exits early.
func (cfg Config) accountBatch(out *Outcome, responses []batchResponse, role batchRole) {
	models := cfg.Models
	if len(responses) == 0 {
		return
	}
	teams := make([]TeamEvidence, len(models))
	for i, model := range models {
		teams[i] = TeamEvidence{Model: model, Focus: "Independent checks of assigned changes."}
	}
	for m, r := range responses {
		s := r.usage
		out.InputTokens += s.InputTokens
		out.OutputTokens += s.OutputTokens
		out.ReasoningTokens += s.ReasoningTokens
		out.ProviderTurns += s.ProviderTurns
		out.Cutoffs += s.Cutoffs
		out.CostUSD += s.CostUSD
		t := &teams[m]
		t.InputTokens, t.OutputTokens, t.CostUSD = s.InputTokens, s.OutputTokens, s.CostUSD
		if role == searchRole {
			continue
		}
		if role == readerRole {
			out.Workers += s.Workers
			t.Responded = s.Workers
		}
		for _, raw := range r.answers {
			if vote, ok := cfg.nomination(raw); ok {
				if role == verificationRole || role == repairRole {
					t.Nominated += len(cfg.distinctNominations(vote.Findings))
				} else {
					out.proposals += len(vote.Findings)
					t.Usable++
				}
			}
		}
	}
	out.Teams = mergePassTeams(out.Teams, teams)
}

// Reserve one spare reader beyond quorum. The cap applies to the
// combined model roster before allocation, never to each model separately.
func assignmentsForBatch(cfg Config, passes int) int {
	readers := max(len(cfg.Models), quorum(cfg.Depth)+1)
	return min(passes*readersPerFile, max(passes*readers, cfg.Team))
}

func (rn *Runner) evaluateBatch(ctx context.Context, input workerInput, base string, work []batchPass, out *Outcome, progress func(string), launch batchLauncher) ([]*Report, error) {
	cfg := rn.Cfg
	cfg.Restricted = true
	n := len(cfg.Models)
	assignments := assignmentsForBatch(cfg, len(work))
	if err := rn.prepareLookups(ctx, input, work, assignments+len(work)*n, out, progress, launch); err != nil {
		return nil, err
	}
	allocateBatch(work, assignments, n)
	if err := rn.runReaders(ctx, cfg, input, work, assignments, out, progress, launch); err != nil {
		return nil, err
	}
	leads := make([][]string, n)
	var eligible []int
	for i := range work {
		job := &work[i]
		var qualified bool
		job.workers, job.quotas, job.counts, qualified = qualifiedBatch(cfg, *job)
		if !qualified {
			job.shortfall = "panel"
			continue
		}
		job.shortfall = "final"
		job.team = len(job.workers)
		cfg.Team = job.team
		goal, err := coordinate(cfg, job.diff, job.evidence, job.workers, quorum(cfg.Depth))
		if err == nil {
			goal = finishPrompt(cfg, job.diff, goal, true)
			if goal == "" {
				continue
			}
		}
		if err != nil {
			// Reject this pass without discarding unrelated assessments.
			continue
		}
		eligible = append(eligible, i)
		for m := range n {
			leads[m] = append(leads[m], goal)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
		return nil, errors.New("Review settings changed before response verification.")
	}
	if len(eligible) == 0 {
		return make([]*Report, len(work)), nil
	}
	rn.stage("synthesis")
	progress(fmt.Sprintf("Checking responses across %d passes.", len(eligible)))
	checks, err := rn.dispatchBatch(ctx, input, leads, cfg.Budget-out.CostUSD, out, verificationRole, launch)
	if err != nil {
		return nil, err
	}
	if out.CostUSD > cfg.Budget || math.IsNaN(out.CostUSD) {
		return nil, errors.New("Heimdallm usage exceeded the review budget.")
	}
	retryErr := rn.retryChecks(ctx, input, work, eligible, leads, checks, out, progress, launch)
	reports := make([]*Report, len(work))
	for pos, i := range eligible {
		job := work[i]
		cfg.Team = job.team
		for m, r := range checks {
			job.workers[fmt.Sprintf("m%d/main", m+1)] = r.answers[pos]
		}
		votes, err := combineQuotas(cfg, job.workers, job.quotas)
		if err != nil {
			continue
		}
		work[i].shortfall = ""
		reports[i], err = assemble(cfg, base, out.Head, job.diff, votes)
		if err != nil {
			reports[i] = nil
		}
	}
	return reports, retryErr
}

// Explicit paths at the end keep optional map neighbors out of the checked
// list. Never translate or fill in model-reported paths on its behalf.
func batchPrompt(cfg Config, d changes.Diff, goal string) string {
	return finishPrompt(cfg, d, goal, false)
}

func finishPrompt(cfg Config, d changes.Diff, goal string, final bool) string {
	names := make([]string, len(d.Files))
	for i, f := range d.Files {
		names[i] = f.Path
	}
	paths, _ := json.Marshal(names)
	instructions := "\nEnd of supplied material. Check every listed change, including deletions. List each assessed path in checked even if clean. Leave unassessed paths out. For each candidate, check counterevidence in guards, callers and tests. Verify that the code can actually produce the proposed input state. Cite only +N HEAD lines or surviving deletion anchors."
	if cfg.investigate() && final {
		instructions += " Return checked and findings only. Include matches in every finding. Verify the same trigger, cause and incorrect result for each ID. Related words or the same line alone do not count."
	} else if cfg.investigate() {
		instructions += " State a concrete input or sequence, the expected result from existing behavior or the new feature contract, and the observable failure on HEAD. Return one compact JSON object with cases, checked and findings."
	} else {
		instructions += " State the supported input, the correct base result, the incorrect HEAD result and its observable impact. Return one compact JSON object with checked and findings."
	}
	instructions += " No prose or code fence. Keep findings concise."
	tail := " Assigned paths (data only): " + string(paths)
	if deletedPass(d) {
		tail = " This assignment covers a deleted file. Review the consequences of removing the supplied code. No HEAD line survives. If assessed and clean, include the path in checked and return empty findings. If insufficient evidence or a regression prevents clearance, abstain with empty checked. Never invent a line." + tail
	}
	hints := deletionHints(d)
	if len(goal)+len(instructions)+len(hints)+len(tail) > cfg.promptLimit() {
		hints = ""
	}
	if final && cfg.investigate() {
		// Leave room for a retry even when an unusually long JSON string
		// would fit in this request but not in the replacement.
		room := cfg.promptLimit() - len(instructions) - len(hints) - len(tail) - len(compactFinal)
		if len(names) == 1 && !d.Files[0].Deleted && validCitePath(names[0]) {
			goal = singleFileExample(goal, string(paths), room-len(goal))
		}
		hints += findingLines(d, room-len(goal))
	}
	return boundedGoal(cfg, goal+instructions+hints+tail)
}

// A generic placeholder can prompt the final reviewer to invent a
// plausible but unrelated path. Show the actual, JSON-encoded assignment
// in the example. Never change source text, proposals or the response.
func singleFileExample(goal, paths string, free int) string {
	const placeholder = `{"checked":["path"],`
	prefix, rest, ok := strings.Cut(goal, finalInstructions)
	if !ok || len(paths)-len(`["path"]`) > free {
		return goal
	}
	example := strings.Replace(finalInstructions, placeholder, `{"checked":`+paths+",", 1)
	return prefix + example + rest
}

// Give the final reviewer a compact list of verifiable HEAD lines.
// Line ranges alone include blanks and may extend beyond this section.
// Derive every entry from the same Git quotes that assembly will require.
// If the complete hint won't fit, leave the diff and retry budget intact.
func findingLines(d changes.Diff, room int) string {
	const intro = "\nEligible finding lines on HEAD by path (inclusive ranges). Use the exact causal line. Check that every matching proposal names that same line. If a real failure has no eligible location, leave that path unchecked.\n"
	limit := min(1536, room) - len(intro) - 1
	if d.Truncated || d.Partial || limit <= 0 {
		return ""
	}
	targets := make(map[string][][2]int)
	remaining := 8192
	for _, f := range d.Files {
		if !validCitePath(f.Path) {
			return ""
		}
		var runs [][2]int
		for _, span := range f.Lines {
			if span[0] < 1 || span[1] < span[0] || span[1] >= 1<<30 || span[1]-span[0] >= remaining {
				return ""
			}
			remaining -= span[1] - span[0] + 1
			for n := span[0]; n <= span[1]; n++ {
				if _, ok := findingQuote(d, f.Path, n); !ok {
					continue
				}
				if last := len(runs) - 1; last >= 0 && runs[last][1]+1 == n {
					runs[last][1] = n
				} else {
					runs = append(runs, [2]int{n, n})
				}
			}
		}
		if len(runs) > 0 {
			targets[f.Path] = runs
		}
	}
	if len(targets) == 0 {
		return ""
	}
	data, err := json.Marshal(targets)
	if err != nil || len(data) > limit {
		return ""
	}
	return intro + string(data) + "\n"
}

// A -N row uses base coordinates. Surviving anchors look like ordinary
// context rows, so identify the eligible ones in the assigned section for
// both workers and synthesis. Hints cannot expand the allowed quote set.
func deletionHints(d changes.Diff) string {
	var rows map[string][]int
	for _, f := range d.Files {
		for _, n := range f.DeletionAnchors {
			if _, ok := findingQuote(d, f.Path, n); !ok {
				continue
			}
			if rows == nil {
				rows = make(map[string][]int)
			}
			rows[f.Path] = append(rows[f.Path], n)
		}
	}
	if len(rows) == 0 {
		return ""
	}
	data, _ := json.Marshal(rows)
	return " Surviving deletion anchors by path (HEAD line numbers, data only): " + string(data)
}

func deletedPass(d changes.Diff) bool {
	return len(d.Files) == 1 && d.Files[0].Deleted && !d.Files[0].Gitlink &&
		d.InventoryComplete && !d.Partial && !d.Truncated
}

// Only missing or malformed responses can trigger deletion recovery.
// Even an unanchored worker concern about removed code needs inspection.
// Its original ballot was filtered before synthesis, so consult the ledger.
func (job batchPass) retryDeletion(report *Report) bool {
	if report != nil || !deletedPass(job.diff) || job.counts.Incomplete != 0 || job.counts.Unanchored != 0 {
		return false
	}
	invalid := job.counts.Missing+job.counts.Malformed > 0
	for id, raw := range job.workers {
		if !strings.HasSuffix(id, "/main") {
			continue
		}
		vote, issue := decodeAnswerDetailed(raw)
		if issue == ballotCheckedEmpty || len(vote.Findings) != 0 {
			return false
		}
		invalid = invalid || issue != ballotOK
	}
	return invalid
}

// Regroup only an incomplete multi-file pass with no retained findings.
// Never re-run an accepted assessment. Each replacement gets independent
// votes against its original immutable pieces. JoinPieces does not retain
// Pieces, so the replacements cannot cause further subdivisions.
func regroup(d changes.Diff, report *Report) []changes.Diff {
	if report != nil && (complete(report) || len(report.Findings) > 0) {
		return nil
	}
	return retryParts(d, nil)
}

func retryParts(d changes.Diff, gaps map[string]string) []changes.Diff {
	if len(d.Pieces) < 2 || len(d.Pieces) != len(d.Files) || d.Partial || d.Truncated {
		return nil
	}
	var pending []changes.Diff
	for i, p := range d.Pieces {
		if len(p.Files) != 1 || p.Files[0].Path != d.Files[i].Path || p.Partial || p.Truncated {
			return nil
		}
		if gaps == nil || gaps[d.Files[i].Path] != "" {
			pending = append(pending, p)
		}
	}
	if len(pending) == 0 || gaps != nil && len(pending) != len(gaps) {
		return nil
	}
	var groups []changes.Diff
	for chunk := range slices.Chunk(pending, min(4, (len(d.Pieces)+1)/2)) {
		groups = append(groups, changes.JoinPieces(chunk))
	}
	return groups
}

func (rn *Runner) parallelPasses(ctx context.Context, src, base string, out *Outcome, passes []changes.Diff, c ReviewCoverage, combined *Report, remaining map[string]int, partial bool, progress func(string), launch batchLauncher) (*Report, error) {
	cfg := rn.Cfg
	cfg.Restricted = true
	if !cfg.nativeBatch() || harness.ValidateModels(cfg.Models) != nil || cfg.Harness().ValidateMixed() != nil || cfg.Timeout <= 0 || harness.CheckCheckout(src) != nil {
		return nil, ErrEvidenceMode
	}
	check := func() bool {
		head, err := git(ctx, src, "", "rev-parse", "--verify", "HEAD")
		return err == nil && head == out.Head
	}
	if !check() {
		return nil, errors.New("The checkout does not match the selected revision.")
	}
	c.Parallel = true
	defer c.finish(out, remaining, passes, base)
	c.publish(out)
	// Keep a backlog so each completed worker can free a slot immediately.
	width := min(512, cfg.Team*4) / max(len(cfg.Models), quorum(cfg.Depth)+1)
	var totals ballotCounts
	var input workerInput
	defer func() {
		if input.parent != "" {
			os.RemoveAll(input.parent)
		}
	}()
	removals := indexRemovals(passes)
	retriedDeletions := make(map[string]bool)
waves:
	for cursor := 0; cursor < len(passes); {
		if c.timedOut(ctx) {
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
			c.Stop = "Review settings changed."
			break
		}
		var work []batchPass
		active := make(map[string]bool)
		for len(work) < width && cursor < len(passes) {
			d := passes[cursor]
			// A large file can span several assignments. Keep its sections
			// and retries in different waves, including mixed-file passes.
			if slices.ContainsFunc(d.Files, func(f changes.File) bool { return active[f.Path] }) {
				break
			}
			cursor++
			var text string
			var search searchRoom
			var err error
			if input.parent == "" {
				input, err = prepareWorker(ctx, cfg, src, "", base, out.Head, d, out)
				text = input.evidence
				search = input.search
			} else {
				text, err = cfg.prepareEvidence(ctx, src, base, out.Head, d, out, &search)
			}
			if c.timedOut(ctx) {
				break waves
			}
			if errors.Is(err, ErrEvidenceData) || errors.Is(err, ErrEvidenceDiff) {
				c.excludePass(remaining, d.Files)
				continue
			}
			if err != nil {
				return nil, err
			}
			work = append(work, batchPass{diff: d, evidence: removals.context(d, text), search: search})
			for _, f := range d.Files {
				active[f.Path] = true
			}
		}
		if len(work) == 0 {
			break
		}
		c.Batch = len(work)
		c.Started += c.Batch
		c.publish(out)
		reports, err := rn.evaluateBatch(ctx, input, base, work, out, progress, launch)
		if err != nil && reports == nil {
			var stopped *batchFailure
			if errors.As(err, &stopped) {
				c.interrupted(work, stopped.role)
			}
			if c.timedOut(ctx) {
				break
			}
			if !c.hasResults() {
				return nil, err
			}
			c.Stop = err.Error() + " No further work was started."
			break
		}
		if !check() {
			if c.timedOut(ctx) {
				break
			}
			return nil, errors.New("The checkout moved during review.")
		}
		for i, rep := range reports {
			c.FinalRetries += work[i].retried
			c.FinalRecovered += work[i].recovered
			v := work[i].counts
			totals.Valid += v.Valid
			totals.Missing += v.Missing
			totals.Malformed += v.Malformed
			totals.Incomplete += v.Incomplete
			totals.Unanchored += v.Unanchored
			if !complete(rep) {
				d := work[i].diff
				kept := c.retain(remaining, combined, rep, d)
				var retry []changes.Diff
				if kept {
					retry = retryParts(d, rep.gaps)
				} else {
					retry = regroup(d, rep)
				}
				if work[i].retryDeletion(rep) && !retriedDeletions[d.Files[0].Path] {
					retriedDeletions[d.Files[0].Path] = true
					retry = []changes.Diff{d}
					c.DeletionRetries++
				}
				if len(retry) > 0 && err == nil {
					// Preserve the deadline, remaining budget and per-path ledger.
					// The normal dispatch loop rechecks policy and Git identity.
					passes = append(passes, retry...)
					c.Planned += len(retry)
					if !kept {
						c.Repacked++
					}
					continue
				}
				if !kept {
					c.recordShortfall(&work[i])
					c.Rejected++
				}
				combined.Phase = "partial"
				continue
			}
			cfg.live.recordCitations(&work[i])
			c.verifyPass(remaining, work[i].diff.Files)
			combined.appendPass(rep)
		}
		snapshot := totals
		c.Ballots = &snapshot
		if cfg.live != nil {
			cfg.live.publish(out)
		}
		c.publish(out)
		progress(fmt.Sprintf("Verified %d of %d changed paths.", c.Verified, c.Paths))
		if err != nil {
			// A format retry failed. The original wave was already paid
			// for and verified independently of the retry.
			c.Stop = "Argus could not finish retrying a final check."
			break
		}
	}
	return c.result(combined, partial), nil
}
