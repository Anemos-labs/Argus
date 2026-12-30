package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/watchstate"
	"github.com/anemos-labs/argus/internal/webhook"
)

const (
	watchID       = "71-701"
	watchPath     = "/api/projects/" + watchID + "/"
	watchSettings = watchPath + "settings"
)

// Drive claims one by one at a synthetic clock. No timer, real installation
// or worker is involved. All API requests use the authenticated test console.
type watchFixture struct {
	*githubConsole
	w      *reviewWatch
	now    time.Time
	policy Policy
}

func watchConsole(t *testing.T) *watchFixture {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, watchID)
	c := &watchFixture{githubConsole: f, policy: p.Policy, now: time.Now()}
	c.policy.Automatic, c.policy.Polling = true, true
	c.attach()
	c.call(watchSettings, c.policy, 200)
	return c
}

func (f *watchFixture) attach() {
	f.s.cfg.Review.FileOnly = true
	f.w = newReviewWatch(f.t.Context())
	f.w.done = make(chan struct{})
	close(f.w.done)
	f.w.read = func(context.Context, *github.App, Project) (github.WatchList, error) {
		panic("unexpected network call")
	}
	f.s.watcher = f.w
}

func watchList(letters ...string) github.WatchList {
	list := github.WatchList{Pulls: []github.WatchPull{}}
	for i, letter := range letters {
		list.Pulls = append(list.Pulls, github.WatchPull{Number: 10 - i, Head: strings.Repeat(strings.ToLower(letter), 40), Eligible: letter == strings.ToLower(letter)})
	}
	return list
}

func (f *watchFixture) begin() *watchRequest {
	f.t.Helper()
	f.now = f.now.Add(time.Hour)
	req, wait := f.s.nextWatch(f.w, f.now)
	if req == nil || req.claim.ID != watchID || wait != 0 {
		f.t.Fatal("expected a single due project")
	}
	return req
}

func (f *watchFixture) check(list github.WatchList, want string) *watchView {
	f.t.Helper()
	req := f.begin()
	f.s.finishWatch(f.w, req, list, nil, f.now)
	req.cancel()
	f.s.mu.Lock()
	status := f.s.watchViews()[watchID]
	f.s.mu.Unlock()
	if status == nil || status.Reason != want || status.NextDue == nil || !status.NextDue.After(f.now) || status.InFlight {
		f.t.Fatalf("wanted %s, got %+v", want, status)
	}
	return status
}

func (f *watchFixture) complete(number int, char string) {
	f.t.Helper()
	ev := f.next()
	if ev.job.Number != number || ev.job.Reason != "poll" || ev.job.Head != strings.Repeat(char, 40) || ev.job.Approval != nil || !ev.cfg.FileOnly || ev.job.Repo != "Atlas/Beacon" {
		f.t.Fatal("wrong outbound admission")
	}
	ev.result <- review.Outcome{Status: "completed", Head: ev.job.Head}
	f.idle()
}

func TestWatchBaselineAndRestart(t *testing.T) {
	f := watchConsole(t)
	list := watchList("a", "B", "C")
	truncated := list
	truncated.Partial = true
	if v := f.check(truncated, "incomplete"); v.Baseline || v.Seen != 0 || v.LastSuccess != nil || v.Failures != 1 {
		t.Fatal("truncated list used as baseline")
	}
	if v := f.check(list, "baseline"); !v.Baseline || v.Seen != 1 || v.LastSuccess == nil || v.Failures != 0 {
		t.Fatal("missing silent baseline")
	}
	raw := f.call("/api/state", nil, 200)
	if !bytes.Contains(raw, []byte(`"watchStatus"`)) || bytes.Contains(raw, []byte("watchReceipts")) || bytes.Contains(raw, []byte(strings.Repeat("a", 40))) {
		t.Fatal("private receipts leaked")
	}
	if len(f.state().Runs) != 0 {
		t.Fatal("old PRs started on enable")
	}
	f.check(list, "current")
	// Two eligible heads, including an existing draft that is now ready.
	f.check(watchList("d", "b", "C"), "limited")
	f.check(watchList("d", "b", "C"), "busy")
	f.complete(9, "b")
	f.check(watchList("d", "b", "C"), "queued")
	f.complete(10, "d")
	f.check(watchList("a", "b", "C"), "current")
	f.s.Close()
	f.open()
	f.attach()
	if v := f.check(watchList("d", "b", "C"), "current"); v.Seen != 3 {
		t.Fatal("lost receipts at restart")
	}
	if len(f.state().Runs) != 2 {
		t.Fatal("duplicate billing after restart or rollback")
	}
	f.check(watchList("e", "b", "C"), "queued")
	ev := f.next()
	// Simulate the next process reading the saved catalog before any result
	// has been published. Both the run and its reservation must be durable.
	db, err := load(f.cfg.State)
	if err != nil || db.Runs[0].ID != ev.job.ID || db.Runs[0].Status != "canceled" || len(db.Watches[watchID].Seen) != 4 {
		t.Fatal("inconsistent durable admission")
	}
	ev.result <- review.Outcome{Status: "failed", Head: ev.job.Head}
	f.idle()
	f.check(watchList("e", "b", "C"), "current")
	if len(f.state().Runs) != 3 {
		t.Fatal("failed job retried automatically")
	}
}

