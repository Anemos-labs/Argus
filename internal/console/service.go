package console

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/anemos-labs/argus/internal/appconfig"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/modelcatalog"
	"github.com/anemos-labs/argus/internal/providerstore"
	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

type Config struct {
	State, API, Corpus, Version string
	Workers                     int
	Review                      review.Config
	Live                        bool
	ManagedProviders            bool
	Credentials                 *appconfig.Input
	Log                         *slog.Logger
}

// Service locks catalog mutations and queue admission together. No GitHub API
// calls, indexing, or model operations execute while the lock is held.
type Service struct {
	stopChecks     context.CancelFunc
	checksDone     chan struct{}
	activity       map[string]*runActivity
	maintenance    *mapMaintenance
	watcher        *reviewWatch
	approvals      map[string]permit
	reportPermits  map[string]reportPermit
	postingReports map[string]int
	pullStatuses   pullStatusCache
	approvedJobs   map[*webhook.Approval]permit
	models         func(context.Context) (modelcatalog.Snapshot, error)
	heimdallm      bool
	cfg            Config
	q              *queue.Queue
	mem            *memory.Store
	eval           *Evaluator
	engine         bool
	engineStatus   string
	checks         engineChecks
	refresh        *engineRefresh
	providers      providerControls
	closing        bool
	pauseUnsaved   bool
	mu             sync.Mutex
	scanMu         sync.Mutex // bound peak memory while decoding a full map
	db             catalog
	app            *github.App
	hook           *webhook.Handler
	replay         *webhook.ReplayStore
	appName        string
	// Tests replace execute before admitting work.
	execute func(context.Context, *review.Runner, webhook.Job) review.Outcome
}

func Open(ctx context.Context, c Config) (*Service, error) {
	return openWithChecks(ctx, c, engineChecks{preflight: harness.Preflight, isolation: harness.CheckFileOnly})
}

