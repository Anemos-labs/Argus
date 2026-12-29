package review

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Config contains deployment settings and the effective project policy for
// one review. Neither repository content nor a webhook can set these values.
type Config struct {
	FileOnly                                   bool
	RelatedPaths                               []string
	Panel                                      bool
	Gate, HeimdallmKey                         string
	Models                                     []string
	Rules                                      []policy.Rule
	Work, CacheDir, Sleipnir, ChatGPTFile, Bot string
	Team                                       int
	Depth, Image                               string
	Budget                                     float64
	Timeout                                    time.Duration
}

func (c Config) Harness() harness.Config {
	return harness.Config{FileOnly: c.FileOnly, Team: c.Team, Depth: c.Depth, Image: c.Image, Budget: c.Budget}
}

// Outcome contains only bounded summaries for the administrator. Raw prompts,
// traces, command output and credentials never go into the job history.
type Outcome struct {
	CostUSD        float64          `json:"costUsd"`
	GateConclusion string           `json:"gateConclusion,omitempty"`
	PolicyFailures []policy.Failure `json:"policyFailures"`

	Status         string          `json:"status"`
	Message        string          `json:"message"`
	Head           string          `json:"head"`
	Base           string          `json:"base"`
	Map            *codemap.Report `json:"map"`
	Memory         memory.Result   `json:"memory"`
	Teams          []TeamEvidence  `json:"teams,omitempty"`
	Unresolved     int             `json:"unresolved"`
	UnresolvedHigh int             `json:"unresolvedHigh"`
	Findings       []Summary       `json:"findings"`
	Workers        int             `json:"workers"`
	InputTokens    int             `json:"inputTokens"`
	OutputTokens   int             `json:"outputTokens"`
	Posted         int             `json:"posted"`
}

type Summary struct {
	Confirms         int      `json:"confirms"`
	SupportingModels []string `json:"supportingModels"`
	Severity         string   `json:"severity"`
	Category         string   `json:"category"`
	Title            string   `json:"title"`
	Path             string   `json:"path"`
	Line             int      `json:"line"`
}

type Runner struct {
	App      *github.App
	Cfg      Config
	Log      *slog.Logger
	Memory   *memory.Store
	Progress func(Outcome)
	// PolicyCurrent rechecks the snapshot used for this job, without holding
	// a service lock while checking out data or contacting providers.
	PolicyCurrent func() bool
}

