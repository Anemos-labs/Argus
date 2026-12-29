package console

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/watchstate"
	"github.com/anemos-labs/argus/internal/webhook"
)

func replayProject(i int) Project {
	// Reuse repository numbers across installations and PR numbers across
	// repositories. None of those numbers alone identifies a review.
	org, repo := int64(71+i/4), int64(701+i%4)
	return Project{
		ID: fmt.Sprintf("%d-%d", org, repo), Installation: org, RepositoryID: repo,
		Repo: fmt.Sprintf("Group%d/Atlas%d", org, repo), Branch: "main", Private: true,
		Policy: Policy{Enabled: true, Automatic: true, Polling: true, DailyLimit: 100,
			Gate: "off", Depth: "standard", Team: 8, Budget: 1, TimeoutMinutes: 10, MemoryDays: 14},
	}
}

func replayPull(number, revision int) github.WatchPull {
	return github.WatchPull{Number: number, Head: fmt.Sprintf("%040x", revision), Eligible: true}
}

func replayHistory(p Project, pr github.WatchPull) Run {
	when := time.Unix(int64(pr.Number), 0).UTC()
	return Run{
		ID: fmt.Sprintf("history-%d", pr.Number), ProjectID: p.ID, Repo: p.Repo,
		Number: pr.Number, Reason: "poll", CreatedAt: when, FinishedAt: &when, Depth: p.Depth, Team: p.Team,
		Outcome: review.Outcome{Status: "completed", Head: pr.Head, Findings: []review.Summary{}},
	}
}

// A single pinned fake worker keeps the waiting slot observable until the
// test completes or interrupts an admission. No job can reach Service.work.
func replayQueue(t testing.TB) *queue.Queue {
	t.Helper()
	started := make(chan struct{})
	q := queue.NewWithLimits(1, func(ctx context.Context, j webhook.Job) {
		if j.ID != "pin" {
			t.Errorf("unexpected dispatch of PR %d", j.Number)
			return
		}
		close(started)
		<-ctx.Done()
	}, queue.Limits{Waiting: 1})
	t.Cleanup(q.Close)
	if !q.TryAdd(webhook.Job{ID: "pin", Installation: 999, RepositoryID: 999, Number: 1}) {
		t.Fatal("failed to pin synthetic worker")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("synthetic worker did not start")
	}
	return q
}

func replayService(t testing.TB, db catalog) *Service {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := db.save(dir); err != nil {
		t.Fatal(err)
	}
	// Only satisfy the admission predicates. No Open, polling loop, API
	// client, credential loading or review provider participates.
	return &Service{
		cfg: Config{Live: true, State: dir, Log: slog.New(slog.DiscardHandler), Review: review.Config{FileOnly: true}},
		app: &github.App{}, engine: true, db: db, q: replayQueue(t),
	}
}

