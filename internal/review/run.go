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
	"github.com/anemos-labs/argus/internal/supply"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Config contains deployment settings and the effective project policy for
// one review. Neither repository content nor a webhook can set these values.
type Config struct {
	// Built once for a live PR. Standalone evaluations keep their own
	// versioned input protocol and never inherit project notes.
	live          *reviewContext
	reviewLinks   codemap.ReviewLinks
	readDecisions func(context.Context, string, int) ([]github.ReviewDecision, error)
	readMerged    func(context.Context, map[string]bool) (mergedResult, error)
	// Experimental evaluation profiles. Only the trusted benchmark planner
	// selects them. Repository settings and webhook data cannot enable them.
	replayDiffOnly                             bool
	Calibrated, Balanced                       bool
	Restricted                                 bool
	FileOnly                                   bool
	EarlierCode                                bool
	DiscussionContext                          bool
	MergedDiscussions                          bool
	FixturePaths                               []string
	GitHubReports, ReportPrivate               bool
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
	// Activity is local to the running pass. Separate Sleipnir processes
	// may invoke it concurrently, so receivers must be fast and thread-safe.
	Activity func(harness.Activity) `json:"-"`
}

func (c Config) Harness() harness.Config {
	return harness.Config{FileOnly: c.FileOnly, EvidenceOnly: c.Restricted, Team: c.Team,
		Depth: c.Depth, Image: c.Image, Budget: c.Budget, Progress: c.Activity}
}

// GitHubThread links a saved finding to its root review comment. Replies
// are counted without storing any discussion text or identities.
type GitHubThread struct {
	Index    int    `json:"index"`
	URL      string `json:"url"`
	Resolved bool   `json:"resolved,omitempty"`
	Outdated bool   `json:"outdated,omitempty"`
	Replies  int    `json:"replies,omitempty"`
}

// GitHubReport records delivery separately from review completeness and the
// required check. Thread status is unknown until the first successful sync.
type GitHubReport struct {
	URL           string         `json:"url,omitempty"`
	Shown         int            `json:"shown"`
	Withheld      int            `json:"withheld"`
	Mode          string         `json:"mode"`
	Failed        bool           `json:"failed,omitempty"`
	Threads       []GitHubThread `json:"threads,omitempty"`
	SyncedAt      *time.Time     `json:"syncedAt,omitempty"`
	ThreadFailure bool           `json:"threadFailure,omitempty"`
}

