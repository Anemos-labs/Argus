package console

import (
	"context"
	"errors"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/mapcheck"
	"github.com/anemos-labs/argus/internal/webhook"
)

const maintenanceReason = "map_refresh"
const checkSpacing = 30 * time.Second

// One low-priority reader per service, independent of model availability.
// Only an explicitly opted-in private project can wake it. Service.mu
// protects all fields except the context and the notification channels.
type mapMaintenance struct {
	ctx      context.Context
	cancel   context.CancelFunc
	changed  chan struct{}
	done     chan struct{}
	earliest time.Time
	active   *mapProbe
	job      *mapProbe
	read     func(context.Context, *github.App, Project) (string, error)
}

type mapProbe struct {
	ctx     context.Context
	cancel  context.CancelFunc
	project Project
	app     *github.App
	jobID   string
	dirty   bool
}

func readDefaultHead(ctx context.Context, app *github.App, p Project) (string, error) {
	reader, err := app.ReadOnlyClientFor(ctx, p.Installation, p.Repo)
	if err != nil {
		return "", err
	}
	return reader.MaintenanceHead(ctx, p.Repo, p.RepositoryID, p.Branch)
}

func newMaintenance(parent context.Context) *mapMaintenance {
	ctx, cancel := context.WithCancel(parent)
	return &mapMaintenance{ctx: ctx, cancel: cancel, changed: make(chan struct{}, 1), read: readDefaultHead}
}

func (s *Service) mapEligible(p Project) bool {
	return p.MapRefresh && p.Private && p.Branch != "" && s.canStart(p, 0)
}

// Changes to model preferences never authorize a new branch or project.
func (s *Service) mapCurrent(req *mapProbe) bool {
	if req == nil || req.app != s.app {
		return false
	}
	p := s.db.project(req.project.ID)
	return p != nil && s.mapEligible(*p) && p.scope() == req.project.scope() && p.Branch == req.project.Branch
}

