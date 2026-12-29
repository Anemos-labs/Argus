package console

import (
	"time"

	"github.com/anemos-labs/argus/internal/reviewlimit"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Remote starts share one project budget across outbound checks, signed PR
// actions and signed commands. A console approval is always revision-bound.
func remotePR(number int, reason string) bool {
	return number > 0 && reason != "manual"
}

func (p Project) limit() int {
	if p.DailyLimit == 0 {
		return reviewlimit.Default
	}
	return p.DailyLimit
}

func (p Project) allowsRemote(reason string) bool {
	if !p.Enabled || !p.Private {
		return false
	}
	switch reason {
	case "command":
		return p.AllowCommands
	case "poll":
		return p.Automatic && p.Polling
	case "opened", "synchronize", "reopened", "ready_for_review":
		return p.Automatic && !p.Polling
	}
	return false
}

func remoteKey(j webhook.Job) reviewlimit.Key {
	if (j.Reason == "command") != (j.CommentID > 0) || j.Approval != nil {
		return reviewlimit.Key{}
	}
	return reviewlimit.Key{Number: j.Number, Head: j.Head, CommentID: j.CommentID}
}

type usageView struct {
	Used    int       `json:"used"`
	Pending int       `json:"pending"`
	Limit   int       `json:"limit"`
	ResetAt time.Time `json:"resetAt"`
	Blocked bool      `json:"blocked"`
}

func (db *catalog) pendingStarts(id string) int {
	count := 0
	for _, run := range db.Runs {
		if run.ProjectID == id && run.StartedAt == nil && run.FinishedAt == nil && remotePR(run.Number, run.Reason) {
			count++
		}
	}
	return count
}

// Never expose stored keys, delivery metadata or comment IDs to the UI.
func (db *catalog) usageView(p Project, now time.Time) *usageView {
	u := db.AutomaticUsage[p.ID]
	used, pending := u.Used(now), db.pendingStarts(p.ID)
	if !p.Automatic && !p.AllowCommands && used+pending == 0 {
		return nil
	}
	return &usageView{Used: used, Pending: pending, Limit: p.limit(), ResetAt: u.ResetAt(now),
		Blocked: used+pending >= p.limit() || u.Day > now.UTC().Format(time.DateOnly)}
}

// A pending job can be canceled or replaced before dispatch. Only actual
// starts suspend the reader until the next UTC day.
func (db *catalog) blockedUntil(p Project, now time.Time) time.Time {
	u := db.AutomaticUsage[p.ID]
	if u.Used(now) >= p.limit() || u.Day > now.UTC().Format(time.DateOnly) {
		return u.ResetAt(now)
	}
	return time.Time{}
}

// Called under Service.mu. New remote events can replace one waiting job on
// the same PR even when all remaining slots are tentatively reserved. The
// final decision is always made again under this lock at worker dispatch.
func (s *Service) canReserveStart(p Project, j webhook.Job, now time.Time) bool {
	u := s.db.AutomaticUsage[p.ID]
	key := remoteKey(j)
	if !p.allowsRemote(j.Reason) || u.Check(now, p.limit(), key) != nil {
		return false
	}
	reserved := s.db.pendingStarts(p.ID)
	if reserved == 0 {
		return true
	}
	waiting, dispatching := s.q.Snapshot()
	for i, list := range [][]webhook.Job{waiting, dispatching} {
		for _, other := range list {
			if j.Installation != other.Installation || j.RepositoryID != other.RepositoryID || j.Number != other.Number || !remotePR(other.Number, other.Reason) {
				continue
			}
			r := s.db.run(other.ID)
			if r == nil || r.FinishedAt != nil || r.StartedAt != nil {
				continue
			}
			if remoteKey(other) == key {
				return false
			}
			if i == 0 {
				reserved--
			}
		}
	}
	return u.Used(now)+reserved < p.limit()
}

// Persist a start in the same catalog transaction as StartedAt. An uncertain
// or interrupted execution is never refunded. Manual jobs and map refreshes
// cannot pass through this path. The caller discards all pre-commit pointers.
func (s *Service) startRemote(p Project, j webhook.Job, now time.Time) bool {
	usage, err := s.db.AutomaticUsage[p.ID].Spend(now, p.limit(), remoteKey(j))
	if err != nil {
		s.db.finish(j.ID, "skipped", "The daily review limit applies or this request was already started. Check project usage.")
		s.persist()
		return false
	}
	next := s.db.clone()
	if next.AutomaticUsage == nil {
		next.AutomaticUsage = make(map[string]reviewlimit.Usage)
	}
	next.AutomaticUsage[p.ID] = usage
	blocked := usage.Used(now) >= p.limit() && p.Polling
	if blocked {
		next.pauseWatch(p.ID)
	}
	r := next.run(j.ID)
	r.StartedAt, r.Status, r.Message = &now, "running", "Checking repository access."
	if !s.commit(next) {
		s.db.finish(j.ID, "canceled", "Could not save the review start. No provider work was authorized.")
		s.persist()
		return false
	}
	if blocked {
		s.watcher.forget(p.ID)
		s.wakeWatch()
	}
	return true
}