// Outcome contains only bounded summaries for the administrator. Raw prompts,
// traces, command output and credentials never go into the job history.
type Outcome struct {
	// Raw discovery volume for paired offline trials. Never count a
	// proposal as a finding or keep its text in project history.
	proposals      int
	locations      *LocationChanges       // counts for the current GitHub publication only
	SinceReview    *ReviewUpdate          `json:"sinceReview,omitempty"`
	LostTests      *codemap.LostTestLinks `json:"lostTests,omitempty"`
	SuggestedCheck *SuggestedCheck        `json:"suggestedCheck,omitempty"`
	TestFocus      *TestFocus             `json:"testFocus,omitempty"`
	Sources        *ReviewSources         `json:"sources,omitempty"`
	CheckDecision  *CheckDecision         `json:"checkDecision,omitempty"`
	DiscussionGate *DiscussionGate        `json:"discussionGate,omitempty"`
	GitHubReport   *GitHubReport          `json:"githubReport,omitempty"`
	Coverage       *ReviewCoverage        `json:"coverage,omitempty"`
	Dependencies   *supply.Summary        `json:"dependencies,omitempty"`
	// Restricted records approval and publishing policy, independent of
	// the isolated worker workspace used for every live pull request.
	Restricted       bool                 `json:"restricted,omitempty"`
	RemovedTestCount int                  `json:"removedTestCount,omitempty"`
	ScriptOnlyCount  int                  `json:"scriptOnlyCount,omitempty"`
	SupplyChain      []policy.InputChange `json:"supplyChain,omitempty"`
	BaseRef          string               `json:"baseRef,omitempty"`
	CostUSD          float64              `json:"costUsd"`
	GateConclusion   string               `json:"gateConclusion,omitempty"`
	CheckProblem     string               `json:"checkProblem,omitempty"`
	PolicyFailures   []policy.Failure     `json:"policyFailures"`

	Status  string          `json:"status"`
	Message string          `json:"message"`
	Head    string          `json:"head"`
	Base    string          `json:"base"`
	Map     *codemap.Report `json:"map"`
	Memory  memory.Result   `json:"memory"`
	// A map can have partial source coverage while every live memory
	// was checked against the exact trusted default-branch commit.
	MemoryVerified  bool              `json:"memoryVerified,omitempty"`
	Teams           []TeamEvidence    `json:"teams,omitempty"`
	Unresolved      int               `json:"unresolved"`
	UnresolvedHigh  int               `json:"unresolvedHigh"`
	Unconfirmed     []ConcernLocation `json:"unconfirmed,omitempty"`
	UnsavedFindings int               `json:"unsavedFindings,omitempty"`
	Findings        []Summary         `json:"findings"`
	Workers         int               `json:"workers"`
	InputTokens     int               `json:"inputTokens"`
	OutputTokens    int               `json:"outputTokens"`
	// ProviderTurns counts native requests with usage, including failed and
	// retried assignments. Reported reasoning is included in OutputTokens.
	ReasoningTokens int `json:"reasoningTokens,omitempty"`
	ProviderTurns   int `json:"providerTurns,omitempty"`
	Cutoffs         int `json:"cutoffs,omitempty"`
	Posted          int `json:"posted"`

	// Only complete, untruncated summaries can participate in local history.
	SummaryComplete bool `json:"summaryComplete,omitempty"`
}

type Summary struct {
	// AnchorKey is private catalog data. Strip it before serving run details.
	AnchorKey        string   `json:"anchorKey,omitempty"`
	Confirms         int      `json:"confirms"`
	SupportingModels []string `json:"supportingModels"`
	Severity         string   `json:"severity"`
	Category         string   `json:"category"`
	Title            string   `json:"title"`
	Path             string   `json:"path"`
	Line             int      `json:"line"`
}

type Runner struct {
	contracts contractIndex
	App       *github.App
	Cfg       Config
	Log       *slog.Logger
	Memory    *memory.Store
	Progress  func(Outcome)
	// Optional live diagnostics. Each review stage starts a new set of
	// process counters and is followed by a fresh sample of pass paths.
	Stage       func(string)
	Targets     func([]string)
	MapProgress func(codemap.Activity)
	// MaintenanceBranch is pinned by the service only for a map_refresh job.
	MaintenanceBranch string
	// PolicyCurrent rechecks the snapshot used for this job, without holding
	// a service lock while checking out data or contacting providers.
	PolicyCurrent func() bool
	// Previous is a local hint from the same PR. Never copy credentials,
	// comments, prior findings or earlier source into this comparison.
	Previous *ReviewRevision `json:"-"`
	// CompareLocations runs only after the final revision checks and never
	// during review. No earlier finding goes to a reviewer.
	CompareLocations func(Outcome) *LocationChanges `json:"-"`
	// PriorReviews supplies only local anchors. GitHub must separately
	// confirm the merge, exact revision and current state of the thread.
	PriorReviews func(baseRef string, restricted bool) []PriorReview
}

func (rn *Runner) stage(name string) {
	if rn.Stage != nil {
		rn.Stage(name)
	}
}

// Run handles either a signed pull request or a trusted default-branch index
// refresh (Number == 0). Every failure has an explicit non-clean outcome.
func (rn *Runner) Run(parent context.Context, j webhook.Job) Outcome {
	ctx, cancel := context.WithTimeout(parent, rn.Cfg.Timeout)
	defer cancel()
	return rn.run(parent, ctx, j)
}

// Model calls, lookups and retries always use the original job deadline.
// Only the final identity checks and publication of already verified work
// may use this extra time. A canceled parent ends both immediately.
const publicationGrace = 15 * time.Second