func openWithChecks(ctx context.Context, c Config, checks engineChecks) (*Service, error) {
	if c.Workers < 1 || c.Workers > 16 || c.State == "" || c.Review.Work == "" {
		return nil, errors.New("invalid service configuration")
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	db, err := load(c.State)
	if err != nil {
		return nil, err
	}
	db.enableDiscussionDefaults()
	// Assign the first settings revision to projects saved by older builds.
	for i := range db.Projects {
		p := &db.Projects[i]
		// Legacy catalogs could record an ineffective signed-event opt-in
		// on a public project. Discard it before any visibility transition.
		if !p.Private && p.Automatic {
			p.Automatic = false
			p.PolicyRevision = ""
		}
		if p.PolicyRevision == "" {
			p.PolicyRevision = rand.Text()
		}
	}
	mem, err := memory.Open(filepath.Join(c.State, "memory"))
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(c.Review.Work, 0700); err != nil {
		return nil, err
	}
	c.Review.CacheDir = filepath.Join(c.State, "maps")
	s := &Service{cfg: c, mem: mem, db: db, checks: checks,
		approvals: make(map[string]permit), approvedJobs: make(map[*webhook.Approval]permit), execute: func(ctx context.Context, r *review.Runner, j webhook.Job) review.Outcome { return r.Run(ctx, j) }}
	s.engineStatus = "Offline deployment. Review execution and GitHub access are disabled."
	if c.ManagedProviders {
		if !c.Live || !c.Review.FileOnly {
			return nil, errors.New("managed provider setup requires file-only execution")
		}
		store, err := providerstore.Open(c.Review.ChatGPTFile, c.Review.HeimdallmKey)
		if err != nil {
			return nil, errors.New("managed provider storage unavailable")
		}
		s.providers = newProviderControls(store)
	}
	if c.Live {
		s.models = modelcatalog.New().List
		s.replay, err = webhook.OpenReplayStore(filepath.Join(c.State, "webhooks", "receipts.json"), webhook.DefaultReplayWindow)
		if err != nil {
			return nil, err
		}
		ready := checks.inspect(ctx, c.Review, true)
		if !ready.runtimeOK && c.Review.FileOnly {
			return nil, errors.New(ready.status)
		}
		if ready.runtimeOK {
			s.cfg.Review.Sleipnir = ready.binary
		}
		s.engine, s.heimdallm, s.engineStatus = ready.astra, ready.heimdallm, ready.status
	}
	credentials := c.Credentials
	if credentials == nil {
		values, e := appconfig.Load(s.credentialsDir())
		if e == nil {
			credentials = &values
		} else if !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	if credentials != nil {
		app, e := credentials.Validate(c.API)
		if e != nil {
			return nil, e
		}
		s.configure(app, *credentials, "")
	}
	if err = s.db.save(c.State); err != nil {
		return nil, err
	}
	s.eval = NewEvaluator(c.State, c.Corpus, s.cfg.Review, s.engine)
	s.eval.setPaused(db.ModelPause != "")
	s.q = queue.New(c.Workers, s.work)
	if c.Live {
		s.maintenance = newMaintenance(ctx)
	}
	if c.Live && c.Review.FileOnly {
		s.watcher = newReviewWatch(ctx)
	}
	if c.Live {
		var checks context.Context
		checks, s.stopChecks = context.WithCancel(ctx)
		s.checksDone = make(chan struct{})
		go s.refreshChecks(checks)
	}
	s.mu.Lock()
	s.wakeWatch()
	s.wakeMaintenance()
	s.mu.Unlock()
	return s, nil
}

func (s *Service) credentialsDir() string { return filepath.Join(s.cfg.State, "credentials") }

func (s *Service) configure(app *github.App, credentials appconfig.Input, name string) {
	// No confirmation survives a change of GitHub App credentials.
	clear(s.approvals)
	clear(s.approvedJobs)
	s.app, s.appName = app, name
	if name == "" {
		s.appName = fmt.Sprintf("GitHub App %d", app.ID)
	}
	if credentials.WebhookDisabled {
		s.hook = nil
		return
	}
	s.hook = &webhook.Handler{Replay: s.replay, Secret: []byte(credentials.WebhookSecret), Bot: s.cfg.Review.Bot, Log: s.cfg.Log, Admit: s.admit, Push: s.admit, Cancel: s.cancelPR}
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closing = true
	if s.stopChecks != nil {
		s.stopChecks()
	}
	s.engine, s.heimdallm, s.engineStatus = false, false, "Service is shutting down."
	s.eval.applyReadiness(evaluationReadiness{})
	refresh := s.refresh
	change := s.providers.pending
	var maintenanceDone chan struct{}
	if m := s.maintenance; m != nil {
		m.cancel()
		maintenanceDone = m.done
	}
	var readerDone chan struct{}
	if w := s.watcher; w != nil {
		w.cancel()
		readerDone = w.done
	}
	s.mu.Unlock()
	if s.checksDone != nil {
		<-s.checksDone
	}
	if readerDone != nil {
		<-readerDone
	}
	if maintenanceDone != nil {
		<-maintenanceDone
	}
	if change != nil {
		change.cancel()
		<-change.done
	}
	if refresh != nil {
		refresh.cancel()
		<-refresh.done
	}
	s.eval.Close()
	s.q.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.db.Runs {
		if r.FinishedAt == nil {
			s.db.finish(r.ID, "canceled", "The service shut down.")
		}
	}
	if s.db.save(s.cfg.State) != nil {
		s.cfg.Log.Error("could not persist final job status")
	}
}

func (s *Service) Webhook() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/webhook", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		hook := s.hook
		s.mu.Unlock()
		if !s.cfg.Live || hook == nil {
			http.Error(w, "not configured", http.StatusServiceUnavailable)
			return
		}
		hook.ServeHTTP(w, r)
	})
	m.HandleFunc("GET /healthz", s.health)
	return m
}
func (s *Service) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "ok %d waiting\n", s.q.Len())
}