func TestWatchAdmissionScope(t *testing.T) {
	f := watchConsole(t)
	f.register(71, "Atlas/Library", 200)
	f.call("/api/projects/71-702/settings", f.policy, 409)
	invalid := f.policy
	invalid.Automatic = false
	f.call(watchSettings, invalid, 400)
	f.s.cfg.Review.FileOnly = false
	f.call(watchSettings, f.policy, 409)
	f.s.cfg.Review.FileOnly = true
	f.check(watchList(), "baseline")
	hook := webhook.Job{Installation: 71, RepositoryID: 701, Repo: "Atlas/Beacon", Reason: "opened", Number: 10, Head: strings.Repeat("a", 40)}
	if !f.s.admit(hook) || len(f.state().Runs) != 0 {
		t.Fatal("signed event duplicated polling")
	}
	f.manual(watchPath, 10)
	ev := f.next()
	if ev.job.Reason != "manual" || ev.job.Approval == nil {
		t.Fatal("lost manual authorization")
	}
	ev.result <- review.Outcome{Status: "completed", Head: ev.job.Head}
	f.idle()
	f.check(watchList("d"), "current")
	if len(f.state().Runs) != 1 {
		t.Fatal("manual head billed twice")
	}
	f.policy.Polling = false
	f.call(watchSettings, f.policy, 200)
	if req, wait := f.s.nextWatch(f.w, f.now.Add(time.Hour)); req != nil || wait != 0 {
		t.Fatal("webhook project still polled")
	}
	if !f.s.admit(hook) {
		t.Fatal("event unavailable after mode switch")
	}
	ev = f.next()
	ev.result <- review.Outcome{Status: "completed", Head: ev.job.Head}
	f.idle()
}

func TestWatchInvalidation(t *testing.T) {
	for _, action := range []string{"disable", "pause", "policy", "remove", "cancel", "error", "app"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f := watchConsole(t)
			f.check(watchList(), "baseline")
			req := f.begin()
			defer req.cancel()
			var failure error
			switch action {
			case "disable":
				off := f.policy
				off.Enabled = false
				f.call(watchSettings, off, 200)
				f.call(watchSettings, f.policy, 200)
			case "pause":
				f.call("/api/model/pause", struct{}{}, 200)
				f.s.mu.Lock()
				rev := f.s.db.ModelPause
				f.s.mu.Unlock()
				f.call("/api/model/resume", map[string]string{"revision": rev}, 200)
			case "policy":
				f.policy.Depth = "deep"
				f.call(watchSettings, f.policy, 200)
			case "remove":
				f.call(watchPath+"remove", map[string]any{"repo": "Atlas/Beacon", "confirm": true}, 200)
				f.register(71, "Atlas/Beacon", 200)
				f.call(watchSettings, f.policy, 200)
			case "cancel":
				req.cancel()
			case "error":
				failure = errors.New("private-fixture-error")
			case "app":
				f.s.mu.Lock()
				f.s.app = &github.App{}
				f.s.mu.Unlock()
			}
			f.s.finishWatch(f.w, req, watchList("a"), failure, f.now)
			if len(f.state().Runs) != 0 {
				t.Fatal("stale poll admitted after change")
			}
			if action == "cancel" || action == "error" || action == "app" {
				return
			}
			if req.ctx.Err() == nil {
				t.Fatal("old request still active")
			}
			f.check(watchList("b"), "baseline")
			if len(f.state().Runs) != 0 {
				t.Fatal("re-enabled project drained backlog")
			}
		})
	}
}

