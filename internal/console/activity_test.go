package console

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestCheckComparisonIsAReadOnlyDashboardOverlay(t *testing.T) {
	f := newFeedbackFixture(t)
	f.service.mu.Lock()
	r := &f.service.db.Runs[0]
	r.Number = 12
	r.Outcome = review.Outcome{Status: "completed", GateConclusion: "action_required", Unresolved: 10, UnresolvedHigh: 1,
		DiscussionGate: &review.DiscussionGate{}}
	before, err := json.Marshal(f.service.db)
	f.service.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	result := f.send(t.Context(), "/api/state", "")
	var state struct{ Runs []runView }
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &state) != nil || len(state.Runs) == 0 ||
		state.Runs[0].GateConclusion != "action_required" || state.Runs[0].CheckComparison["all"] != "success" ||
		state.Runs[0].CheckComparison["all-strict"] != "action_required" {
		t.Fatal("missing comparison or modified conclusion")
	}
	f.service.mu.Lock()
	after, err := json.Marshal(f.service.db)
	f.service.mu.Unlock()
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("checkComparison")) {
		t.Fatal("comparison changed the catalog")
	}
}

func TestParallelActivityOnlyCountsAssignedWork(t *testing.T) {
	t.Parallel()
	cfg := review.Config{Team: 128, Models: []string{"heimdallm/demo/a"}, FileOnly: true, Timeout: time.Hour}
	a := newRunActivity(t.Context(), cfg, true, time.Now())
	for _, stage := range []string{"access", "search", "review", "synthesis", "search", "review"} {
		a.stage(stage)
		if a.snapshot().Groups[0].Expected != 0 {
			t.Fatal("capacity appeared as assignments before dispatch")
		}
		if stage == "access" {
			continue
		}
		n := 8
		if stage == "synthesis" || stage == "search" {
			n = 1
		}
		a.observe(harness.Activity{Expected: n, Events: 1, Started: 1, Active: 1})
		if a.snapshot().Groups[0].Expected != n {
			t.Fatal("lost actual assignments")
		}
	}
}