func (s *Service) commit(next catalog) bool {
	// Detect even a disable/enable or policy change/revert while an editor
	// was open. Job progress, quota and map updates leave edits intact.
	for i := range next.Projects {
		curr := &next.Projects[i]
		prior := s.db.project(curr.ID)
		if !curr.MapRefresh || prior == nil || prior.Branch != curr.Branch || prior.scope() != curr.scope() {
			delete(next.MapChecks, curr.ID)
		}
		if prior == nil || !reflect.DeepEqual(approvalProject(*prior), approvalProject(*curr)) {
			curr.PolicyRevision = rand.Text()
		}
	}
	changed := s.watchChanges(&next)
	next.prune()
	if next.save(s.cfg.State) != nil {
		s.cfg.Log.Error("project catalog update failed")
		return false
	}
	s.pruneApprovals(next)
	for key, a := range s.approvedJobs {
		p := next.project(a.project.ID)
		if p == nil || !approvalCurrent(*p, a, s.app, s.cfg.Review.FileOnly) {
			delete(s.approvedJobs, key)
		}
	}
	s.db = next
	for _, id := range changed {
		s.watcher.forget(id)
	}
	s.wakeWatch()
	s.wakeMaintenance()
	s.pauseUnsaved = false
	return true
}

func (s *Service) admit(j webhook.Job) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.db.project(projectID(j.Installation, j.RepositoryID))
	if p == nil || !p.Enabled || !strings.EqualFold(p.Repo, j.Repo) {
		return true
	}
	if j.Number > 0 && (s.db.ModelPause != "" || j.Reason == "poll" || !s.canReserveStart(*p, j, time.Now())) {
		return true
	}
	return s.enqueue(*p, j)
}

// Recheck the selected provider at dispatch. A queued automatic request may
// have switched profiles since admission. Map jobs need no review engine.
func (s *Service) canStart(p Project, number int) bool {
	if s.closing || s.app == nil || !s.cfg.Live || !p.Enabled || number < 0 {
		return false
	}
	if number == 0 {
		return true
	}
	return validReviewProfile(p.Team, p.Depth, p.Models, p.Panel) && s.providerReady(p.Models)
}

type enqueueResult uint8

const (
	enqueueFailed enqueueResult = iota
	enqueueBusy
	enqueueDuplicate
	enqueueQueued
)

func (s *Service) enqueue(p Project, j webhook.Job) bool {
	result := s.enqueueDetail(p, j)
	return result == enqueueQueued || result == enqueueDuplicate
}

func (s *Service) enqueueDetail(p Project, j webhook.Job) enqueueResult {
	if !s.canStart(p, j.Number) || j.Reason == "poll" && !s.pollEligible(p) {
		return enqueueFailed
	}
	j.ID = rand.Text()
	j.Repo = p.Repo
	run := Run{
		ID: j.ID, ProjectID: p.ID, Repo: p.Repo, Number: j.Number, Reason: j.Reason, CreatedAt: time.Now().UTC(),
		Models: p.Models, Panel: j.Number > 0 && p.Panel, Team: p.Team, Depth: p.Depth,
		EarlierCode:       j.Number > 0 && p.EarlierCode,
		DiscussionContext: j.Number > 0 && p.DiscussionContext,
		MergedDiscussions: j.Number > 0 && p.MergedDiscussions,
		Outcome:           review.Outcome{Status: "queued", Head: j.Head, Message: "Waiting for an available worker.", Findings: []review.Summary{}},
	}
	if j.Number == 0 {
		run.Team = 0
		run.Depth = "index"
	}
	previous := s.db.Watches
	priorChecks := s.db.MapChecks
	next := s.db.clone()
	if j.Reason == maintenanceReason {
		if j.Number != 0 || !s.mapEligible(p) || s.maintenance == nil || s.maintenance.job != nil {
			return enqueueFailed
		}
		next.putMapCheck(p.ID, next.MapChecks[p.ID].Complete(run.CreatedAt, "queued"))
	}
	if !next.reserveWatch(p, j) {
		return enqueueFailed
	}
	next.Runs = append([]Run{run}, next.Runs...)
	// Persist admission before the worker can start. The worker also takes mu.
	if !s.commit(next) {
		return enqueueFailed
	}
	admission := s.q.Submit(j)
	if !admission.Accepted || admission.Duplicate {
		s.db.MapChecks = priorChecks
		s.db.Runs = s.db.Runs[1:]
		if !admission.Accepted {
			// No worker received this head. Service.mu still excludes other
			// admissions, so rewind the copy-on-write ledger together with
			// the tentative run and let a later observation retry.
			s.db.Watches = previous
			if !s.persist() {
				return enqueueFailed
			}
			return enqueueBusy
		}
		// A duplicate retained the existing job. Keep its receipt even
		// when it was first recorded by this admission.
		s.persist()
		return enqueueDuplicate
	}
	if superseded := admission.SupersededID; superseded != "" {
		s.endMaintenance(superseded, "busy")
		s.db.finish(superseded, "canceled", "A newer request replaced this queued job.")
		s.persist()
	}
	return enqueueQueued
}