func TestWatchFailedCommitAndLedger(t *testing.T) {
	f := watchConsole(t)
	f.check(watchList(), "baseline")
	old := f.s.cfg.State
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	f.s.cfg.State = blocked
	if v := f.check(watchList("a"), "storage"); v.Seen != 0 {
		t.Fatal("failed commit retained a reservation")
	}
	f.s.cfg.State = old
	if len(f.state().Runs) != 0 {
		t.Fatal("started without a durable record")
	}
	for _, change := range []string{"bad revision", "missing project", "wrong mode", "ready without list"} {
		db := f.s.db.clone()
		switch change {
		case "bad revision":
			db.Watches[watchID] = watchstate.State{Seen: []watchstate.Revision{{Number: 3, Head: "invalid"}}}
		case "missing project":
			db.Projects = nil
		case "wrong mode":
			db.Projects[0].Polling = false
		case "ready without list":
			db.Watches[watchID] = watchstate.State{Ready: true}
		}
		dir := t.TempDir()
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := db.save(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := load(dir); err == nil {
			t.Fatal("accepted invalid stored watch state")
		}
	}
}

// Pin a synthetic worker in another installation. The single waiting slot
// remains deterministic without an API server, timer loop, or review engine.
func watchAdmissionFixture(t *testing.T) (*Service, *watchRequest) {
	t.Helper()
	p := Project{ID: watchID, Installation: 71, RepositoryID: 701, Repo: "Atlas/Beacon", Private: true, Branch: "main",
		Policy: Policy{Enabled: true, Automatic: true, Polling: true, Gate: "off", Depth: "standard", Team: 8,
			Budget: 1, TimeoutMinutes: 10, MemoryDays: 14}}
	s := &Service{
		cfg: Config{Live: true, State: t.TempDir(), Log: slog.New(slog.DiscardHandler), Review: review.Config{FileOnly: true}},
		app: &github.App{}, engine: true, db: catalog{Version: 1, Projects: []Project{p}},
	}
	if err := os.Chmod(s.cfg.State, 0700); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	s.q = queue.NewWithLimits(1, func(ctx context.Context, _ webhook.Job) {
		close(started)
		<-ctx.Done()
	}, queue.Limits{Waiting: 1})
	t.Cleanup(s.q.Close)
	if !s.q.TryAdd(webhook.Job{ID: "blocking", Installation: 72, RepositoryID: 801, Number: 1}) {
		t.Fatal("could not occupy worker")
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not start")
	}
	return s, &watchRequest{ctx: t.Context(), app: s.app, project: p}
}

func TestWatchUnsupportedHead(t *testing.T) {
	s, req := watchAdmissionFixture(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	list := watchList("b", "a")
	list.Pulls[1].Head = strings.Repeat("a", 64)
	if ok, why := s.applyWatch(req, list, nil); ok || why != "incomplete" || len(s.db.Watches) != 0 {
		t.Fatal("unsupported eligible head allowed a partial baseline")
	}
	list.Pulls[1].Eligible = false
	if ok, why := s.applyWatch(req, list, nil); !ok || why != "baseline" {
		t.Fatal("ineligible head prevented a valid baseline")
	}
	before := s.db.Watches[watchID].Clone()
	list.Pulls[0].Head = strings.Repeat("c", 40)
	list.Pulls[1].Eligible = true
	if ok, why := s.applyWatch(req, list, nil); ok || why != "incomplete" || len(s.db.Runs) != 0 || s.q.Len() != 0 ||
		!reflect.DeepEqual(s.db.Watches[watchID], before) {
		t.Fatal("a mixed snapshot reserved a head or queued work")
	}
}

func TestWatchQueueRejection(t *testing.T) {
	s, req := watchAdmissionFixture(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.q.TryAdd(webhook.Job{ID: "waiting", Installation: 71, RepositoryID: 702, Number: 2}) {
		t.Fatal("could not fill waiting slot")
	}
	// A first manual admission can create a receipt even before a baseline.
	manual := webhook.Job{Installation: 71, RepositoryID: 701, Reason: "manual", Number: 10, Head: strings.Repeat("b", 40)}
	if s.enqueue(req.project, manual) || len(s.db.Watches) != 0 || len(s.db.Runs) != 0 {
		t.Fatal("rejected manual job left a reservation behind")
	}
	if ok, why := s.applyWatch(req, watchList("a"), nil); !ok || why != "baseline" {
		t.Fatal("missing baseline")
	}
	before := s.db.Watches[watchID].Clone()
	if ok, why := s.applyWatch(req, watchList("b"), nil); !ok || why != "busy" {
		t.Fatal("queue backpressure reported as a save failure")
	}
	saved, err := load(s.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Runs) != 0 || len(s.db.Runs) != 0 ||
		!reflect.DeepEqual(saved.Watches[watchID], before) || !reflect.DeepEqual(s.db.Watches[watchID], before) {
		t.Fatal("rejection did not restore the prior ledger and run history together")
	}
	if !s.q.CancelID("waiting") {
		t.Fatal("waiting slot was lost")
	}
	s.db = saved
	if ok, why := s.applyWatch(req, watchList("b"), nil); !ok || why != "queued" {
		t.Fatal("the rejected head was lost across restart")
	}
	if ok, why := s.applyWatch(req, watchList("b"), nil); !ok || why != "current" ||
		s.q.Len() != 1 || len(s.db.Runs) != 1 || len(s.db.Watches[watchID].Seen) != 2 {
		t.Fatal("retry did not reserve exactly once")
	}
}

func TestWatchQueueDuplicate(t *testing.T) {
	s, req := watchAdmissionFixture(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	// The earlier job predates the watch and has no receipt yet.
	s.db.Projects[0].Polling = false
	job := webhook.Job{Installation: 71, RepositoryID: 701, Number: 10, Reason: "synchronize", Head: strings.Repeat("d", 40)}
	if !s.enqueue(s.db.Projects[0], job) {
		t.Fatal("could not queue earlier work")
	}
	id := s.db.Runs[0].ID
	s.db.Projects[0].Polling = true
	if ok, why := s.applyWatch(req, watchList(), nil); !ok || why != "baseline" {
		t.Fatal("missing empty baseline")
	}
	// Exercise queue coalescing with both a new and an existing receipt.
	for range 2 {
		if !s.enqueue(req.project, job) {
			t.Fatal("a duplicate should acknowledge the existing job")
		}
		waiting, _ := s.q.Snapshot()
		saved, err := load(s.cfg.State)
		if err != nil {
			t.Fatal(err)
		}
		if len(waiting) != 1 || waiting[0].ID != id || len(saved.Runs) != 1 || saved.Runs[0].ID != id ||
			len(s.db.Runs) != 1 || s.db.Runs[0].ID != id || !reflect.DeepEqual(saved.Watches, s.db.Watches) ||
			!reflect.DeepEqual(saved.Watches[watchID].Seen, []watchstate.Revision{{Number: job.Number, Head: job.Head}}) {
			t.Fatal("duplicate removed the original job, lost a receipt, or created a second run")
		}
	}
	if ok, why := s.applyWatch(req, watchList("d"), nil); !ok || why != "current" {
		t.Fatal("duplicate head remained eligible for another admission")
	}
}

func TestWatchLoopWakesAndCloses(t *testing.T) {
	f := newGitHubConsole(t)
	f.s.cfg.Review.FileOnly = true
	f.register(71, "Atlas/Beacon", 200)
	f.s.watcher = newReviewWatch(t.Context())
	w := f.s.watcher
	observed := make(chan string, 1)
	w.read = func(ctx context.Context, _ *github.App, p Project) (github.WatchList, error) {
		observed <- p.ID
		<-ctx.Done()
		return github.WatchList{}, ctx.Err()
	}
	policy := f.state().project(t, watchID).Policy
	f.call(watchSettings, policy, 200)
	if w.done != nil {
		t.Fatal("started without explicit opt-in")
	}
	policy.Automatic, policy.Polling = true, true
	f.call(watchSettings, policy, 200)
	select {
	case id := <-observed:
		if id != watchID {
			t.Fatal("wrong project")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no initial baseline request")
	}
	var state struct {
		Projects []struct {
			Watch *watchView `json:"watchStatus"`
		}
	}
	if json.Unmarshal(f.call("/api/state", nil, 200), &state) != nil || state.Projects[0].Watch == nil || !state.Projects[0].Watch.InFlight {
		t.Fatal("no check status")
	}
	f.s.Close()
	select {
	case <-w.done:
	default:
		t.Fatal("outbound reader outlived service")
	}
}