func TestRunActivityPassSnapshots(t *testing.T) {
	now := time.Now().UTC()
	cfg := review.Config{Models: []string{"heimdallm/demo/a", "heimdallm/demo/b", "heimdallm/demo/c"}, Team: 8, Timeout: time.Hour}
	ctx, cancel := context.WithDeadline(t.Context(), now.Add(time.Minute))
	defer cancel()
	a := newRunActivity(ctx, cfg, true, now)
	initial := a.snapshot()
	deadline, _ := ctx.Deadline()
	if initial.Stage != "access" || initial.Since != now || !initial.Deadline.Equal(deadline) || len(initial.Groups) != 3 {
		t.Fatalf("initial state: %+v", initial)
	}
	for i, want := range []int{3, 3, 2} {
		if g := initial.Groups[i]; g.Label != cfg.Models[i] || g.Expected != want {
			t.Fatalf("group %d: %+v", i, g)
		}
	}
	a.stage("fetch")
	a.stage("unexpected untrusted text")
	a.observe(harness.Activity{Events: 1})
	a.targets([]string{"not-a-pass.go"})
	if v := a.snapshot(); v.Stage != "fetch" || v.Events != 0 || len(v.Targets) > 0 {
		t.Fatal("accepted an unknown stage or out-of-phase event")
	}
	a.stage("map")
	a.graph(codemap.Activity{Phase: "linking", Files: 3, Paths: []string{"app.go"}})
	mapping := a.snapshot()
	a.graph(codemap.Activity{Phase: "complete", Files: 4})
	a.stage("inventory")
	a.stage("review")
	paths := []string{"/absolute", "../outside", "unsafe\nname", "lib/source.go"}
	for i := range 42 {
		paths = append(paths, fmt.Sprintf("src/file%d.go", i))
	}
	a.targets(paths)
	paths[3] = "mutated.go"
	first := harness.Activity{Group: 0, Events: 2, Responses: 1, Workers: 1, InputTokens: 120, OutputTokens: 15,
		Agents: []harness.AgentActivity{{Events: 2, Responses: 1, Replied: true}}}
	a.observe(first)
	first.Agents[0].Events = 99
	sample := a.snapshot()
	if agents := sample.Groups[0].Agents; len(agents) != 1 || agents[0].Events != 2 || !agents[0].Replied {
		t.Fatal("agent activity shared the producer's slice")
	}
	sample.Groups[0].Agents[0].Events = 0
	a.observe(first)
	a.observe(harness.Activity{Group: 0, Events: 1, InputTokens: 999})
	a.observe(harness.Activity{Group: 0, Events: 3, InputTokens: -1})
	a.observe(harness.Activity{Group: -1, Events: 5})
	a.observe(harness.Activity{Group: 3, Events: 5})
	if v := a.snapshot(); v.Events != 2 || v.LastEvent != sample.LastEvent || v.InputTokens != 120 || v.Groups[0].Agents[0].Events != 2 {
		t.Fatalf("duplicate or invalid event affected state: %+v", v)
	}
	// Terminal usage replaces the provisional counts even if it is lower.
	a.observe(harness.Activity{Group: 0, Events: 4, Responses: 2, Workers: 1, Done: true, InputTokens: 110, OutputTokens: 14})
	a.observe(harness.Activity{Group: 0, Events: 7, Responses: 5, Workers: 2, InputTokens: 560})
	a.observe(harness.Activity{Group: 2, Events: 3, Responses: 1, Workers: 1, InputTokens: 30, OutputTokens: 5})
	v := a.snapshot()
	if v.Events != 7 || v.Responses != 3 || v.InputTokens != 140 || v.OutputTokens != 19 ||
		v.LastEvent.IsZero() || v.LastEvent != v.Groups[2].LastEvent || !v.Groups[0].Done || v.Groups[1].Done {
		t.Fatalf("bad current-pass totals: %+v", v)
	}
	if len(v.Groups[0].Agents) != 0 || sample.Groups[0].Done || sample.Groups[0].Events != 2 ||
		mapping.Graph == nil || mapping.Graph.Files != 3 ||
		v.Graph == nil || v.Graph.Files != 4 || len(v.Targets) != 40 || v.Targets[0] != "lib/source.go" {
		t.Fatal("snapshot did not retain a bounded, detached view")
	}
	a.stage("review")
	next := a.snapshot()
	if len(next.Targets) != 0 || next.Events != 0 || next.Responses != 0 || next.InputTokens != 0 || next.OutputTokens != 0 ||
		!next.LastEvent.IsZero() || !reflect.DeepEqual(next.Groups, initial.Groups) || next.Deadline != initial.Deadline {
		t.Fatalf("prior-pass data survived reset: %+v", next)
	}
	a.observe(harness.Activity{Events: 1, InputTokens: math.MaxInt, OutputTokens: 1})
	a.observe(harness.Activity{Group: 1, Events: 1, InputTokens: 1, OutputTokens: math.MaxInt})
	a.stage("verify")
	a.observe(harness.Activity{Events: 2, InputTokens: 0})
	a.stage("publish")
	if v := a.snapshot(); v.Stage != "publish" || v.Events != 2 || v.InputTokens != math.MaxInt || v.OutputTokens != math.MaxInt {
		t.Fatalf("late events or overflow affected publication: %+v", v)
	}
}