func (s *Service) persist() bool {
	// A superseded or canceled request may leave the queue before dispatch.
	// Only queued or just-starting jobs can still consume a confirmation.
	if len(s.approvedJobs) != 0 {
		waiting, running := s.q.Snapshot()
		kept := make(map[*webhook.Approval]permit)
		for _, job := range append(waiting, running...) {
			if a, ok := s.approvedJobs[job.Approval]; ok {
				kept[job.Approval] = a
			}
		}
		s.approvedJobs = kept
	}
	s.db.prune()
	if s.db.save(s.cfg.State) != nil {
		s.cfg.Log.Error("could not save job status")
		return false
	}
	s.pauseUnsaved = false
	return true
}

func (s *Service) cancelPR(j webhook.Job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.q.CancelJob(j) {
		for _, r := range s.db.Runs {
			if r.ProjectID == projectID(j.Installation, j.RepositoryID) && r.Number == j.Number && r.FinishedAt == nil {
				s.db.finish(r.ID, "canceled", "The pull request closed or returned to draft.")
			}
		}
		s.persist()
	}
}

func (s *Service) stop(id string) bool {
	if !s.q.CancelID(id) {
		return false
	}
	s.endMaintenance(id, "canceled")
	s.db.finish(id, "canceled", "Stopped by an administrator.")
	return true
}

// Automatic jobs pick up the latest policy at dispatch. An in-flight
// job must not publish as if the operator's new policy had been used.
func (s *Service) currentPolicy(p Project, job string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	live, run := s.db.project(p.ID), s.db.run(job)
	if live == nil || !live.Enabled || live.Private != p.Private || live.scope() != p.scope() || live.Branch != p.Branch ||
		run == nil || run.ProjectID != p.ID || run.FinishedAt != nil || run.Number > 0 && !s.providerReady(p.Models) {
		return false
	}
	if run.Reason == maintenanceReason {
		return run.Number == 0 && s.mapCurrent(s.maintenanceJob(job))
	}
	if remotePR(run.Number, run.Reason) && !live.allowsRemote(run.Reason) {
		return false
	}
	if !slices.Equal(live.FixturePaths, p.FixturePaths) || live.GitHubReports != p.GitHubReports ||
		(p.GitHubReports || p.DiscussionContext) && live.PolicyRevision != p.PolicyRevision {
		return false
	}
	return live.DiscussionContext == p.DiscussionContext && live.MergedDiscussions == p.MergedDiscussions &&
		live.EarlierCode == p.EarlierCode &&
		live.Gate == p.Gate && live.Depth == p.Depth && live.Team == p.Team && live.Panel == p.Panel &&
		live.Budget == p.Budget && live.TimeoutMinutes == p.TimeoutMinutes &&
		slices.Equal(live.Models, p.Models) && slices.Equal(live.Rules, p.Rules)
}

