package console

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/watchschedule"
	"github.com/anemos-labs/argus/internal/watchstate"
	"github.com/anemos-labs/argus/internal/webhook"
)

// A single outbound reader per deployment. All mutating methods except run
// are called under Service.mu. The scheduler tracks timing, never authority.
type reviewWatch struct {
	schedule *watchschedule.Scheduler
	read     func(context.Context, *github.App, Project) (github.WatchList, error)
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	active   *watchRequest
}

type watchRequest struct {
	ctx     context.Context
	cancel  context.CancelFunc
	claim   watchschedule.Claim
	app     *github.App
	project Project
}

func watchPulls(ctx context.Context, app *github.App, p Project) (github.WatchList, error) {
	reader, err := app.InboxClientFor(ctx, p.Installation, p.Repo)
	if err != nil {
		return github.WatchList{}, err
	}
	return reader.WatchPullRequests(ctx, p.Repo, p.RepositoryID)
}

func newReviewWatch(parent context.Context) *reviewWatch {
	ctx, cancel := context.WithCancel(parent)
	return &reviewWatch{ctx: ctx, cancel: cancel, schedule: watchschedule.New(), read: watchPulls}
}

func (s *Service) pollEligible(p Project) bool {
	return p.Polling && p.Private && p.Automatic && s.cfg.Review.FileOnly && s.canStart(p, 1)
}

// No loop or network access is needed until a project explicitly opts in.
func (s *Service) wakeWatch() {
	w := s.watcher
	if w == nil || s.closing || w.ctx.Err() != nil {
		return
	}
	if w.done != nil {
		w.schedule.Wake()
		return
	}
	for _, p := range s.db.Projects {
		if s.pollEligible(p) {
			w.done = make(chan struct{})
			go s.watchLoop(w)
			return
		}
	}
}

func (w *reviewWatch) forget(id string) {
	if w == nil {
		return
	}
	if w.active != nil && w.active.project.ID == id {
		w.active.cancel()
		w.active = nil
	}
	w.schedule.Forget(id)
}

// A pause drops the baseline but never the deduplication record. A later
// resume cannot surprise an operator by draining a backlog of old changes.
func (db *catalog) pauseWatch(id string) {
	if ledger, ok := db.Watches[id]; ok {
		ledger.Pause()
		db.Watches[id] = ledger
	}
}

func (s *Service) pauseWatches() {
	for _, p := range s.db.Projects {
		if p.Polling {
			s.db.pauseWatch(p.ID)
			s.watcher.forget(p.ID)
		}
	}
}

// Prepare catalog-side changes before commit. Only invalidate outstanding
// claims after the catalog has been saved. A map refresh leaves polling alone.
func (s *Service) watchChanges(next *catalog) []string {
	var changed []string
	for _, prior := range s.db.Projects {
		if !prior.Polling && len(s.db.Watches) == 0 {
			continue
		}
		curr := next.project(prior.ID)
		switch {
		case curr == nil:
			delete(next.Watches, prior.ID)
		case !prior.Polling:
			continue
		case !reflect.DeepEqual(approvalProject(prior), approvalProject(*curr)):
			next.pauseWatch(prior.ID)
		default:
			continue
		}
		changed = append(changed, prior.ID)
	}
	return changed
}

func (s *Service) nextWatch(w *reviewWatch, now time.Time) (*watchRequest, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || w.ctx.Err() != nil {
		return nil, 0
	}
	eligible := make([]string, 0, len(s.db.Projects))
	var reset time.Duration
	for _, p := range s.db.Projects {
		if s.pollEligible(p) {
			if until := s.db.blockedUntil(p, now); !until.IsZero() {
				if delay := until.Sub(now); reset == 0 || delay < reset {
					reset = delay
				}
				continue
			}
			eligible = append(eligible, p.ID)
		}
	}
	claim, wait := w.schedule.Next(now, eligible)
	if claim.ID == "" {
		if reset > 0 && (wait == 0 || reset < wait) {
			wait = reset
		}
		return nil, wait
	}
	ctx, cancel := context.WithTimeout(w.ctx, 30*time.Second)
	req := &watchRequest{ctx: ctx, cancel: cancel, claim: claim, app: s.app, project: approvalProject(*s.db.project(claim.ID))}
	w.active = req
	return req, 0
}