// Run handles either a signed pull request or a trusted default-branch index
// refresh (Number == 0). Every failure has an explicit non-clean outcome.
func (rn *Runner) Run(parent context.Context, j webhook.Job) (out Outcome) {
	ctx, cancel := context.WithTimeout(parent, rn.Cfg.Timeout)
	defer cancel()
	out = Outcome{Status: "running", Head: j.Head, Findings: []Summary{}}
	defer func() { out.Memory = out.Memory.Summary() }()
	progress := func(msg string) {
		out.Message = msg
		if rn.Progress != nil {
			summary := out
			summary.Memory = summary.Memory.Summary()
			rn.Progress(summary)
		}
	}
	finish := func(status, msg string) Outcome {
		out.Status, out.Message = status, msg
		return out
	}
	fail := func(msg string) Outcome { return finish("failed", msg) }
	var gh *github.Client
	var walk int64
	var report *Report
	var check *github.Client
	var checkID int64
	defer func() {
		if checkID == 0 {
			return
		}
		finishCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		conclusion, summary := gateResult(rn.Cfg.Gate, out)
		if check.FinishCheck(finishCtx, j.Repo, checkID, conclusion, summary) != nil {
			out.Status = "failed"
			out.Message = "GitHub could not finalize the required check. Review the current revision again."
			return
		}
		out.GateConclusion = conclusion
	}()
	defer func() {
		if ctx.Err() != nil && out.Status != "completed" {
			if parent.Err() != nil {
				out = finish("canceled", "The review was canceled or superseded.")
			} else {
				out = finish("partial", "The job reached its time limit. Coverage is incomplete.")
			}
		}
		if walk != 0 && out.Status != "completed" {
			notify, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			rn.update(notify, gh, j, walk, nil, fmt.Sprintf("Review of %s stopped. %s", short(out.Head), out.Message))
		}
	}()
	if j.Installation < 1 || j.RepositoryID < 1 || !github.ValidRepo(j.Repo) || j.Number < 0 || rn.App == nil {
		return fail("Invalid installation or project.")
	}
	var err error
	if j.Number == 0 {
		gh, err = rn.App.ReadOnlyClientFor(ctx, j.Installation, j.Repo)
	} else {
		gh, err = rn.App.ClientFor(ctx, j.Installation, j.Repo)
	}
	if err != nil {
		return fail("Could not obtain a repository-scoped GitHub credential.")
	}
	repo, err := gh.Repository(ctx, j.Repo)
	if err != nil || repo.ID != j.RepositoryID || repo.Disabled || repo.Archived {
		return fail("Project identity or access changed. Refresh the GitHub installation.")
	}
	trusted, err := gh.BranchSHA(ctx, j.Repo, repo.DefaultBranch)
	if err != nil {
		return fail("Could not read the default branch.")
	}
	out.Base = trusted
	var pr *github.PullRequest
	if j.Number != 0 {
		pr, err = gh.PR(ctx, j.Repo, j.Number)
		if err != nil || pr.Base.Repo.ID != j.RepositoryID {
			return fail("Could not verify this pull request.")
		}
		if pr.State != "open" || (pr.Draft && j.Reason != "command" && j.Reason != "manual") {
			return finish("skipped", "The pull request is closed or a draft.")
		}
		out.Head, out.Base = pr.Head.SHA, pr.Base.SHA
		if rn.Cfg.Gate != "" && rn.Cfg.Gate != "off" {
			check, err = rn.App.ChecksClientFor(ctx, j.Installation, j.Repo)
			if err == nil {
				checkID, err = check.StartCheck(ctx, j.Repo, pr.Head.SHA)
			}
			if err != nil || checkID == 0 {
				return fail("Could not start the required check. Verify Checks write permission.")
			}
		}
		if j.CommentID != 0 {
			_ = gh.React(ctx, j.Repo, j.CommentID, "eyes")
		}
		walk = rn.walkthrough(ctx, gh, j, nil, fmt.Sprintf("Reviewing %s with %d agents at %s depth.", short(pr.Head.SHA), rn.Cfg.Team, rn.Cfg.Depth))
	} else {
		out.Head = trusted
	}
	progress("Fetching and verifying Git revisions.")
	dir, err := os.MkdirTemp(rn.Cfg.Work, "job-")
	if err != nil {
		return fail("The private workspace is unavailable.")
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "src")
	token, err := gh.FetchToken(ctx)
	if err != nil {
		return fail("The read-only checkout credential is unavailable.")
	}
	mergeBase, err := checkout(ctx, token, j.Repo, repo.DefaultBranch, trusted, src, pr)
	if err != nil {
		return fail("The checkout could not be verified. The branch may have moved.")
	}
	progress("Mapping dependencies and checking memory against the default branch.")
	// Only default-branch objects can establish memory evidence. Project access
	// is bound to stable installation and repository IDs as well as full name.
	if current, e := gh.BranchSHA(ctx, j.Repo, repo.DefaultBranch); e != nil || current != trusted {
		return finish("skipped", "The default branch changed during checkout. Refresh the map.")
	}
	scope := memory.Scope{Installation: j.Installation, RepositoryID: j.RepositoryID, Repo: j.Repo}
	req := codemap.Request{Dir: src, CacheDir: rn.Cfg.CacheDir, RepositoryID: j.RepositoryID, Repo: j.Repo, Installation: j.Installation, Base: trusted}
	if pr != nil {
		// Keep the default branch's reusable index separate from other targets.
		req.Base, req.Head, req.MergeBase = pr.Base.SHA, pr.Head.SHA, mergeBase
		if pr.Base.Ref != repo.DefaultBranch {
			req.CacheDir = filepath.Join(dir, "target-cache")
		}
	}
	mapping, err := codemap.Analyze(ctx, req)
	if err != nil {
		return fail("Could not build a verified dependency map.")
	}
	out.Map = &mapping
	if rn.Memory != nil {
		focus := append(append([]string(nil), mapping.ChangedPaths...), mapping.ImpactedPaths...)
		out.Memory, err = rn.Memory.ValidateFor(ctx, scope, src, trusted, focus)
		if err != nil {
			return fail("Project memory could not be verified. No stale context was used.")
		}
		if pr != nil && pr.Base.Ref != repo.DefaultBranch {
			out.Memory.Context = ""
			out.Memory.Included, out.Memory.FocusedIncluded = 0, 0
		}
	}
	if pr == nil {
		if mapping.Partial {
			return finish("partial", "Map refreshed with limited coverage. Check skipped files.")
		}
		return finish("completed", "Default branch indexed and memory revalidated.")
	}
	if len(rn.Cfg.Rules) > 0 {
		diff, e := changes.Read(ctx, src, mergeBase, pr.Head.SHA)
		if e != nil || diff.Partial {
			return finish("partial", "Could not check the complete set of files against the required project rules.")
		}
		var all, evidence []string
		for _, f := range diff.Files {
			all = append(all, f.Path)
			if f.Evidence {
				evidence = append(evidence, f.Path)
			}
		}
		out.PolicyFailures = policy.EvaluateWithEvidence(rn.Cfg.Rules, all, evidence)
	}
	progress("Reviewing the change and its callers with Sleipnir.")
	report, err = rn.scan(ctx, src, dir, pr, mergeBase, &out)
	if err != nil {
		return fail(err.Error())
	}
	if !complete(report) {
		return finish("partial", "The review did not finish all required checks. Nothing was published.")
	}
	items, withheld := report.actionable()
	progress("Rechecking the pull request before posting.")
	latest, err := gh.PR(ctx, j.Repo, j.Number)
	if err != nil {
		return fail("Could not confirm the pull request is still current.")
	}
	if !sameRevision(pr, latest) {
		return finish("skipped", "The pull request changed. Stale results were withheld.")
	}
	if out.Memory.Included > 0 {
		currentRepo, e := gh.Repository(ctx, j.Repo)
		if e != nil {
			return fail("Could not recheck the project before publishing.")
		}
		if currentRepo.ID != repo.ID || currentRepo.DefaultBranch != repo.DefaultBranch || currentRepo.Archived || currentRepo.Disabled {
			return finish("skipped", "Project access or the default branch changed. Refresh the project and review again.")
		}
		target, e := gh.BranchSHA(ctx, j.Repo, currentRepo.DefaultBranch)
		if e != nil {
			return fail("Could not recheck the default branch before publishing.")
		}
		valid, e := rn.Memory.Current(scope, target, out.Memory)
		if e != nil {
			return fail("Could not recheck the memory used by this review.")
		}
		if !valid {
			return finish("skipped", "The default revision or the memory used in this review changed. Review again.")
		}
	}
	if rn.PolicyCurrent != nil && !rn.PolicyCurrent() {
		return finish("skipped", "Review policy changed. Run again under the current settings.")
	}
	// Only attach finding summaries after the final revision and note checks.
	// Progress callbacks may still retain a previous outcome with the same
	// slice. Copy before filling the model contribution counters.
	out.Teams = append([]TeamEvidence(nil), out.Teams...)
	out.Unresolved = report.Counts.Unproven
	for _, f := range report.Unproven() {
		if f.Severity == "high" || f.Severity == "critical" {
			out.UnresolvedHigh++
		}
	}
	for _, f := range items {
		if len(out.Findings) >= 100 {
			break
		}
		at := f.at()
		out.Findings = append(out.Findings, Summary{Confirms: f.Confirms, SupportingModels: out.supportingModels(f), Severity: bound(f.Severity, 24), Category: bound(f.Category, 96), Title: bound(f.Title, 240), Path: bound(at.File, 320), Line: at.Line})
	}
	out.Posted, err = rn.post(ctx, gh, latest, report)
	if err != nil {
		return fail("GitHub did not accept the review. Check permissions and retry.")
	}
	state := ""
	if len(out.PolicyFailures) > 0 {
		state = fmt.Sprintf("%d required project rules need attention. See Argus for details.", len(out.PolicyFailures))
	}
	if !rn.update(ctx, gh, j, walk, report, state) {
		return fail("Could not publish the final walkthrough.")
	}
	if j.CommentID != 0 {
		_ = gh.React(ctx, j.Repo, j.CommentID, "rocket")
	}
	if withheld > 0 {
		walk = 0
		return finish("partial", fmt.Sprintf("%d findings posted. %d lacked sufficient publication evidence.", out.Posted, withheld))
	}
	if len(out.PolicyFailures) > 0 {
		return finish("completed", fmt.Sprintf("%d project rules require attention. %d new findings posted.", len(out.PolicyFailures), out.Posted))
	}
	return finish("completed", fmt.Sprintf("Review complete. %d new findings posted.", out.Posted))
}