func TestWatchRetentionReplay(t *testing.T) {
	// The oracle is a set of billing identities and a newest-first list of
	// expected runs. No production observation or reservation code computes
	// the expected admissions, including which PR to choose on a busy poll.
	type key struct {
		project string
		number  int
		head    string
	}
	type row struct {
		key
		status string
	}
	seen := make(map[key]bool)
	ready := make(map[string]bool)
	var rows []row
	db := catalog{Version: 1, Watches: make(map[string]watchstate.State)}
	for i := range 16 {
		db.Projects = append(db.Projects, replayProject(i))
	}
	seed := func(i int, pr github.WatchPull) key {
		id := db.Projects[i].ID
		k := key{id, pr.Number, pr.Head}
		seen[k] = true
		state := db.Watches[id]
		state.Seen = append(state.Seen, watchstate.Revision{Number: pr.Number, Head: pr.Head})
		db.Watches[id] = state
		return k
	}
	for n := 1; n <= 199; n++ {
		i, pr := (n-1)%13, replayPull(1000+n, 1)
		rows = append(rows, row{seed(i, pr), "completed"})
		db.Runs = append(db.Runs, replayHistory(db.Projects[i], pr))
	}
	slices.Reverse(rows)
	slices.Reverse(db.Runs)
	db.Watches[db.Projects[13].ID] = watchstate.State{}
	// An older unfinished record must survive eviction of newer finished
	// records. A restart will cancel it and make it eligible for eviction.
	guard := row{seed(14, replayPull(2000, 1)), "running"}
	active := replayHistory(db.Projects[14], replayPull(2000, 1))
	active.FinishedAt, active.Status = nil, guard.status
	db.Runs = append(db.Runs, active)
	for n := 1; n <= 1022; n++ {
		seed(15, replayPull(2000+n, 1))
	}
	s := replayService(t, db)
	s.mu.Lock()
	defer s.mu.Unlock()
	check := func() {
		t.Helper()
		if len(s.db.Watches) != 16 || len(s.db.AutomaticUsage) != 0 {
			t.Fatal("unexpected project or automatic start count")
		}
		got := make(map[key]bool)
		for id, state := range s.db.Watches {
			if state.Ready != ready[id] {
				t.Fatalf("baseline mismatch for %s", id)
			}
			for _, rev := range state.Seen {
				k := key{id, rev.Number, rev.Head}
				if got[k] || !seen[k] {
					t.Fatalf("duplicate or unplanned receipt %+v", k)
				}
				got[k] = true
			}
		}
		if len(got) != len(seen) {
			t.Fatalf("got %d receipts, want %d", len(got), len(seen))
		}
		want := rows
		if guard.status == "running" {
			want = append(want, guard)
		}
		if len(s.db.Runs) != len(want) {
			t.Fatalf("got %d runs, want %d", len(s.db.Runs), len(want))
		}
		for i, r := range s.db.Runs {
			v := row{key{r.ProjectID, r.Number, r.Head}, r.Status}
			if v != want[i] || r.Reason != "poll" || (r.FinishedAt == nil) != (v.status == "running" || v.status == "queued") {
				t.Fatalf("row %d got %+v, want %+v", i, v, want[i])
			}
		}
		waiting, _ := s.q.Snapshot()
		if rows[0].status == "queued" {
			r := s.db.Runs[0]
			p := s.db.project(rows[0].project)
			if len(waiting) != 1 || waiting[0].ID != r.ID || waiting[0].Reason != "poll" ||
				waiting[0].Installation != p.Installation || waiting[0].RepositoryID != p.RepositoryID ||
				waiting[0].Repo != p.Repo || waiting[0].Number != r.Number || waiting[0].Head != r.Head || waiting[0].Approval != nil {
				t.Fatal("queued job and retained admission differ")
			}
		} else if len(waiting) != 0 {
			t.Fatal("unexpected waiting job")
		}
		// load() performs restart recovery. Compare raw durable state here
		// so every check also covers a rollback with unfinished work.
		raw, err := os.ReadFile(filepath.Join(s.cfg.State, "catalog.json"))
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(s.db)
		if err != nil || !bytes.Equal(raw, encoded) || len(raw) > 64<<20 {
			t.Fatal("durable catalog differs or exceeds storage limit")
		}
	}
	poll := func(i int, list github.WatchList, result string, receipt ...github.WatchPull) {
		t.Helper()
		p := s.db.Projects[i]
		req := &watchRequest{ctx: t.Context(), app: s.app, project: p}
		before, err := json.Marshal(s.db)
		if err != nil {
			t.Fatal(err)
		}
		ok, reason := s.applyWatch(req, list, nil)
		wantOK := result != "capacity" && result != "incomplete" && result != "stale"
		if ok != wantOK || reason != result {
			t.Fatalf("%s got (%t,%s), want (%t,%s)", p.ID, ok, reason, wantOK, result)
		}
		if result == "baseline" {
			ready[p.ID] = true
		} else if len(receipt) == 0 {
			after, err := json.Marshal(s.db)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("%s changed state on %s", p.ID, result)
			}
		}
		for _, pr := range receipt {
			k := key{p.ID, pr.Number, pr.Head}
			if seen[k] {
				t.Fatalf("duplicate in replay expectations %+v", k)
			}
			seen[k] = true
			if result != "baseline" {
				rows = append([]row{{k, "queued"}}, rows...)
			}
		}
		check()
	}
	finish := func() {
		t.Helper()
		id := s.db.Runs[0].ID
		if !s.q.CancelID(id) {
			t.Fatal("missing admission")
		}
		s.db.finish(id, "completed", "")
		if !s.persist() {
			t.Fatal("failed to persist completion")
		}
		rows[0].status = "completed"
		rows = rows[:min(200, len(rows))]
		check()
	}
	list := func(items ...github.WatchPull) github.WatchList { return github.WatchList{Pulls: items} }
	a, c, other := replayPull(1, 1), replayPull(1, 3), replayPull(2, 1)
	draft := other
	draft.Eligible = false
	check()
	for i := range 16 {
		if i == 13 {
			poll(i, list(draft), "baseline")
			poll(i, list(draft), "current")
			continue
		}
		poll(i, list(draft, a), "baseline", a)
	}
	// B was never observed. C and a now-ready draft share one admission
	// opportunity. Another installation wants the identical C while full.
	poll(0, github.WatchList{Partial: true, Pulls: []github.WatchPull{c}}, "incomplete")
	poll(0, list(other, c), "limited", c)
	poll(0, list(other, c), "busy")
	poll(4, list(c), "busy")
	finish() // 200 finished, plus the guard
	poll(4, list(c), "queued", c)
	finish() // 201st completion evicts the first historical PR
	poll(0, list(replayPull(1001, 1), a), "current")
	poll(0, list(other, c), "queued", other)
	poll(0, list(other, c), "current")
	poll(2, list(c), "busy") // retry only after restart

	// Lose the queue with a waiting job, then reopen the real catalog.
	s.q.Close()
	recovered, err := load(s.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(recovered.Runs) != 200 || recovered.Runs[0].ID != s.db.Runs[0].ID ||
		recovered.Runs[0].Status != "canceled" || recovered.Runs[0].FinishedAt == nil {
		t.Fatal("restart did not cancel and prune interrupted work")
	}
	s.db, s.q = recovered, replayQueue(t)
	if !s.persist() {
		t.Fatal("restart persistence failed")
	}
	rows[0].status, guard.status = "canceled", "canceled"
	rows = rows[:200]
	check()
	poll(0, list(replayPull(1001, 1), other, a), "current")
	poll(4, list(c), "current")
	poll(14, list(replayPull(2000, 1)), "current")

	// Changing policy pauses just one project. Rebaseline its unseen head
	// without draining the backlog or forgetting the old receipt.
	for _, enabled := range []bool{false, true} {
		next := s.db.clone()
		next.Projects[1].Enabled = enabled
		if !s.commit(next) {
			t.Fatal("policy commit failed")
		}
		ready[next.Projects[1].ID] = false
		check()
		if !enabled {
			poll(1, list(c), "stale")
		}
	}
	poll(1, list(c), "baseline", c)
	poll(1, list(a), "current")
	poll(15, list(other, c), "capacity")
	poll(15, list(c), "queued", c)
	finish()
	poll(15, list(other, c), "capacity")
	poll(15, list(a), "current")
	poll(2, list(c), "queued", c)
	finish()
}

