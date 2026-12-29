package console

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/reviewlimit"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Exercise the authenticated wire view independently of its implementation.
// The private per-request identities belong only in the durable catalog.
type dailyTestUsage struct {
	Used    int       `json:"used"`
	Pending int       `json:"pending"`
	Limit   int       `json:"limit"`
	ResetAt time.Time `json:"resetAt"`
	Blocked bool      `json:"blocked"`
}

func dailyUsage(f *githubConsole, project string) dailyTestUsage {
	f.t.Helper()
	var state struct {
		Projects []struct {
			ID    string          `json:"id"`
			Usage json.RawMessage `json:"automaticUsage"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(f.call("/api/state", nil, 200), &state); err != nil {
		f.t.Fatal(err)
	}
	for _, p := range state.Projects {
		if p.ID != project {
			continue
		}
		var usage dailyTestUsage
		var fields map[string]json.RawMessage
		if json.Unmarshal(p.Usage, &usage) != nil || json.Unmarshal(p.Usage, &fields) != nil ||
			len(fields) != 5 || fields["used"] == nil || fields["pending"] == nil || fields["limit"] == nil ||
			fields["blocked"] == nil || fields["resetAt"] == nil {
			f.t.Fatal("expected only aggregate daily usage on the project")
		}
		return usage
	}
	f.t.Fatal("project missing from daily usage view")
	return dailyTestUsage{}
}

func requireDailyUsage(f *githubConsole, id string, used, pending, limit int) {
	f.t.Helper()
	before := time.Now().UTC()
	got := dailyUsage(f, id)
	after := time.Now().UTC()
	if got.Used != used || got.Pending != pending || got.Limit != limit || got.Blocked != (used+pending >= limit) {
		f.t.Fatalf("project %s got %+v, want used=%d pending=%d limit=%d", id, got, used, pending, limit)
	}
	if got.ResetAt.Location() != time.UTC || got.ResetAt != before.Truncate(24*time.Hour).Add(24*time.Hour) &&
		got.ResetAt != after.Truncate(24*time.Hour).Add(24*time.Hour) {
		f.t.Fatalf("expected next UTC midnight, got %s", got.ResetAt)
	}
}

func dailyProject(t *testing.T, limit int) (*githubConsole, Policy) {
	t.Helper()
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, "71-701").Policy
	p.Automatic, p.DailyLimit = true, limit
	f.call(atlasAPI+"settings", p, 200)
	return f, p
}

// Vary the signed body, so webhook receipt deduplication never stands in for
// per-project accounting of the same PR head or comment.
func dailyCommand(f *githubConsole, number, id, delivery int) {
	f.t.Helper()
	body := consoleDelivery("created", number, "")
	body["comment"].(map[string]any)["id"] = id
	body["fixture"] = delivery
	f.deliver("issue_comment", body, 202)
}

func dailyFinish(f *githubConsole, work consoleExecution) {
	f.t.Helper()
	work.result <- review.Outcome{Status: "completed", Head: work.job.Head}
	f.idle()
}

func TestDailyLimitCommandsPolicyAndExemptions(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, "71-701").Policy
	if p.AllowCommands || p.Automatic {
		t.Fatal("new projects must require explicit unattended review settings")
	}
	dailyCommand(f, 7, 31, 1)
	if len(f.state().Runs) != 0 {
		t.Fatal("comment command started without operator opt-in")
	}
	f.register(71, "Atlas/Library", 200)
	p.AllowCommands = true
	f.call("/api/projects/71-702/settings", p, 409)
	f.call(atlasAPI+"settings", p, 200)
	requireDailyUsage(f, "71-701", 0, 0, 4)
	for _, limit := range []int{-1, 101} {
		p.DailyLimit = limit
		f.call(atlasAPI+"settings", p, 400)
		requireDailyUsage(f, "71-701", 0, 0, 4)
	}
	for _, limit := range []int{100, 0} {
		p.DailyLimit = limit
		f.call(atlasAPI+"settings", p, 200)
		if limit == 0 {
			limit = 4
		}
		requireDailyUsage(f, "71-701", 0, 0, limit)
	}
	p.DailyLimit = 2
	f.call(atlasAPI+"settings", p, 200)
	dailyCommand(f, 7, 31, 2)
	work := f.next()
	if j := work.job; j.Number != 7 || j.Head != "" || j.Reason != "command" || j.CommentID != 31 || j.Approval != nil {
		t.Fatal("command must retain the comment identity without a revision or manual permit")
	}
	dailyFinish(f, work)
	dailyCommand(f, 7, 31, 3)
	requireDailyUsage(f, "71-701", 1, 0, 2)
	if len(f.state().Runs) != 1 {
		t.Fatal("same comment started twice despite a different delivery body")
	}
	dailyCommand(f, 7, 32, 4)
	dailyFinish(f, f.next())
	requireDailyUsage(f, "71-701", 2, 0, 2)
	p.Automatic = true
	f.call(atlasAPI+"settings", p, 200)
	f.deliver("pull_request", consoleDelivery("opened", 8, strings.Repeat("a", 40)), 202)
	dailyCommand(f, 7, 33, 5)
	if len(f.state().Runs) != 2 {
		t.Fatal("commands and automatic PRs must share one limit")
	}

	// The limit constrains unattended PRs only. An operator may still make
	// an explicit decision or index the trusted default branch.
	f.manual(atlasAPI, 7)
	manual := f.next()
	if manual.job.Approval == nil || manual.job.Reason != "manual" {
		t.Fatal("manual job lost its permit")
	}
	dailyFinish(f, manual)
	f.deliver("push", consoleDelivery("push", 0, strings.Repeat("b", 40)), 202)
	index := f.next()
	if index.job.Number != 0 || index.job.Reason != "push" {
		t.Fatal("expected a default branch map")
	}
	dailyFinish(f, index)
	requireDailyUsage(f, "71-701", 2, 0, 2)
}

func TestDailyLimitRejectsMalformedUnattendedRequests(t *testing.T) {
	f, p := dailyProject(t, 100)
	p.AllowCommands = true
	f.call(atlasAPI+"settings", p, 200)
	valid := strings.Repeat("a", 40)
	for _, j := range []webhook.Job{
		{Reason: "command"}, {Reason: "command", CommentID: -1},
		{Reason: "command", CommentID: 1, Head: valid}, {Reason: "command", Head: valid},
		{Reason: "opened"}, {Reason: "opened", CommentID: 1},
		{Reason: "opened", CommentID: 1, Head: valid},
		{Reason: "synchronize", Head: strings.ToUpper(valid)},
		{Reason: "reopened", Head: strings.Repeat("0", 40)},
		{Reason: "ready_for_review", Head: strings.Repeat("b", 64)},
	} {
		j.Installation, j.RepositoryID, j.Repo, j.Number = 71, 701, "Atlas/Beacon", 17
		f.s.admit(j)
		if len(f.state().Runs) != 0 {
			t.Fatalf("unexpected admission for malformed %s request", j.Reason)
		}
	}
	requireDailyUsage(f, "71-701", 0, 0, 100)
}

func TestDailyLimitPendingAndCancellation(t *testing.T) {
	f, _ := dailyProject(t, 1)
	f.manual(atlasAPI, 99)
	blocker := f.next()
	head := strings.Repeat("b", 40)
	f.deliver("pull_request", consoleDelivery("opened", 4, head), 202)
	requireDailyUsage(f, "71-701", 0, 1, 1)
	f.deliver("pull_request", consoleDelivery("opened", 5, head), 202)
	state := f.state()
	if len(state.Runs) != 2 || state.System.Waiting != 1 || state.Runs[0].Number != 4 || state.Runs[0].StartedAt != nil {
		t.Fatal("a pending review did not reserve its slot")
	}
	f.call("/api/runs/"+state.Runs[0].ID+"/cancel", struct{}{}, 200)
	requireDailyUsage(f, "71-701", 0, 0, 1)

	// The same revision may run again when its previous attempt never started.
	f.deliver("pull_request", consoleDelivery("reopened", 4, head), 202)
	requireDailyUsage(f, "71-701", 0, 1, 1)
	blocker.result <- review.Outcome{Status: "completed"}
	active := f.next()
	if active.job.Number != 4 || active.job.Head != head {
		t.Fatal("canceled reservation suppressed the new admission")
	}
	requireDailyUsage(f, "71-701", 1, 0, 1)
	f.call("/api/runs/"+active.job.ID+"/cancel", struct{}{}, 200)
	state = f.idle()
	if active.ctx.Err() == nil || state.Runs[0].Status != "canceled" || state.Runs[0].StartedAt == nil {
		t.Fatal("dispatched job did not retain cancellation evidence")
	}
	requireDailyUsage(f, "71-701", 1, 0, 1)
	f.deliver("pull_request", consoleDelivery("reopened", 5, head), 202)
	if len(f.state().Runs) != 3 {
		t.Fatal("canceling a dispatched review refunded its charge")
	}
}

func TestDailyLimitLoweredBeforeDispatch(t *testing.T) {
	f, p := dailyProject(t, 3)
	for i := 1; i <= 3; i++ {
		f.deliver("pull_request", consoleDelivery("opened", i, fmt.Sprintf("%040x", i)), 202)
	}
	first := f.next()
	requireDailyUsage(f, "71-701", 1, 2, 3)
	p.DailyLimit = 1
	f.call(atlasAPI+"settings", p, 200)
	dailyFinish(f, first)
	state := f.state()
	if len(state.Runs) != 3 {
		t.Fatal("policy change lost retained attempts")
	}
	for _, r := range state.Runs {
		if r.ID != first.job.ID && (r.StartedAt != nil || r.Status != "skipped" || r.FinishedAt == nil) {
			t.Fatal("queued attempt bypassed the lower dispatch cap")
		}
	}
	requireDailyUsage(f, "71-701", 1, 0, 1)
	p.DailyLimit = 2
	f.call(atlasAPI+"settings", p, 200)
	f.deliver("pull_request", consoleDelivery("reopened", 2, fmt.Sprintf("%040x", 2)), 202)
	dailyFinish(f, f.next())
	p.DailyLimit = 1
	f.call(atlasAPI+"settings", p, 200)
	requireDailyUsage(f, "71-701", 2, 0, 1)
}

func TestDailyLimitCrashRestartAndProjectScope(t *testing.T) {
	f, p := dailyProject(t, 3)
	f.register(72, "Hera/Beacon", 200)
	f.call("/api/projects/72-801/settings", p, 200)
	head := strings.Repeat("c", 40)
	f.deliver("pull_request", consoleDelivery("opened", 11, head), 202)
	active := f.next()
	// The first dispatch must reach disk before even this synthetic worker
	// receives a job. No later admission or result can mask a missing write.
	saved, err := load(f.cfg.State)
	key := reviewlimit.Key{Number: 11, Head: head}
	if err != nil || !slices.Equal(saved.AutomaticUsage["71-701"].Keys, []reviewlimit.Key{key}) {
		t.Fatal("dispatch started without durable daily accounting")
	}
	f.deliver("pull_request", consoleDelivery("opened", 12, head), 202)
	requireDailyUsage(f, "71-701", 1, 1, 3)
	requireDailyUsage(f, "72-801", 0, 0, 3)
	path := filepath.Join(f.cfg.State, "catalog.json")
	beforeCrash, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.s.Close()
	if active.ctx.Err() == nil {
		t.Fatal("old worker remained active")
	}
	if err := os.WriteFile(path, beforeCrash, 0o600); err != nil {
		t.Fatal(err)
	}
	f.open()
	if got := f.idle(); len(got.Runs) != 2 || got.Runs[0].Status != "canceled" || got.Runs[1].Status != "canceled" {
		t.Fatal("restart replayed unfinished reviews or lost their history")
	}
	requireDailyUsage(f, "71-701", 1, 0, 3)

	f.deliver("pull_request", consoleDelivery("reopened", 11, head), 202)
	if len(f.state().Runs) != 2 {
		t.Fatal("same-day retry restarted a previously dispatched revision")
	}
	f.deliver("pull_request", consoleDelivery("reopened", 12, head), 202)
	retry := f.next()
	if retry.job.Number != 12 {
		t.Fatal("previously unstarted review did not receive the slot")
	}
	dailyFinish(f, retry)
	requireDailyUsage(f, "71-701", 2, 0, 3)

	// The two synthetic installations have identical repo names and PR
	// numbers. A shared commit must never share the daily allowance.
	other := consoleDelivery("opened", 11, head)
	other["installation"] = map[string]int{"id": 72}
	repo := other["repository"].(map[string]any)
	repo["id"], repo["full_name"] = 801, "Hera/Beacon"
	f.deliver("pull_request", other, 202)
	remote := f.next()
	if j := remote.job; j.Installation != 72 || j.RepositoryID != 801 || j.Number != 11 || j.Head != head {
		t.Fatal("wrong project received the matching revision")
	}
	dailyFinish(f, remote)
	requireDailyUsage(f, "72-801", 1, 0, 3)
	requireDailyUsage(f, "71-701", 2, 0, 3)

	// Daily counts survive pruning independently of visible history. Fill the
	// retained window with map jobs without launching hundreds of workers.
	ended := time.Now().UTC()
	maps := make([]Run, maxHistory)
	for i := range maps {
		maps[i] = Run{
			ID: fmt.Sprintf("map-%d", i), ProjectID: "71-701", Repo: "Atlas/Beacon",
			CreatedAt: ended, FinishedAt: &ended, Depth: "index", Reason: "push",
			Outcome: review.Outcome{Status: "completed"},
		}
	}
	f.s.mu.Lock()
	next := f.s.db.clone()
	next.Runs = append(maps, next.Runs...)
	committed := f.s.commit(next)
	f.s.mu.Unlock()
	if !committed {
		t.Fatal("could not prune synthetic history")
	}
	f.deliver("pull_request", consoleDelivery("synchronize", 11, head), 202)
	state := f.state()
	if len(state.Runs) != maxHistory || slices.ContainsFunc(state.Runs, func(r Run) bool { return r.Number != 0 }) {
		t.Fatal("pruning history allowed a same-day duplicate")
	}
	requireDailyUsage(f, "71-701", 2, 0, 3)
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 200)
	saved, err = load(f.cfg.State)
	if _, stale := saved.AutomaticUsage["71-701"]; err != nil || stale || len(saved.AutomaticUsage) != 1 {
		t.Fatal("project removal did not clear exactly its own private usage")
	}
	requireDailyUsage(f, "72-801", 1, 0, 3)
}

func TestDailyLimitStoredDayAndClockRollback(t *testing.T) {
	f, _ := dailyProject(t, 2)
	now := time.Now().UTC().Truncate(24 * time.Hour)
	key := reviewlimit.Key{Number: 5, Head: strings.Repeat("e", 40)}
	seed := func(day time.Time) {
		t.Helper()
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		next := f.s.db.clone()
		next.AutomaticUsage = map[string]reviewlimit.Usage{
			"71-701": {Day: day.Format(time.DateOnly), Keys: []reviewlimit.Key{key}},
		}
		if !f.s.commit(next) {
			t.Fatal("could not seed synthetic usage")
		}
	}
	seed(now.AddDate(0, 0, 1))
	u := dailyUsage(f, "71-701")
	if !u.Blocked || u.Used != 1 || u.Limit != 2 || u.ResetAt != now.AddDate(0, 0, 2) {
		t.Fatal("backward clock made an unspent slot available")
	}
	f.deliver("pull_request", consoleDelivery("opened", 6, key.Head), 202)
	if len(f.state().Runs) != 0 {
		t.Fatal("clock rollback admitted new work")
	}

	seed(now.AddDate(0, 0, -1))
	requireDailyUsage(f, "71-701", 0, 0, 2)
	f.deliver("pull_request", consoleDelivery("opened", 5, key.Head), 202)
	dailyFinish(f, f.next())
	requireDailyUsage(f, "71-701", 1, 0, 2)
	db, err := load(f.cfg.State)
	usage := db.AutomaticUsage["71-701"]
	if err != nil || usage.Day != now.Format(time.DateOnly) || !slices.Equal(usage.Keys, []reviewlimit.Key{key}) {
		t.Fatal("UTC rollover did not replace yesterday's key set")
	}
}

func TestDailyLimitDispatchWriteFailure(t *testing.T) {
	f, _ := dailyProject(t, 1)
	f.manual(atlasAPI, 12)
	blocker := f.next()
	head := strings.Repeat("f", 40)
	f.deliver("pull_request", consoleDelivery("opened", 13, head), 202)
	requireDailyUsage(f, "71-701", 0, 1, 1)
	// Redirect only the disposable fixture's catalog writer to a regular
	// file. Admission already succeeded. The dispatch commit must fail.
	f.s.mu.Lock()
	f.s.cfg.State = filepath.Join(f.cfg.State, "catalog.json")
	f.s.mu.Unlock()
	dailyFinish(f, blocker)
	f.s.mu.Lock()
	f.s.cfg.State = f.cfg.State
	f.s.mu.Unlock()
	view := f.state()
	if len(view.Runs) != 2 || view.Runs[0].Status != "canceled" || view.Runs[0].StartedAt != nil ||
		view.Runs[0].FinishedAt == nil || view.Runs[0].Message == "" || len(f.jobs) != 0 {
		t.Fatal("failed dispatch must record cancellation without running the worker")
	}
	requireDailyUsage(f, "71-701", 0, 0, 1)
	f.deliver("pull_request", consoleDelivery("reopened", 13, head), 202)
	dailyFinish(f, f.next())
	requireDailyUsage(f, "71-701", 1, 0, 1)
}

func TestDailyLimitConcurrentReservationsAndReplacement(t *testing.T) {
	f, _ := dailyProject(t, 1)
	f.manual(atlasAPI, 88)
	blocker := f.next()
	head := strings.Repeat("a", 40)
	hook := f.s.Webhook()
	results := make(chan int, 6)
	for i := range cap(results) {
		payload, err := json.Marshal(consoleDelivery("opened", i+1, head))
		if err != nil {
			t.Fatal(err)
		}
		go func() { results <- signedConsoleDelivery(hook, f.secret, "pull_request", payload) }()
	}
	for range cap(results) {
		if code := <-results; code != 202 {
			t.Errorf("simultaneous delivery returned %d", code)
		}
	}
	state := f.state()
	if state.System.Waiting != 1 || len(state.Runs) != 2 || state.Runs[0].Status != "queued" {
		t.Fatal("concurrent admissions reserved more than the last available slot")
	}
	requireDailyUsage(f, "71-701", 0, 1, 1)
	pending := state.Runs[0]
	f.deliver("pull_request", consoleDelivery("reopened", pending.Number, head), 202)
	if got := f.state(); len(got.Runs) != 2 || got.Runs[0].ID != pending.ID {
		t.Fatal("duplicate delivery replaced a queued request")
	}
	replacement := strings.Repeat("b", 40)
	f.deliver("pull_request", consoleDelivery("synchronize", pending.Number, replacement), 202)
	if got := f.state(); len(got.Runs) != 3 || got.Runs[1].Status != "canceled" || got.Runs[1].StartedAt != nil ||
		got.System.Waiting != 1 || got.Runs[0].Head != replacement {
		t.Fatal("a newer head must be able to use the existing reservation")
	}
	requireDailyUsage(f, "71-701", 0, 1, 1)
	blocker.result <- review.Outcome{Status: "completed"}
	latest := f.next()
	if latest.job.Head != replacement || latest.job.Number != pending.Number {
		t.Fatal("worker dispatched an obsolete reservation")
	}
	latest.result <- review.Outcome{Status: "failed"}
	f.idle()
	requireDailyUsage(f, "71-701", 1, 0, 1)
	db, err := load(f.cfg.State)
	want := reviewlimit.Key{Number: pending.Number, Head: replacement}
	if err != nil || !slices.Equal(db.AutomaticUsage["71-701"].Keys, []reviewlimit.Key{want}) {
		t.Fatal("only the dispatched revision should have been charged")
	}
}

func TestDailyLimitPollingPausesAndRebaselines(t *testing.T) {
	f := watchConsole(t)
	f.policy.AllowCommands, f.policy.DailyLimit = true, 2
	f.call(watchSettings, f.policy, 200)
	// Keep scheduler ticks inside today's UTC date regardless of wall time.
	f.now = time.Now().UTC().Truncate(24 * time.Hour)
	f.check(watchList("a"), "baseline")
	f.check(watchList("b"), "queued")
	f.complete(10, "b")
	requireDailyUsage(f.githubConsole, watchID, 1, 0, 2)

	// A command may consume the last slot while the reader is waiting
	// for a GitHub snapshot. The late response must not reserve a head.
	req := f.begin()
	defer req.cancel()
	dailyCommand(f.githubConsole, 12, 41, 1)
	cmd := f.next()
	if cmd.job.Reason != "command" || cmd.job.CommentID != 41 {
		t.Fatal("expected a command to spend the shared slot")
	}
	f.s.mu.Lock()
	ok, why := f.s.applyWatch(req, watchList("c"), nil)
	f.s.mu.Unlock()
	if ok || why != "stale" {
		t.Fatal("late snapshot was accepted after the cap was exhausted")
	}
	dailyFinish(f.githubConsole, cmd)
	requireDailyUsage(f.githubConsole, watchID, 2, 0, 2)
	saved, err := load(f.cfg.State)
	ledger := saved.Watches[watchID]
	usage := saved.AutomaticUsage[watchID]
	want := []reviewlimit.Key{{Number: 10, Head: strings.Repeat("b", 40)}, {Number: 12, CommentID: 41}}
	if err != nil || ledger.Ready || len(ledger.Seen) != 2 || !slices.Equal(usage.Keys, want) {
		t.Fatal("exhaustion must retain receipts and clear the baseline in the dispatch commit")
	}
	reset := dailyUsage(f.githubConsole, watchID).ResetAt
	if claim, wait := f.s.nextWatch(f.w, reset.Add(-time.Nanosecond)); claim != nil || wait != time.Nanosecond {
		t.Fatal("polling should yield no claim until the next UTC day")
	}
	ready, wait := f.s.nextWatch(f.w, reset)
	if ready == nil || wait != 0 {
		t.Fatal("polling did not become eligible at UTC midnight")
	}
	defer ready.cancel()

	// Dispatch uses the service's wall clock. Age the synthetic ledger by one
	// day before applying the first post-reset snapshot at the scheduler tick.
	f.s.mu.Lock()
	next := f.s.db.clone()
	usage.Day = time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	next.AutomaticUsage[watchID] = usage
	committed := f.s.commit(next)
	f.s.mu.Unlock()
	if !committed {
		t.Fatal("could not simulate the next UTC day")
	}
	f.s.finishWatch(f.w, ready, watchList("c"), nil, reset)
	requireDailyUsage(f.githubConsole, watchID, 0, 0, 2)
	saved, err = load(f.cfg.State)
	ledger = saved.Watches[watchID]
	if err != nil || !ledger.Ready || len(ledger.Seen) != 3 || len(f.state().Runs) != 2 {
		t.Fatal("reset failed to silently baseline changes accumulated while blocked")
	}
}

func TestDailyLimitPollNeedsCanonicalHead(t *testing.T) {
	s, claim := watchAdmissionFixture(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok, why := s.applyWatch(claim, watchList(), nil); !ok || why != "baseline" {
		t.Fatal("missing empty polling baseline")
	}
	for _, head := range []string{"", strings.Repeat("A", 40), strings.Repeat("0", 40), strings.Repeat("a", 64)} {
		list := watchList("b")
		list.Pulls[0].Head = head
		ok, why := s.applyWatch(claim, list, nil)
		if ok || why != "incomplete" || len(s.db.Runs) != 0 || s.q.Len() != 0 ||
			len(s.db.AutomaticUsage) != 0 || len(s.db.Watches[watchID].Seen) != 0 {
			t.Fatal("invalid polling head consumed a receipt or review slot")
		}
	}
}

func TestDailyLimitModeSwitchRevokesPollingOnly(t *testing.T) {
	f := watchConsole(t)
	f.policy.AllowCommands, f.policy.DailyLimit = true, 2
	f.call(watchSettings, f.policy, 200)
	f.check(watchList("a"), "baseline")
	f.check(watchList("b"), "queued")
	poll := f.next()
	dailyCommand(f.githubConsole, 14, 52, 1)
	requireDailyUsage(f.githubConsole, watchID, 1, 1, 2)

	// Both unattended entry points stay enabled. Only the delivery mode
	// changed, so a running poll must stop while the command keeps its slot.
	f.policy.Polling = false
	f.call(watchSettings, f.policy, 200)
	if poll.job.Reason != "poll" || poll.ctx.Err() == nil {
		t.Fatal("old poll remained active after switching to webhook mode")
	}
	cmd := f.next()
	if cmd.job.Reason != "command" || cmd.job.CommentID != 52 {
		t.Fatal("mode switch revoked an independently enabled command")
	}
	dailyFinish(f.githubConsole, cmd)
	requireDailyUsage(f.githubConsole, watchID, 2, 0, 2)
	s := f.state()
	if len(s.Runs) != 2 || s.Runs[1].Status != "canceled" || s.Runs[1].StartedAt == nil {
		t.Fatal("mode switch erased the dispatched poll's charge or history")
	}
}

func TestDailyLimitCommandOptOutReleasesOnlyCommand(t *testing.T) {
	f, p := dailyProject(t, 3)
	p.AllowCommands = true
	f.call(atlasAPI+"settings", p, 200)
	f.deliver("pull_request", consoleDelivery("opened", 10, strings.Repeat("c", 40)), 202)
	running := f.next()
	dailyCommand(f, 11, 63, 1)
	f.deliver("pull_request", consoleDelivery("opened", 12, strings.Repeat("d", 40)), 202)
	requireDailyUsage(f, "71-701", 1, 2, 3)

	p.AllowCommands = false
	f.call(atlasAPI+"settings", p, 200)
	dailyCommand(f, 11, 63, 2)
	requireDailyUsage(f, "71-701", 1, 1, 3)
	s := f.state()
	if running.ctx.Err() != nil || len(s.Runs) != 3 || s.Runs[1].Reason != "command" ||
		s.Runs[1].Status != "canceled" || s.Runs[1].StartedAt != nil || s.Runs[0].Status != "queued" {
		t.Fatal("command opt-out did not isolate the pending command")
	}
	running.result <- review.Outcome{Status: "completed"}
	remaining := f.next()
	if remaining.job.Number != 12 || remaining.job.Reason != "opened" {
		t.Fatal("queued automatic review lost its reservation")
	}
	dailyFinish(f, remaining)
	p.Automatic = false
	f.call(atlasAPI+"settings", p, 200)
	requireDailyUsage(f, "71-701", 2, 0, 3)
}