func bound(s string, n int) string {
	if sensitive.MatchString(s) {
		return "Sensitive text omitted"
	}
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func sameRevision(before, after *github.PullRequest) bool {
	return before != nil && after != nil && after.State == "open" && before.Draft == after.Draft && before.Number == after.Number &&
		before.Head.SHA == after.Head.SHA && before.Base.SHA == after.Base.SHA && before.Base.Ref == after.Base.Ref &&
		before.Base.Repo.ID == after.Base.Repo.ID && strings.EqualFold(before.Base.Repo.FullName, after.Base.Repo.FullName)
}

func complete(r *Report) bool {
	return r != nil && r.Phase == "done" && r.Counts.Shards > 0 && r.Counts.Mapped >= r.Counts.Shards && r.Counts.Hunted >= r.Counts.Shards && r.Counts.Open == 0
}

func (rn *Runner) scan(ctx context.Context, src, dir string, pr *github.PullRequest, mergeBase string, out *Outcome) (*Report, error) {
	hints := out.Map.Context(12288) + "\n" + out.Memory.Context
	cfg := rn.Cfg
	cfg.RelatedPaths = out.Map.ImpactedPaths
	report, stats, err := assess(ctx, cfg, src, dir, mergeBase, pr.Head.SHA, hints, out)
	out.Workers, out.InputTokens, out.OutputTokens, out.CostUSD = stats.Workers, stats.InputTokens, stats.OutputTokens, stats.CostUSD
	return report, err
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	q := p[:min(len(p), l.n)]
	l.n -= len(q)
	if _, err := l.w.Write(q); err != nil {
		return 0, err
	}
	return len(p), nil
}