// BenchmarkWatchAdmission measures one complete 100-PR observation. The
// last project is always the target. Its input changes by just one head
// between the two branches, with 200 finished reviews in both catalogs.
// Use -benchtime=3x -count=3 to bound writes when comparing machines.
func BenchmarkWatchAdmission(b *testing.B) {
	for _, projects := range []int{1, 32, 128} {
		for _, receipts := range []int{100, 512, 1023} {
			for _, mode := range []string{"Current", "Admit"} {
				b.Run(fmt.Sprintf("Projects=%d/Receipts=%d/%s", projects, receipts, mode), func(b *testing.B) {
					benchmarkWatchPoll(b, projects, receipts, mode == "Admit")
				})
			}
		}
	}
}

func benchmarkWatchPoll(b *testing.B, projects, receipts int, admit bool) {
	seed := catalog{Version: 1, Watches: make(map[string]watchstate.State)}
	for i := range projects {
		p := replayProject(i)
		seed.Projects = append(seed.Projects, p)
		state := watchstate.State{Ready: true, Seen: make([]watchstate.Revision, receipts)}
		for j := range receipts {
			pr := replayPull(j+1, 1)
			state.Seen[j] = watchstate.Revision{Number: pr.Number, Head: pr.Head}
		}
		seed.Watches[p.ID] = state
	}
	for i := 200; i > 0; i-- {
		r := replayHistory(seed.Projects[i%projects], replayPull(1000+i, 1))
		r.Reason = "synchronize" // prior to switching from webhooks to polling
		seed.Runs = append(seed.Runs, r)
	}
	s := replayService(b, seed)
	s.mu.Lock()
	defer s.mu.Unlock()
	p := seed.Projects[projects-1]
	req := &watchRequest{ctx: b.Context(), app: s.app, project: p}
	list := github.WatchList{}
	for n := 100; n > 0; n-- {
		list.Pulls = append(list.Pulls, replayPull(n, 1))
	}
	want, added := "current", 0
	if admit {
		list.Pulls[99] = replayPull(1, 3)
		want, added = "queued", 1
	}
	path := filepath.Join(s.cfg.State, "catalog.json")
	initial, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	var written int64
	var queued int
	b.ReportAllocs()
	for b.Loop() {
		ok, reason := s.applyWatch(req, list, nil)
		if !ok || reason != want {
			b.Fatalf("unexpected result (%t, %s), want %s", ok, reason, want)
		}
		if admit {
			b.StopTimer()
			if len(s.db.Runs) != 201 || len(s.db.Watches[p.ID].Seen) != receipts+1 {
				b.Fatal("admission changed unexpected number of rows")
			}
			r := s.db.Runs[0]
			if r.ProjectID != p.ID || r.Number != 1 || r.Head != list.Pulls[99].Head ||
				r.Status != "queued" || !s.q.CancelID(r.ID) {
				b.Fatal("admission missed expected revision")
			}
			st, err := os.Stat(path)
			if err != nil || st.Size() > 64<<20 {
				b.Fatal("missing or oversized catalog")
			}
			written += st.Size()
			queued++
			// Admission clones before mutation and atomically replaces the
			// file without reading it. Reset the in-memory seed outside timing.
			s.db = seed
			b.StartTimer()
		}
	}
	if !admit {
		st, err := os.Stat(path)
		if err != nil || !os.SameFile(initial, st) || len(s.db.Runs) != 200 {
			b.Fatal("unchanged poll replaced the catalog or changed history")
		}
	}
	reopened, err := load(s.cfg.State)
	if err != nil || len(reopened.Watches[p.ID].Seen) != receipts+added ||
		len(reopened.Runs) != 200 || len(reopened.AutomaticUsage) != 0 || s.q.Len() != 0 {
		b.Fatalf("unexpected durable state or pending work after replay: %v", err)
	}
	// Logical JSON payload replaced per poll, excluding metadata and any
	// additional writes by the filesystem. No elapsed time assertions.
	b.ReportMetric(float64(written)/float64(b.N), "catalog-B/op")
	b.ReportMetric(float64(queued)/float64(b.N), "queued/op")
}