func (s *Service) work(ctx context.Context, j webhook.Job) {
	s.mu.Lock()
	id := projectID(j.Installation, j.RepositoryID)
	project, run := s.db.project(id), s.db.run(j.ID)
	if run == nil || run.FinishedAt != nil || project == nil || !s.canStart(*project, j.Number) || !strings.EqualFold(project.Repo, j.Repo) || ctx.Err() != nil ||
		j.Reason == maintenanceReason && (j.Number != 0 || !s.mapCurrent(s.maintenanceJob(j.ID))) {
		delete(s.approvedJobs, j.Approval)
		s.endMaintenance(j.ID, "incomplete")
		s.db.finish(j.ID, "canceled", "Project access or request changed before execution.")
		s.persist()
		s.mu.Unlock()
		return
	}
	p := *project
	if j.Number > 0 && j.Reason == "manual" {
		a, ok := s.approvedJobs[j.Approval]
		delete(s.approvedJobs, j.Approval)
		if !ok || !a.matchesJob(j) || !approvalCurrent(p, a, s.app, s.cfg.Review.FileOnly) {
			s.db.finish(j.ID, "canceled", "Review authorization or project settings changed. Preview this revision again.")
			s.persist()
			s.mu.Unlock()
			return
		}
	} else if j.Approval != nil || j.Number > 0 && (!p.allowsRemote(j.Reason) || j.Reason == "poll" && !s.cfg.Review.FileOnly) {
		s.db.finish(j.ID, "canceled", "Automatic review is unavailable under the current project settings.")
		s.persist()
		s.mu.Unlock()
		return
	}
	cfg := s.cfg.Review
	cfg.FixturePaths = slices.Clone(p.FixturePaths)
	cfg.GitHubReports, cfg.ReportPrivate = p.GitHubReports, p.Private
	cfg.Gate, cfg.Models, cfg.Rules = p.Gate, p.Models, p.Rules
	cfg.Panel = j.Number > 0 && p.Panel
	cfg.EarlierCode = j.Number > 0 && p.EarlierCode
	cfg.DiscussionContext = j.Number > 0 && p.DiscussionContext
	cfg.MergedDiscussions = cfg.DiscussionContext && p.MergedDiscussions
	run.DiscussionContext = cfg.DiscussionContext
	run.MergedDiscussions = cfg.MergedDiscussions
	run.Models, run.Panel, run.EarlierCode = p.Models, cfg.Panel, cfg.EarlierCode
	cfg.Depth, cfg.Team, cfg.Budget, cfg.Timeout = p.Depth, p.Team, p.Budget, time.Duration(p.TimeoutMinutes)*time.Minute
	now := time.Now().UTC()
	if j.Number != 0 {
		run.Team, run.Depth = p.Team, p.Depth
	}
	if remotePR(j.Number, j.Reason) {
		if !s.startRemote(p, j, now) {
			s.mu.Unlock()
			return
		}
	} else {
		run.StartedAt, run.Status, run.Message = &now, "running", "Checking repository access."
	}
	// Catalog transactions clone run records, preserving the immutable
	// StartedAt pointer. Reacquire it after startRemote's dispatch commit.
	started := s.db.run(j.ID).StartedAt
	activity := newRunActivity(ctx, cfg, j.Number > 0, now)
	runner := &review.Runner{App: s.app, Cfg: cfg, Log: s.cfg.Log, Memory: s.mem, Progress: func(o review.Outcome) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r := s.db.run(j.ID); r != nil && r.StartedAt == started && r.FinishedAt == nil && ctx.Err() == nil && s.activity[j.ID] == activity {
			withholdUnverifiedResults(&o)
			o.Memory = o.Memory.Summary()
			r.Outcome = o
		}
	}}
	if s.activity == nil {
		s.activity = make(map[string]*runActivity)
	}
	s.activity[j.ID] = activity
	runner.Stage, runner.MapProgress, runner.Targets = activity.stage, activity.graph, activity.targets
	runner.Cfg.Activity = activity.observe
	runner.PolicyCurrent = func() bool { return s.currentPolicy(p, j.ID) }
	runner.Previous = previousRevision(s.db.Runs, s.db.run(j.ID))
	if runner.Previous != nil {
		runner.CompareLocations = func(out review.Outcome) *review.LocationChanges {
			s.mu.Lock()
			defer s.mu.Unlock()
			r := s.db.run(j.ID)
			if ctx.Err() != nil || s.activity[j.ID] != activity || r == nil || r.StartedAt != started || r.FinishedAt != nil {
				return nil
			}
			return reportLocations(s.db.Runs, r, out)
		}
	}
	if cfg.MergedDiscussions {
		runner.PriorReviews = func(baseRef string, restricted bool) []review.PriorReview {
			s.mu.Lock()
			defer s.mu.Unlock()
			if ctx.Err() != nil || s.activity[j.ID] != activity {
				return nil
			}
			return priorReviews(s.db.Runs, p, j.Number, baseRef, restricted, now)
		}
	}
	if j.Reason == maintenanceReason {
		runner.MaintenanceBranch = p.Branch
	}
	s.mu.Unlock()
	outcome := s.execute(ctx, runner, j)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activity[j.ID] != activity {
		return
	}
	delete(s.activity, j.ID)
	r := s.db.run(j.ID)
	if r == nil || r.StartedAt != started {
		return
	}
	if r.FinishedAt == nil {
		end := time.Now().UTC()
		if ctx.Err() != nil {
			outcome.Status, outcome.Message = "canceled", "The job was canceled or superseded."
			withholdUnverifiedResults(&outcome)
		}
		outcome.Memory = outcome.Memory.Summary()
		if j.Reason == maintenanceReason {
			valid := s.mapCurrent(s.maintenanceJob(j.ID)) && outcome.MemoryVerified && outcome.Map != nil &&
				outcome.Map.Base == j.Head && outcome.Map.Head == "" && (outcome.Status == "completed" || outcome.Status == "partial")
			if valid {
				s.endMaintenance(j.ID, "refreshed")
			} else {
				outcome.Map, outcome.MemoryVerified = nil, false
				if outcome.Status == "completed" || outcome.Status == "partial" {
					outcome.Status, outcome.Message = "failed", "The automatic map update could not verify the current revision and memory."
				}
				s.endMaintenance(j.ID, "incomplete")
			}
		}
		r.Outcome, r.FinishedAt = outcome, &end
		r.StageTimes = activity.completedTimes(started, end)
		if j.Number > 0 && j.Head == "" && r.Head != "" && p.Polling {
			j.Head = r.Head
			s.db.reserveWatch(p, j)
		}
		// A PR overlay belongs only to its run. Never replace a default-branch
		// map in project state with an unmerged change.
		if j.Number == 0 && outcome.Map != nil && (outcome.Status == "completed" || outcome.Status == "partial") {
			if current := s.db.project(id); current != nil && current.Branch == p.Branch && strings.EqualFold(current.Repo, p.Repo) {
				current.Map, current.MapAt = outcome.Map, &end
			}
		}
		s.persist()
	} else if r.Status == "canceled" && j.Number > 0 {
		s.settleCanceledUsage(r, p, j, outcome)
	}
}