func (s *Service) watchLoop(w *reviewWatch) {
	defer close(w.done)
	for w.ctx.Err() == nil {
		req, delay := s.nextWatch(w, time.Now())
		if req != nil {
			list, err := w.read(req.ctx, req.app, req.project)
			s.finishWatch(w, req, list, err, time.Now())
			req.cancel()
			continue
		}
		var timer *time.Timer
		var tick <-chan time.Time
		if delay > 0 {
			timer = time.NewTimer(delay)
			tick = timer.C
		}
		select {
		case <-w.ctx.Done():
		case <-w.schedule.Changed():
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (s *Service) finishWatch(w *reviewWatch, req *watchRequest, list github.WatchList, readErr error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.active != req {
		return
	}
	w.active = nil
	ok, reason := s.applyWatch(req, list, readErr)
	w.schedule.Complete(now, req.claim, ok, reason)
}

func (s *Service) applyWatch(req *watchRequest, list github.WatchList, readErr error) (bool, string) {
	p := s.db.project(req.project.ID)
	if p == nil || !s.pollEligible(*p) || s.app != req.app || !reflect.DeepEqual(req.project, approvalProject(*p)) ||
		!s.db.blockedUntil(*p, time.Now()).IsZero() {
		return false, "stale"
	}
	if readErr != nil || req.ctx.Err() != nil {
		return false, "unavailable"
	}
	// The catalog can store 64-character object IDs, but the review worker
	// only checks out 40-character heads. Do not baseline or reserve any part
	// of a snapshot that offers an unsupported revision for execution.
	if len(list.Pulls) > github.MaxWatchPulls {
		return false, "incomplete"
	}
	for _, pr := range list.Pulls {
		if pr.Eligible && len(pr.Head) != 40 {
			return false, "incomplete"
		}
	}
	ledger := s.db.Watches[p.ID]
	baseline := !ledger.Ready
	pending, err := ledger.Observe(list)
	if errors.Is(err, watchstate.ErrCapacity) {
		return false, "capacity"
	}
	if err != nil {
		return false, "incomplete"
	}
	if baseline {
		next := s.db.clone()
		next.setWatch(p.ID, ledger)
		if !s.commit(next) {
			return false, "storage"
		}
		return true, "baseline"
	}
	if len(pending) == 0 {
		return true, "current"
	}
	if s.projectBusy(*p) {
		return true, "busy"
	}
	// Choose the oldest pending PR number first. Limit each check to one
	// review. Re-read every other head on a later complete GitHub snapshot.
	job := webhook.Job{Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Reason: "poll"}
	for i := len(pending) - 1; i >= 0; i-- {
		job.Number, job.Head = pending[i].Number, pending[i].Head
		if s.canReserveStart(*p, job, time.Now()) {
			break
		}
		if i == 0 {
			return true, "current"
		}
	}
	switch s.enqueueDetail(*p, job) {
	case enqueueBusy:
		return true, "busy"
	case enqueueDuplicate:
		return true, "current"
	case enqueueQueued:
		if len(pending) > 1 {
			return true, "limited"
		}
		return true, "queued"
	default:
		return false, "storage"
	}
}

func (db *catalog) setWatch(id string, state watchstate.State) {
	if db.Watches == nil {
		db.Watches = make(map[string]watchstate.State)
	}
	db.Watches[id] = state
}

// Reserve in the SAME durable transaction as the queued run. An interrupted
// job remains visible after a restart. A manual retry is always explicit.
func (db *catalog) reserveWatch(p Project, j webhook.Job) bool {
	poll := j.Reason == "poll"
	if !p.Polling || j.Number <= 0 || j.Head == "" {
		return !poll
	}
	ledger := db.Watches[p.ID]
	if poll && !ledger.Ready {
		return false
	}
	reserved, err := ledger.Reserve(j.Number, j.Head)
	if err == nil && reserved {
		db.setWatch(p.ID, ledger)
		return true
	}
	return !poll
}

type watchView struct {
	Reason      string     `json:"reason"`
	InFlight    bool       `json:"inFlight"`
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
	NextDue     *time.Time `json:"nextDue,omitempty"`
	LastCheck   *time.Time `json:"lastCheck,omitempty"`
	Failures    int        `json:"failures"`
	Seen        int        `json:"seen"`
	Limit       int        `json:"limit"`
	Baseline    bool       `json:"baseline"`
}

// The administrative view contains no PR numbers, heads, titles, identities,
// request URLs or provider errors from the private discovery operation.
func (s *Service) watchViews() map[string]*watchView {
	views := make(map[string]*watchView)
	stamp := func(value time.Time) *time.Time {
		if value.IsZero() {
			return nil
		}
		utc := value.UTC()
		return &utc
	}
	for _, p := range s.db.Projects {
		if !p.Polling {
			continue
		}
		l := s.db.Watches[p.ID]
		v := &watchView{Seen: len(l.Seen), Limit: watchstate.MaxRevisions, Baseline: l.Ready}
		if w := s.watcher; w != nil {
			if status, ok := w.schedule.Status(p.ID); ok {
				v.Reason, v.InFlight, v.Failures = status.Reason, status.InFlight, status.Failures
				v.LastCheck, v.LastSuccess, v.NextDue = stamp(status.LastCheck), stamp(status.LastSuccess), stamp(status.NextDue)
			}
		}
		views[p.ID] = v
	}
	return views
}