func TestRunActivityConcurrentPanel(t *testing.T) {
	const team, rounds = 8, 64
	a := newRunActivity(t.Context(), review.Config{Team: team, Panel: true, Timeout: time.Minute}, true, time.Now().UTC())
	a.stage("review")
	var wg sync.WaitGroup
	for i := range team + 1 {
		wg.Go(func() {
			for n := 1; n <= rounds; n++ {
				workers := 0
				if i < team && n == rounds {
					workers = 1
				}
				a.observe(harness.Activity{Group: i, Events: n, Responses: n, Workers: workers, InputTokens: 2 * n, OutputTokens: n, Done: n == rounds})
			}
		})
	}
	for range rounds {
		v := a.snapshot()
		total := 0
		for _, g := range v.Groups {
			total += g.Events
		}
		if v.Events != total || v.Responses != total || v.InputTokens != 2*total || v.OutputTokens != total {
			t.Fatal("group and aggregate counters came from different snapshots")
		}
	}
	wg.Wait()
	v := a.snapshot()
	if v.Events != (team+1)*rounds || len(v.Groups) != team+1 {
		t.Fatalf("incomplete panel: %+v", v)
	}
	for i, g := range v.Groups {
		if !g.Done || g.Expected != g.Workers || (i < team && g.Expected != 1) || (i == team && (g.Expected != 0 || g.Label != "Coordinator")) {
			t.Fatalf("bad panel group %d: %+v", i, g)
		}
	}
}