func withholdUnverifiedResults(o *review.Outcome) {
	o.SinceReview = nil
	o.LostTests = nil
	o.TestFocus = nil
	o.CheckDecision = nil
	o.DiscussionGate = nil
	o.Findings = nil
	o.UnsavedFindings = 0
	o.Unresolved, o.UnresolvedHigh, o.Unconfirmed = 0, 0, nil
	o.SummaryComplete = false
}

// Cancellation closes the run immediately, while the worker can still be
// collecting its final usage. Under Service.mu, replace the numeric totals
// for this dispatch only. The cancellation time, reason and results stay put.
func (s *Service) settleCanceledUsage(r *Run, p Project, j webhook.Job, final review.Outcome) {
	live := s.db.project(p.ID)
	if live == nil || live.scope() != p.scope() || r.ProjectID != p.ID || r.Repo != p.Repo ||
		r.Number != j.Number || r.Reason != j.Reason ||
		j.Head != "" && r.Head != "" && j.Head != r.Head ||
		final.Head != "" && (r.Head != "" && final.Head != r.Head || j.Head != "" && final.Head != j.Head) {
		return
	}
	if min(final.Workers, final.InputTokens, final.OutputTokens, final.ReasoningTokens, final.ProviderTurns, final.Cutoffs) < 0 ||
		final.ReasoningTokens > final.OutputTokens || final.Cutoffs > final.ProviderTurns ||
		final.CostUSD < 0 || math.IsNaN(final.CostUSD) || math.IsInf(final.CostUSD, 0) {
		return
	}
	// A worker interrupted before receiving usage cannot correct a prior
	// snapshot. Never add the live overlay or a second copy of earlier passes.
	if final.Workers == 0 && final.InputTokens == 0 && final.OutputTokens == 0 && final.ProviderTurns == 0 && final.CostUSD == 0 {
		return
	}
	r.Workers, r.InputTokens, r.OutputTokens = final.Workers, final.InputTokens, final.OutputTokens
	r.ReasoningTokens, r.ProviderTurns, r.Cutoffs = final.ReasoningTokens, final.ProviderTurns, final.Cutoffs
	r.CostUSD = final.CostUSD
	s.persist()
}