func (rn *Runner) run(parent, ctx context.Context, j webhook.Job) (out Outcome) {
	deadline, hasDeadline := ctx.Deadline()
	delivery, stopDelivery := context.WithDeadline(parent, deadline.Add(publicationGrace))
	defer stopDelivery()
	// A queue cancellation closes the parent before it propagates to the
	// timeout context. Check both at the publication boundary.
	interrupted := func() bool { return parent.Err() != nil || ctx.Err() != nil }
	maintenance := j.Reason == "map_refresh" || rn.MaintenanceBranch != ""
	defaultBranch := rn.MaintenanceBranch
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
	var metadata *github.Client
	var check *github.CheckRun
	stage := rn.stage
	var stopUpdates func()
	defer func() {
		if check == nil {
			return
		}
		rn.stage("finalize")
		deliver := out.Status == "completed" || out.Status == "partial" || out.Status == "failed"
		if deliver {
			// The model deadline can already have elapsed. Check existing
			// threads independently, with time left to deliver the check.
			verify, cancel := context.WithTimeout(parent, 15*time.Second)
			out.DiscussionGate = verifyDiscussions(verify, metadata, j.Repo, j.Number, out, rn.Cfg.GitHubReports)
			cancel()
		}
		finishCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer stop()
		reason, summary := gateDecision(rn.Cfg.Gate, out)
		if check.Finish(finishCtx, reason, summary) != nil {
			// Check delivery and review coverage are separate. Preserve the
			// verified report and never claim a conclusion GitHub did not confirm.
			if deliver {
				out.CheckProblem = "finish"
			}
			return
		}
		out.GateConclusion = reason.Conclusion()
		if notice := policyNotice(rn.Cfg.Gate); deliver && notice != "" {
			out.CheckDecision = &CheckDecision{ID: check.ID(), Mode: rn.Cfg.Gate, Reason: reason}
			if out.Status == "completed" {
				out.Message = strings.TrimSpace(notice + " " + out.Message)
			}
		}
	}()
	defer func() {
		stopped := interrupted()
		if maintenance && (stopped || !out.MemoryVerified) {
			out.Map, out.Memory, out.MemoryVerified = nil, memory.Result{}, false
		}
		if stopped && (maintenance || out.Status != "completed") {
			if parent.Err() != nil {
				out.Findings = nil
				out.UnsavedFindings = 0
				out.SummaryComplete = false
				out.Unresolved, out.UnresolvedHigh, out.Unconfirmed = 0, 0, nil
				out = finish("canceled", "The review was canceled or superseded.")
			} else {
				out = finish("partial", "The job reached its time limit. Coverage is incomplete.")
			}
		}
		if out.Status != "completed" && out.Status != "partial" {
			out.SinceReview = nil
			out.LostTests = nil
			out.TestFocus = nil
			out.SuggestedCheck = nil
		}
		if walk != 0 && out.Status != "completed" {
			notify, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			state := "The review stopped. Open Argus for details."
			if out.Status == "partial" {
				state = out.walkthroughNotice() + " See coverage in Argus."
			} else if out.Status == "canceled" || out.Status == "skipped" {
				state = "The review was canceled or superseded."
			}
			rn.update(notify, gh, j, walk, nil, fmt.Sprintf("Review of %s. %s", short(out.Head), state))
		}
	}()
	if j.Installation < 1 || j.RepositoryID < 1 || !github.ValidRepo(j.Repo) || j.Number < 0 || rn.App == nil {
		return fail("Invalid installation or project.")
	}
	if maintenance && !rn.maintenanceAllowed(ctx, j, defaultBranch) {
		return finish("skipped", maintenanceStopped)
	}
	rn.stage("github")
	// Do not obtain a write grant, start Git, or contact a model while the
	// provenance and revision of a PR are still unverified.
	var err error
	if j.Number == 0 {
		metadata, err = rn.App.ReadOnlyClientFor(ctx, j.Installation, j.Repo)
	} else {
		metadata, err = rn.App.InboxClientFor(ctx, j.Installation, j.Repo)
	}
	if err != nil {
		return fail("Could not obtain a repository-scoped GitHub credential.")
	}
	var repo *github.Repository
	if !maintenance {
		repo, err = metadata.Repository(ctx, j.Repo)
		if err != nil || repo.ID != j.RepositoryID || repo.Disabled || repo.Archived {
			return fail("Project identity or access changed. Refresh the GitHub installation.")
		}
		defaultBranch = repo.DefaultBranch
	}
	var pr *github.PullRequest
	reader := metadata
	readPR := metadata.ReadPR
	if j.Reason == "poll" {
		// Both admission and publication require explicit visibility, draft
		// and fork metadata when there is no signed event or operator preview.
		readPR = metadata.ReadWatchPR
	}
	if j.Number != 0 {
		pr, err = readPR(ctx, j.Repo, j.Number)
		if err != nil || pr.Base.Repo.ID != j.RepositoryID {
			return fail("Could not verify this pull request.")
		}
		out.Head, out.Base, out.BaseRef = pr.Head.SHA, pr.Base.SHA, pr.Base.Ref
		out.Restricted = pr.NeedsApproval(repo)
		if !admitted(j, pr, repo, rn.Cfg.FileOnly) {
			return finish("skipped", "The revision or its origin is ineligible. Preview the current pull request in Argus.")
		}
		reader, err = rn.App.ReadOnlyClientFor(ctx, j.Installation, j.Repo)
		if err != nil {
			return fail("Could not obtain a read-only credential for the approved revision.")
		}
	}
	trusted := j.Head
	if maintenance {
		out.BaseRef = defaultBranch
	} else {
		trusted, err = reader.BranchSHA(ctx, j.Repo, defaultBranch)
		if err != nil {
			return fail("Could not read the default branch.")
		}
	}
	if pr != nil {
		if rn.Cfg.Gate != "" && rn.Cfg.Gate != "off" {
			checks, err := rn.App.ChecksClientFor(ctx, j.Installation, j.Repo)
			if err == nil {
				check, err = checks.StartCheck(ctx, j.Repo, pr.Head.SHA)
			}
			if err != nil || check == nil {
				out.CheckProblem = "start"
				return fail("Argus could not confirm the check started. Check the GitHub App's Checks write permission and this commit on GitHub.")
			}
			stage, stopUpdates = rn.withCheckProgress(ctx, check.Update)
			defer stopUpdates()
		}
		if !out.Restricted {
			gh, err = rn.App.ClientFor(ctx, j.Installation, j.Repo)
			if err != nil {
				return fail("Could not obtain review publication permission.")
			}
			if j.CommentID != 0 {
				_ = gh.React(ctx, j.Repo, j.CommentID, "eyes")
			}
			walk = rn.walkthrough(ctx, gh, j, nil, fmt.Sprintf("Reviewing %s at %s depth with up to %d independent reviewers per file.", short(pr.Head.SHA), rn.Cfg.Depth, readersPerFile))
		}
	} else {
		out.Head, out.Base = trusted, trusted
	}
	progress("Fetching and verifying Git revisions.")
	dir, err := os.MkdirTemp(rn.Cfg.Work, "job-")
	if err != nil {
		return fail("The private workspace is unavailable.")
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "src")
	token, err := reader.FetchToken(ctx)
	if err != nil {
		return fail("The read-only checkout credential is unavailable.")
	}
	if maintenance && !rn.maintenanceCurrent(ctx, reader, j, defaultBranch) {
		return finish("skipped", maintenanceStopped)
	}
	// Keep the finer setup timings local. GitHub already shows preparation.
	rn.stage("checkout")
	revision, err := checkout(ctx, token, j.Repo, defaultBranch, trusted, src, pr)
	if err == errTargetMismatch {
		return fail("GitHub's PR base did not match the target branch or a single common ancestor. Refresh the PR before retrying.")
	}
	if err != nil {
		return fail("Argus could not fetch and verify the selected commits. No AI review started.")
	}
	mergeBase := revision.mergeBase
	// Keep the approved base, never substitute code from a later target tip.
	// When the two differ, validate that extra ref before work and publication.
	advanced := pr != nil && revision.target != pr.Base.SHA
	stage("map")
	progress("Mapping dependencies against verified Git objects.")
	// Only default-branch objects can establish memory evidence. Project access
	// is bound to stable installation and repository IDs as well as full name.
	if maintenance {
		if !rn.maintenanceCurrent(ctx, reader, j, defaultBranch) {
			return finish("skipped", maintenanceStopped)
		}
	} else if current, e := reader.BranchSHA(ctx, j.Repo, defaultBranch); e != nil || current != trusted {
		return finish("skipped", "The default branch changed during checkout. Refresh the map.")
	}
	if advanced && pr.Base.Ref != defaultBranch {
		tip, e := reader.BranchSHA(ctx, j.Repo, pr.Base.Ref)
		if e != nil {
			return fail("Could not verify the target branch. No AI review started.")
		}
		if tip != revision.target {
			return finish("skipped", "The target branch changed during checkout. Refresh the PR.")
		}
	}
	scope := memory.Scope{Installation: j.Installation, RepositoryID: j.RepositoryID, Repo: j.Repo}
	req := codemap.Request{Dir: src, CacheDir: rn.Cfg.CacheDir, RepositoryID: j.RepositoryID,
		Repo: j.Repo, Installation: j.Installation, Base: trusted, Progress: rn.MapProgress}
	if maintenance || repo.Private == rn.Cfg.ReportPrivate {
		req.SavedScan = SavedScanFilter(defaultBranch, rn.Cfg.ReportPrivate, rn.Cfg.FixturePaths)
	}
	var reviewGraph codemap.ReviewLinks
	if pr != nil {
		// Keep the default branch's reusable index separate from other targets.
		req.Base, req.Head, req.MergeBase = pr.Base.SHA, pr.Head.SHA, mergeBase
		req.RecentChanges = true
		req.CaptureReviewLinks = func(g codemap.ReviewLinks) { reviewGraph = g }
		req.ExcludePattern = func(p string) bool { return !rn.Cfg.reportPath(p) }
		if pr.Base.Ref != repo.DefaultBranch || advanced {
			req.CacheDir = filepath.Join(dir, "target-cache")
			req.SavedScan = nil
		}
	}
	mapping, err := codemap.Analyze(ctx, req)
	if err != nil {
		return fail(codemap.Failure(err))
	}
	// Analysis may be expensive. Recheck the project before applying any
	// memory updates. No network request runs under a map or memory lock.
	if maintenance && !rn.maintenanceCurrent(ctx, reader, j, defaultBranch) {
		return finish("skipped", maintenanceStopped)
	}
	out.Map = &mapping
	if rn.Memory != nil && !out.Restricted {
		focus := append(append([]string(nil), mapping.ChangedPaths...), mapping.ImpactedPaths...)
		out.Memory, err = rn.Memory.ValidateFor(ctx, scope, src, trusted, focus)
		if err != nil {
			return fail("Project memory could not be verified. No stale context was used.")
		}
		if maintenance && !rn.maintenanceAllowed(ctx, j, defaultBranch) {
			return finish("skipped", maintenanceStopped)
		}
		out.MemoryVerified = pr == nil
		if pr != nil && pr.Base.Ref != repo.DefaultBranch {
			out.Memory.Context = ""
			out.Memory.Included, out.Memory.FocusedIncluded = 0, 0
		}
	}
	if pr == nil {
		if mapping.Partial {
			return finish("partial", "Some dependencies could not be indexed. Open the code map for coverage details.")
		}
		if out.MemoryVerified {
			return finish("completed", "Default branch indexed and memory revalidated.")
		}
		return finish("completed", "Default branch indexed.")
	}
	stage("inventory")
	progress("Preparing changed files and checking project requirements.")
	var history *editHistory
	var observe func(changes.Position, string, [2]int)
	if rn.Cfg.DiscussionContext && rn.Cfg.MergedDiscussions && rn.PriorReviews != nil &&
		repo.Private == rn.Cfg.ReportPrivate && rn.PolicyCurrent != nil && rn.PolicyCurrent() {
		history = editIndex(j, &out, rn.PriorReviews(out.BaseRef, out.Restricted))
		if len(history.at) > 0 {
			observe = history.replaced
		}
	}
	diff, contracts, err := rn.Cfg.readEdits(ctx, src, mergeBase, out.Head, observe)
	if err != nil {
		return finish("partial", "Git could not read the selected revisions. No model work started.")
	}
	if !rn.checkRequirements(ctx, src, mergeBase, &out, diff) {
		if diff.InventoryComplete && len(diff.Files) == 0 {
			return finish("skipped", "These revisions have no changed paths.")
		}
		return finish("partial", "Git could not list every changed path. No AI review started.")
	}
	run := *rn
	run.Cfg.reviewLinks = reviewGraph
	run.contracts = contracts
	if repo.Private != rn.Cfg.ReportPrivate {
		run.Previous = nil
	}
	// Observe only preparation and pass activity. Publication always
	// rechecks the original runner's current policy.
	run.Stage = stage
	if run.Cfg.DiscussionContext {
		if repo.Private != run.Cfg.ReportPrivate || rn.PolicyCurrent == nil || !rn.PolicyCurrent() {
			return finish("skipped", "Review settings or visibility changed. Refresh the project before reviewing this revision.")
		}
		// A push can move thread coordinates while REST and GraphQL are
		// being reconciled. Never attach a newer PR's replies to an old
		// approval. A failed optional read supplies no context.
		verify := func(ctx context.Context) error {
			now, err := readPR(ctx, j.Repo, j.Number)
			if err != nil {
				return err
			}
			project, err := metadata.Repository(ctx, j.Repo)
			if err != nil {
				return err
			}
			if !sameRevision(pr, now) || project.ID != repo.ID || project.Private != repo.Private ||
				project.DefaultBranch != repo.DefaultBranch || !admitted(j, now, project, rn.Cfg.FileOnly) ||
				!rn.PolicyCurrent() {
				return errDiscussionRevision
			}
			return nil
		}
		run.Cfg.readDecisions = func(ctx context.Context, name string, number int) ([]github.ReviewDecision, error) {
			rows, err := metadata.ReviewDecisions(ctx, name, number)
			if err != nil || len(rows) == 0 {
				return nil, err
			}
			return rows, verify(ctx)
		}
		if history != nil && diff.InventoryComplete {
			run.Cfg.readMerged = func(ctx context.Context, allowed map[string]bool) (mergedResult, error) {
				history.followShifts(ctx, src, mergeBase, allowed)
				result, err := history.lookup(ctx, metadata, repo, allowed)
				if err == nil && len(result.replies) > 0 {
					err = verify(ctx)
				}
				return result, err
			}
		}
	}
	report, err = run.reviewPasses(ctx, src, dir, mergeBase, j, diff, &out, progress, assessInput)
	if err != nil {
		return fail(err.Error())
	}
	if report == nil {
		return finish("partial", out.Coverage.description())
	}
	if stopUpdates != nil {
		stopUpdates()
	}
	// All workers have returned. No finalizer may start more model work.
	// Anchor the grace period at the original deadline, so time already
	// spent stopping workers cannot extend it.
	if hasDeadline && out.Coverage.hasResults() &&
		(ctx.Err() == nil || context.Cause(ctx) == context.DeadlineExceeded) {
		ctx = delivery
	}
	rn.stage("verify")
	items, withheld := report.actionable()
	progress("Rechecking the pull request and project before completing the review.")
	if interrupted() {
		return finish("canceled", "The review was canceled before final verification.")
	}
	if head, e := git(ctx, src, "", "rev-parse", "--verify", "HEAD"); e != nil || head != out.Head {
		return fail("Could not confirm the checked-out commit before publication.")
	}
	latest, err := readPR(ctx, j.Repo, j.Number)
	if err != nil {
		return fail("Could not confirm the pull request is still current.")
	}
	if !sameRevision(pr, latest) {
		return finish("skipped", "The pull request changed. Stale results were withheld.")
	}
	currentRepo, e := metadata.Repository(ctx, j.Repo)
	if e != nil {
		return fail("Could not recheck the project before completing the review.")
	}
	if currentRepo.ID != repo.ID || currentRepo.DefaultBranch != repo.DefaultBranch || currentRepo.Private != repo.Private ||
		!admitted(j, latest, currentRepo, rn.Cfg.FileOnly) {
		return finish("skipped", "Project access, visibility or review authorization changed. Preview the current revision again.")
	}
	if advanced {
		tip, e := reader.BranchSHA(ctx, j.Repo, pr.Base.Ref)
		if e != nil {
			return fail("Could not recheck the target branch before publishing.")
		}
		if tip != revision.target {
			return finish("skipped", "The target branch changed. Stale results were withheld.")
		}
	}
	if out.Memory.Included > 0 {
		target, e := reader.BranchSHA(ctx, j.Repo, currentRepo.DefaultBranch)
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
	if interrupted() {
		return finish("canceled", "The review stopped before its findings could be verified.")
	}
	// Only attach finding summaries after the final revision and note checks.
	// Progress callbacks may still retain a previous outcome with the same
	// slice. Copy before filling the model contribution counters.
	out.Teams = append([]TeamEvidence(nil), out.Teams...)
	out.recordConcerns(diff, report)
	out.recordSummaries(j, items, withheld)
	partial := !complete(report)
	if partial {
		out.SummaryComplete = false
		for i := range out.Findings {
			out.Findings[i].AnchorKey = ""
		}
		finish("partial", out.Coverage.description())
		if !out.Coverage.HasReviewedFiles() && len(items) == 0 {
			return out
		}
	} else if out.Restricted {
		if withheld > 0 {
			finish("partial", "Some findings lacked evidence. Review this revision manually.")
		} else {
			finish("completed", "Review complete. Findings remain in Argus.")
		}
	}
	if !partial && out.SummaryComplete && out.SinceReview != nil && rn.CompareLocations != nil {
		comparison := rn.CompareLocations(out)
		if out.Restricted {
			out = out.WithLocationChanges(comparison)
			defer func() { out.locations = nil }()
		} else {
			report.brief.locations = comparison
		}
	}
	if out.Restricted {
		rn.publishRestrictedReport(ctx, j, latest, currentRepo, &out)
		return out
	}
	rn.stage("publish")
	if interrupted() {
		return finish("canceled", "The review was canceled before publication.")
	}
	out.Posted, err = rn.post(ctx, gh, latest, report)
	if err != nil {
		return fail("GitHub did not accept the review. Check permissions and retry.")
	}
	state := ""
	if len(out.PolicyFailures) > 0 {
		state = fmt.Sprintf("%d required project rules need attention. See Argus for details.", len(out.PolicyFailures))
	}
	if partial {
		state = strings.TrimSpace(out.walkthroughNotice() + " " + state)
	}
	report.testLinkNotice = out.testLinkNotice()
	if !rn.update(ctx, gh, j, walk, report, state) {
		return fail("Could not publish the final walkthrough.")
	}
	// The deferred stop notice must never overwrite a delivered report.
	walk = 0
	if j.CommentID != 0 {
		_ = gh.React(ctx, j.Repo, j.CommentID, "rocket")
	}
	if partial {
		msg := strings.TrimSuffix(out.Message, " Findings stay local.")
		return finish("partial", fmt.Sprintf("%s %d new findings posted.", msg, out.Posted))
	}
	if withheld > 0 {
		return finish("partial", fmt.Sprintf("%d findings posted. %d lacked sufficient publication evidence.", out.Posted, withheld))
	}
	if len(out.PolicyFailures) > 0 {
		return finish("completed", fmt.Sprintf("%d project rules require attention. %d new findings posted.", len(out.PolicyFailures), out.Posted))
	}
	return finish("completed", fmt.Sprintf("Review complete. %d new findings posted.", out.Posted))
}

// publishRestrictedReport runs only after final verification. The project
// can opt into a bounded summary and inline threads for an approved revision.
// The discussion gate also checks the publication receipt before passing.
func (rn *Runner) publishRestrictedReport(ctx context.Context, j webhook.Job, pr *github.PullRequest, repo *github.Repository, out *Outcome) {
	if !rn.Cfg.GitHubReports || repo == nil || repo.Private != rn.Cfg.ReportPrivate || !rn.Cfg.FileOnly || !out.Restricted || j.Reason != "manual" ||
		j.Approval == nil || !j.Approval.Restricted || !admitted(j, pr, repo, rn.Cfg.FileOnly) ||
		out.Head != pr.Head.SHA || out.Base != pr.Base.SHA || out.BaseRef != pr.Base.Ref ||
		(out.Status != "completed" && out.Status != "partial") || !out.Coverage.HasReviewedFiles() ||
		ctx.Err() != nil || rn.PolicyCurrent == nil || !rn.PolicyCurrent() {
		return
	}

	const mode = "threads"
	rn.stage("publish")
	failure := GitHubReport{Mode: mode, Failed: true}
	if _, err := GitHubThreadPlan(j.Repo, j.Number, *out); err != nil {
		out.RecordGitHubReport(failure)
		return
	}
	gh, err := rn.App.ClientFor(ctx, j.Installation, j.Repo)
	if err != nil {
		out.RecordGitHubReport(failure)
		return
	}
	// Acquiring the grant can block while the project is disabled.
	if ctx.Err() != nil || !rn.PolicyCurrent() {
		return
	}
	// Listing comments and reconciling a posted review can span a push.
	// Recheck the approved GitHub revision immediately before each write,
	// including a summary-only publication. Use the existing scoped grant.
	stillCurrent := func() bool {
		if ctx.Err() != nil || !rn.PolicyCurrent() {
			return false
		}
		meta, err := gh.Repository(ctx, j.Repo)
		if err != nil || meta.Installation != j.Installation || meta.ID != repo.ID ||
			meta.Private != repo.Private || meta.DefaultBranch != repo.DefaultBranch || meta.Disabled || meta.Archived {
			return false
		}
		latest, err := gh.PR(ctx, j.Repo, j.Number)
		return err == nil && sameRevision(pr, latest) && admitted(j, latest, meta, rn.Cfg.FileOnly) &&
			ctx.Err() == nil && rn.PolicyCurrent()
	}
	receipt, err := PublishGitHubThreads(ctx, gh, j.Repo, j.Number, *out, stillCurrent)
	receipt.Mode = mode
	if err != nil && !receipt.Failed && !receipt.ThreadFailure {
		// Preserve any confirmed links even if a later request failed.
		receipt.Failed = receipt.URL == ""
		receipt.ThreadFailure = !receipt.Failed
	}
	out.RecordGitHubReport(receipt)
}

// RecordGitHubReport replaces only the delivery receipt and its message.
// Reposting a saved review leaves the original result and check intact.
func (out *Outcome) RecordGitHubReport(receipt GitHubReport) {
	const published = "Report published on GitHub."
	const failed = "Could not confirm the GitHub report. Check the pull request before retrying."
	const partial = "GitHub summary published. Some inline comments could not be confirmed. Check the pull request before retrying."
	msg := " " + out.Message
	for _, suffix := range []string{published, failed, partial, "Findings stay local.", "Findings remain in Argus."} {
		msg = strings.TrimSuffix(msg, " "+suffix)
	}
	status := published
	if receipt.Failed {
		// Legacy single-comment modes cannot partially succeed. In threaded
		// mode retain the publisher's confirmed links for reconciliation.
		if receipt.Mode != "threads" {
			receipt = GitHubReport{Mode: receipt.Mode, Failed: true}
		}
		status = failed
	} else if receipt.ThreadFailure {
		status = partial
	}
	receipt.Threads = append([]GitHubThread(nil), receipt.Threads...)
	if receipt.SyncedAt != nil {
		stamp := *receipt.SyncedAt
		receipt.SyncedAt = &stamp
	}
	out.GitHubReport = &receipt
	out.Message = strings.TrimSpace(msg + " " + status)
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