// Execute synchronously using only in-memory project fixtures. No provider,
// repository or credentials are accessed, and HTTP requests use a recorder.
func TestRunActivityWorkerLifecycle(t *testing.T) {
	for _, name := range []string{"review", "canceled", "map"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := Open(t.Context(), Config{Workers: 1, State: filepath.Join(dir, "state"), Review: review.Config{Work: filepath.Join(dir, "work")}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			p := Project{ID: "17-27", Installation: 17, RepositoryID: 27, Repo: "Demo/App", Branch: "main", Private: true,
				Policy: Policy{Enabled: true, Automatic: true, Team: 8, Depth: "standard", Gate: "off", Budget: 4, MemoryDays: 30, TimeoutMinutes: 1}}
			j := webhook.Job{ID: "active", Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Head: strings.Repeat("a", 40), Reason: "opened", Number: 42}
			if name == "map" {
				j.Number, j.Reason = 0, "push"
			}
			queued := Run{ID: "waiting", ProjectID: p.ID, Repo: p.Repo, Number: 43, CreatedAt: time.Now().UTC(), Outcome: review.Outcome{Status: "queued"}}
			run := queued
			run.ID, run.Reason, run.Number = j.ID, j.Reason, j.Number
			s.cfg.Live, s.app, s.engine = true, &github.App{}, true
			s.db.Projects = []Project{p}
			s.db.Runs = []Run{run, queued}
			read := func(tag string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest("GET", "/api/state", nil)
				if tag != "" {
					req.Header.Set("If-None-Match", tag)
				}
				w := httptest.NewRecorder()
				s.state(w, req)
				return w
			}
			active := func(w *httptest.ResponseRecorder) *liveActivity {
				t.Helper()
				var view struct {
					System struct {
						ActivityFeed bool `json:"activityFeed"`
					} `json:"system"`
					Runs []runView `json:"runs"`
				}
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || !view.System.ActivityFeed || len(view.Runs) != 2 ||
					view.Runs[0].Run == nil || view.Runs[0].ID != j.ID || view.Runs[0].Live == nil || view.Runs[1].Live != nil ||
					bytes.Contains(w.Body.Bytes(), []byte("anchorKey")) {
					t.Fatal("live overlay missing, attached to queued run or exposing private comparison data")
				}
				return view.Runs[0].Live
			}
			const target = "synthetic/pass-only.go"
			checkDisk := func() {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(s.cfg.State, "catalog.json"))
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(data, []byte(`"live"`)) || bytes.Contains(data, []byte(target)) || bytes.Contains(data, []byte("map-only.go")) {
					t.Fatal("ephemeral activity entered the catalog")
				}
			}
			var late func(harness.Activity)
			s.execute = func(_ context.Context, r *review.Runner, _ webhook.Job) review.Outcome {
				if r.Stage == nil || r.MapProgress == nil || r.Targets == nil || r.Cfg.Activity == nil {
					t.Fatal("missing live diagnostics")
				}
				late = r.Cfg.Activity
				initial := read("")
				v := active(initial)
				if v.Stage != "access" || v.Since.IsZero() || !v.Deadline.After(v.Since) || v.Groups == nil ||
					bytes.Contains(initial.Body.Bytes(), []byte(`"lastEvent"`)) {
					t.Fatal("unexpected initial activity")
				}
				if tag := initial.Header().Get("ETag"); tag == "" || read(tag).Code != 304 {
					t.Fatal("idle activity changed the entity tag")
				}
				r.Stage("fetch")
				r.Stage("map")
				r.MapProgress(codemap.Activity{Phase: "linking", Files: 7, Paths: []string{"map-only.go"}})
				v = active(read(initial.Header().Get("ETag")))
				if v.Stage != "map" || v.Graph == nil || v.Graph.Files != 7 {
					t.Fatal("map progress was not exposed")
				}
				if j.Number == 0 {
					if len(v.Groups) != 0 {
						t.Fatal("map run advertised provider workers")
					}
				} else {
					r.Stage("review")
					r.Targets([]string{target})
					r.Cfg.Activity(harness.Activity{Group: 0, Events: 2, Responses: 1, Workers: 1, InputTokens: 21, OutputTokens: 3,
						Agents: []harness.AgentActivity{{Events: 1, Main: true}, {Events: 1, Responses: 1, Replied: true}}})
					r.Progress(review.Outcome{Status: "running", Findings: []review.Summary{{AnchorKey: "comparison-data"}}})
					v = active(read(""))
					if v.Stage != "review" || !slices.Equal(v.Targets, []string{target}) || len(v.Groups) != 1 ||
						v.Groups[0].Expected != p.Team || v.Groups[0].Workers != 1 || len(v.Groups[0].Agents) != 2 ||
						!v.Groups[0].Agents[0].Main || !v.Groups[0].Agents[1].Replied || v.InputTokens != 21 || v.OutputTokens != 3 {
						t.Fatal("review activity missing from dashboard")
					}
				}
				s.mu.Lock()
				ok := s.persist()
				s.mu.Unlock()
				if !ok {
					t.Fatal("could not persist active job")
				}
				checkDisk()
				if len(s.db.run(j.ID).StageTimes) != 0 {
					t.Fatal("in-progress timings saved before completion")
				}
				if name == "canceled" {
					s.mu.Lock()
					s.db.finish(j.ID, "canceled", "Stopped.")
					s.mu.Unlock()
					late(harness.Activity{Events: 3, Responses: 2, Workers: 1, Done: true})
					if bytes.Contains(read("").Body.Bytes(), []byte(`"live"`)) {
						t.Fatal("canceled job retained activity while worker exited")
					}
				}
				return review.Outcome{Status: "completed", InputTokens: 7, OutputTokens: 2}
			}
			s.work(t.Context(), j)
			if late == nil || len(s.activity) != 0 {
				t.Fatal("worker did not start or activity was not released")
			}
			late(harness.Activity{Events: 4, Responses: 2, Workers: 2, InputTokens: 1000})
			final := read("")
			if final.Code != 200 || bytes.Contains(final.Body.Bytes(), []byte(`"live"`)) {
				t.Fatal("finished job retained live diagnostics")
			}
			if r := s.db.run(j.ID); r == nil || r.FinishedAt == nil || name == "canceled" && r.Status != "canceled" ||
				name != "canceled" && (r.Status != "completed" || r.InputTokens != 7 || r.OutputTokens != 2) {
				t.Fatal("provisional counters affected final accounting or cancellation")
			}
			checkDisk()
			r := s.db.run(j.ID)
			if name == "canceled" {
				if len(r.StageTimes) != 0 || bytes.Contains(final.Body.Bytes(), []byte("stageTimes")) {
					t.Fatal("late worker added timings to an already stopped job")
				}
				return
			}
			saved, err := load(s.cfg.State)
			if err != nil {
				t.Fatal(err)
			}
			reloaded := saved.run(j.ID)
			if reloaded == nil || !validStageTimes(reloaded.StageTimes, reloaded.StartedAt, reloaded.FinishedAt) ||
				!slices.Equal(reloaded.StageTimes, r.StageTimes) || !bytes.Contains(final.Body.Bytes(), []byte("stageTimes")) {
				t.Fatal("finish did not preserve stage durations through a catalog reload")
			}
		})
	}
}