func (m *mapMaintenance) signal() {
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

func (s *Service) wakeMaintenance() {
	m := s.maintenance
	if m == nil || s.closing || m.ctx.Err() != nil {
		return
	}
	if m.done != nil {
		if m.active != nil && !s.mapCurrent(m.active) {
			m.active.cancel()
			m.active = nil
		}
		if m.job != nil && !s.mapCurrent(m.job) {
			// Dropping the claim is irreversible even if the identical
			// settings are restored before a worker gets its turn.
			id := m.job.jobID
			m.job = nil
			s.q.CancelID(id)
			s.db.finish(id, "canceled", "The project's map authorization changed.")
			s.persist()
		}
		m.signal()
		return
	}
	for _, p := range s.db.Projects {
		if s.mapEligible(p) {
			m.done = make(chan struct{})
			go s.maintenanceLoop(m)
			return
		}
	}
}

// Respect actual due dates, including backoff after restarts. Space probes
// across the deployment and leave capacity for PR jobs already in the queue.
func (s *Service) nextMapProbe(m *mapMaintenance, now time.Time) (*mapProbe, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || m.ctx.Err() != nil || m.active != nil || m.job != nil {
		return nil, 0
	}
	var chosen *Project
	var due time.Time
	for i := range s.db.Projects {
		p := &s.db.Projects[i]
		if !s.mapEligible(*p) {
			continue
		}
		at := s.db.MapChecks[p.ID].NextDue
		if chosen == nil || at.Before(due) || at.Equal(due) && p.ID < chosen.ID {
			chosen, due = p, at
		}
	}
	if chosen == nil {
		return nil, 0
	}
	if m.earliest.After(due) {
		due = m.earliest
	}
	if due.After(now) {
		return nil, due.Sub(now)
	}
	waiting, running := s.q.Snapshot()
	if len(waiting) > 0 || len(running) >= s.cfg.Workers {
		return nil, checkSpacing
	}
	m.earliest = now.Add(checkSpacing)
	if s.projectBusy(*chosen) {
		s.recordProbe(chosen.ID, now, "busy", false)
		return nil, checkSpacing
	}
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	m.active = &mapProbe{ctx: ctx, cancel: cancel, app: s.app, project: *chosen}
	return m.active, 0
}

func (s *Service) maintenanceLoop(m *mapMaintenance) {
	defer close(m.done)
	for m.ctx.Err() == nil {
		req, delay := s.nextMapProbe(m, time.Now())
		if req != nil {
			head, err := m.read(req.ctx, req.app, req.project)
			reason := "unavailable"
			if err == nil && req.ctx.Err() == nil {
				reason = s.checkEvidence(req.ctx, req.project, head, time.Now())
			}
			s.finishMapProbe(m, req, head, reason, time.Now())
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
		case <-m.ctx.Done():
		case <-m.changed:
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// Run outside the service lock. An unchanged branch alone cannot prove
// that the saved index still exists or that every project note is current.
func (s *Service) checkEvidence(ctx context.Context, p Project, head string, now time.Time) string {
	if len(head) != 40 {
		return "unavailable"
	}
	if p.Map == nil || p.Map.Base != head || p.Map.Head != "" {
		return "refresh"
	}
	notes, err := s.mem.List(p.scope())
	if err != nil {
		return "storage"
	}
	if mapcheck.NeedsRefresh(notes, now, head) {
		return "refresh"
	}
	ok, err := codemap.MatchesBase(ctx, codemap.Request{
		CacheDir: s.cfg.Review.CacheDir, Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Base: head,
	})
	if errors.Is(err, codemap.ErrPartialMap) {
		if p.Map.Partial {
			return "current"
		}
		return "refresh"
	}
	if err != nil {
		return "storage"
	}
	if !ok || p.Map.Partial {
		return "refresh"
	}
	return "current"
}

func (s *Service) finishMapProbe(m *mapMaintenance, req *mapProbe, head, reason string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.active != req {
		return
	}
	m.active = nil
	if !s.mapCurrent(req) || m.ctx.Err() != nil {
		return
	}
	p := *s.db.project(req.project.ID)
	if req.ctx.Err() != nil {
		reason = "unavailable"
	} else if s.projectBusy(p) || p.Map != req.project.Map {
		reason = "busy"
	}
	if reason == "refresh" {
		j := webhook.Job{Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Number: 0, Head: head, Reason: maintenanceReason}
		switch s.enqueueDetail(p, j) {
		case enqueueQueued:
			req.jobID = s.db.Runs[0].ID
			m.job = req
			return
		case enqueueFailed:
			reason = "storage"
		default:
			reason = "busy"
		}
	}
	s.recordProbe(p.ID, now, reason, req.dirty)
}

func (db *catalog) putMapCheck(id string, state mapcheck.State) {
	if db.MapChecks == nil {
		db.MapChecks = make(map[string]mapcheck.State)
	}
	db.MapChecks[id] = state
}

func (s *Service) recordProbe(id string, now time.Time, reason string, dirty bool) {
	before := s.db.MapChecks[id]
	state := before.Complete(now, reason)
	if dirty {
		state = state.Expedite(now)
	}
	s.db.putMapCheck(id, state)
	if !s.persist() {
		// Retain backoff in memory even when the state directory is full.
		s.db.putMapCheck(id, before.Complete(now, "storage"))
	}
}

// Note changes during a check are not necessarily included in its proof.
// Request a short follow-up after successful completion. Never extend a
// human renewal deadline or turn a shared policy into a project assertion.
func (s *Service) noteChanged(p Project) {
	m := s.maintenance
	if m == nil || !p.MapRefresh {
		return
	}
	if m.active != nil && m.active.project.ID == p.ID {
		m.active.dirty = true
	}
	if m.job != nil && m.job.project.ID == p.ID {
		m.job.dirty = true
	}
	state := s.db.MapChecks[p.ID]
	if early := state.Expedite(time.Now()); early != state {
		s.db.putMapCheck(p.ID, early)
		s.persist()
		m.signal()
	}
}

func (s *Service) maintenanceJob(id string) *mapProbe {
	m := s.maintenance
	if m == nil || m.job == nil || m.job.jobID != id {
		return nil
	}
	return m.job
}

// Caller persists the deadline together with the final review history.
func (s *Service) endMaintenance(id, reason string) {
	req := s.maintenanceJob(id)
	if req == nil {
		return
	}
	s.maintenance.job = nil
	s.maintenance.signal()
	if !s.mapCurrent(req) {
		return
	}
	key := req.project.ID
	now := time.Now()
	state := s.db.MapChecks[key].Complete(now, reason)
	if req.dirty {
		state = state.Expedite(now)
	}
	s.db.putMapCheck(key, state)
}