// Deliberately leave the queue, project list, memory and evaluator unset.
// The fast path needs only the current run records and in-memory trackers.
func TestRunActivityFeed(t *testing.T) {
	now := time.Now().UTC()
	cfg := review.Config{Team: 8, Timeout: time.Hour}
	a := newRunActivity(t.Context(), cfg, true, now)
	b := newRunActivity(t.Context(), cfg, false, now)
	runs := []Run{
		{ID: "waiting", Outcome: review.Outcome{Status: "queued"}},
		{ID: "review", Repo: "private-repository", StartedAt: &now, Outcome: review.Outcome{Status: "running", Message: "private-message"}},
		{ID: "stopped", StartedAt: &now, FinishedAt: &now, Outcome: review.Outcome{Status: "canceled"}},
		{ID: "map", StartedAt: &now, Outcome: review.Outcome{Status: "running"}},
		{ID: "absent", StartedAt: &now, Outcome: review.Outcome{Status: "running"}},
	}
	s := &Service{db: catalog{Runs: runs}, activity: map[string]*runActivity{"review": a, "map": b, "waiting": a, "stopped": b}}
	token := rand.Text() + rand.Text()
	handler, err := s.Admin(token)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/activity"
	// Reuse just the in-process admin request helper, without a server.
	f := &githubConsole{t: t, s: s, api: handler, secret: "unused-synthetic-secret"}
	f.call(path, nil, 401)
	f.call("/api/login", map[string]string{"token": token}, 200)
	get := func(tag string) *httptest.ResponseRecorder {
		t.Helper()
		const origin = "http://localhost:3700"
		req := httptest.NewRequest("GET", origin+path, nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Argus", "1")
		req.Header.Set("If-None-Match", tag)
		req.AddCookie(f.cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	check := func(previous string, want map[string]*liveActivity) string {
		t.Helper()
		w := get(previous)
		tag := w.Header().Get("ETag")
		encoded, err := json.Marshal(map[string]any{"runs": want})
		if err != nil || w.Code != 200 || tag == "" || tag == previous || !bytes.Equal(w.Body.Bytes(), encoded) {
			t.Fatal("unexpected activity feed payload or entity tag")
		}
		if fresh := get(tag); fresh.Code != 304 || fresh.Body.Len() != 0 || fresh.Header().Get("ETag") != tag {
			t.Fatal("unchanged feed should revalidate without a response body")
		}
		return tag
	}
	tag := check("", map[string]*liveActivity{"review": a.snapshot(), "map": b.snapshot()})
	s.db.Runs[1].Message = "other private metadata"
	if get(tag).Code != 304 {
		t.Fatal("unrelated run metadata invalidated the live feed")
	}
	a.stage("review")
	a.observe(harness.Activity{Events: 1, Responses: 1, InputTokens: 15})
	tag = check(tag, map[string]*liveActivity{"review": a.snapshot(), "map": b.snapshot()})
	s.db.finish("review", "canceled", "stopped")
	tag = check(tag, map[string]*liveActivity{"map": b.snapshot()})
	delete(s.activity, "map")
	tag = check(tag, map[string]*liveActivity{})
	clear(s.activity)
	if get(tag).Code != 304 {
		t.Fatal("empty feed changed after stale trackers were released")
	}

	external := httptest.NewRecorder()
	s.Webhook().ServeHTTP(external, httptest.NewRequest("GET", path, nil))
	if external.Code != 404 {
		t.Fatal("the webhook listener exposed the activity feed")
	}
}
