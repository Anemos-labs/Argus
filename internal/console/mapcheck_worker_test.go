package console

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/mapcheck"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/reviewlimit"
	"github.com/anemos-labs/argus/internal/webhook"
)

const (
	checkProject = "71-701"
	checkHead    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newCheckHead = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// Registration, policy edits, queueing and persistence use the console. Only
// the default-branch read and the worker are synthetic. The fixtures start
// without a map so a check never needs to consult an on-disk code index.
func newMapCheckWorker(t *testing.T, read func(context.Context) (string, error)) (*githubConsole, Policy) {
	t.Helper()
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, checkProject)
	if p.MapRefresh || p.Map != nil || p.MapAt != nil {
		t.Fatal("new project already has an active check or a map")
	}
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	if f.s.maintenance == nil || f.s.maintenance.done != nil {
		t.Fatal("maintenance should be dormant before opt-in")
	}
	expectedApp := f.s.app
	f.s.maintenance.read = func(ctx context.Context, app *github.App, project Project) (string, error) {
		if app == nil || app != expectedApp || !project.Private || !project.Enabled || !project.MapRefresh ||
			project.ID != checkProject || project.scope() != p.scope() || project.Branch != "main" {
			t.Error("check attempted without the authorized private default branch")
			return "", errors.New("invalid check")
		}
		if read != nil {
			return read(ctx)
		}
		return checkHead, nil
	}
	execute := f.s.execute
	f.s.execute = func(ctx context.Context, r *review.Runner, j webhook.Job) review.Outcome {
		if j.Reason == "map_refresh" && (r.MaintenanceBranch != "main" || r.PolicyCurrent == nil || !r.PolicyCurrent()) {
			t.Error("maintenance worker started without a current branch claim")
		}
		return execute(ctx, r, j)
	}
	p.MapRefresh = true
	return f, p.Policy
}

func workerSnapshot(f *githubConsole) catalog {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.db.clone()
}

func expectWorkerCheck(t *testing.T, f *githubConsole, reason string, delay time.Duration) mapcheck.State {
	t.Helper()
	var view struct {
		Projects []struct {
			ID       string
			MapCheck *mapcheck.State
		}
	}
	if err := json.Unmarshal(f.call("/api/state", nil, 200), &view); err != nil {
		t.Fatal(err)
	}
	var exposed *mapcheck.State
	for _, project := range view.Projects {
		if project.ID == checkProject {
			exposed = project.MapCheck
		}
	}
	disk, err := load(f.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	state := workerSnapshot(f).MapChecks[checkProject]
	if state.Validate() != nil || state.Reason != reason || state.NextDue.Sub(state.LastCheck) != delay ||
		exposed == nil || *exposed != state || disk.MapChecks[checkProject] != state {
		t.Fatalf("expected %s with %v delay in API, state and storage, got %+v", reason, delay, state)
	}
	return state
}

func TestMapCheckWorkerVerified(t *testing.T) {
	for _, status := range []string{"completed", "partial"} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			f, cfg := newMapCheckWorker(t, nil)
			cfg.Panel, cfg.DailyLimit = true, 1
			partial := status == "partial"
			if partial {
				// The review quota can already be exhausted. A map must
				// neither require nor consume a remote review start.
				used, err := (reviewlimit.Usage{}).Spend(time.Now(), cfg.DailyLimit, reviewlimit.Key{Number: 9, Head: newCheckHead})
				if err != nil {
					t.Fatal(err)
				}
				f.s.mu.Lock()
				f.s.db.AutomaticUsage = map[string]reviewlimit.Usage{checkProject: used}
				f.s.mu.Unlock()
			} else {
				f.s.mu.Lock()
				f.s.engine, f.s.heimdallm = false, false
				f.s.mu.Unlock()
				f.call(pauseAPI, struct{}{}, 200)
			}
			before := workerSnapshot(f).AutomaticUsage
			f.call(atlasAPI+"settings", cfg, 200)
			ev := f.next()
			j := ev.job
			if j.ID == "" || j.Reason != "map_refresh" || j.Number != 0 || j.Head != checkHead ||
				j.Repo != "Atlas/Beacon" || j.Installation != 71 || j.RepositoryID != 701 ||
				j.Approval != nil || j.CommentID != 0 || ev.cfg.Panel {
				t.Fatal("unexpected map job or review authorization")
			}
			expectWorkerCheck(t, f, "queued", time.Hour)
			if partial {
				f.call(pauseAPI, struct{}{}, 200)
			}
			if !readPause(t, f).Paused || ev.ctx.Err() != nil {
				t.Fatal("model pause should leave map maintenance running")
			}
			ev.result <- review.Outcome{Status: status, MemoryVerified: true, Map: &codemap.Report{Base: checkHead, Partial: partial}}
			view := f.idle()
			p := view.project(t, checkProject)
			if p.MapAt == nil || p.Map == nil || p.Map.Base != checkHead || p.Map.Partial != partial || len(view.Runs) != 1 {
				t.Fatal("verified default branch map did not reach the project")
			}
			run := view.Runs[0]
			if run.ID != j.ID || run.Status != status || !run.MemoryVerified || run.Team != 0 || run.Depth != "index" ||
				run.Panel || run.Workers != 0 || run.InputTokens != 0 || run.OutputTokens != 0 || run.CostUSD != 0 ||
				!reflect.DeepEqual(before, workerSnapshot(f).AutomaticUsage) {
				t.Fatal("model-free check did not preserve verification, history or budget")
			}
			check := expectWorkerCheck(t, f, "refreshed", 24*time.Hour)
			if check.LastSuccess.IsZero() || !check.LastSuccess.Equal(check.LastCheck) {
				t.Fatal("verified memory should count as a success even with partial map coverage")
			}
			cfg.MapRefresh = false
			f.call(atlasAPI+"settings", cfg, 200)
			if _, ok := workerSnapshot(f).MapChecks[checkProject]; ok || f.state().project(t, checkProject).Map == nil {
				t.Fatal("opting out should forget only the schedule, preserving the last verified map")
			}
		})
	}
}

func TestMapCheckWorkerIncomplete(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  review.Outcome
	}{
		{"missing verification", review.Outcome{Status: "completed", Map: &codemap.Report{Base: checkHead}}},
		{"partial without verification", review.Outcome{Status: "partial", Map: &codemap.Report{Base: checkHead, Partial: true}}},
		{"missing map", review.Outcome{Status: "completed", MemoryVerified: true}},
		{"different revision", review.Outcome{Status: "completed", MemoryVerified: true, Map: &codemap.Report{Base: newCheckHead}}},
		{"PR overlay", review.Outcome{Status: "completed", MemoryVerified: true, Map: &codemap.Report{Base: checkHead, Head: newCheckHead}}},
		{"failed worker", review.Outcome{Status: "failed", MemoryVerified: true, Map: &codemap.Report{Base: checkHead}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, cfg := newMapCheckWorker(t, nil)
			f.call(atlasAPI+"settings", cfg, 200)
			f.next().result <- tc.out
			view := f.idle()
			p := view.project(t, checkProject)
			if p.Map != nil || p.MapAt != nil || len(view.Runs) != 1 || view.Runs[0].Status != "failed" ||
				view.Runs[0].MemoryVerified || view.Runs[0].Map != nil {
				t.Fatal("unverified outcome was published or recorded as a success")
			}
			check := expectWorkerCheck(t, f, "incomplete", 15*time.Minute)
			if !check.LastSuccess.IsZero() || check.Failures != 1 {
				t.Fatal("incomplete verification did not schedule a retry")
			}
		})
	}
}

// Let the first branch read answer late, even if canceled. A new claim gets
// a different revision, so an accepted stale reply cannot look like a retry.
func blockedWorkerCheck(t *testing.T) (*githubConsole, Policy, context.Context, func()) {
	t.Helper()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	first := true // The service has one serial metadata reader.
	f, cfg := newMapCheckWorker(t, func(ctx context.Context) (string, error) {
		if first {
			first = false
			started <- ctx
			<-release
			return checkHead, nil
		}
		return newCheckHead, nil
	})
	t.Cleanup(resume)
	f.call(atlasAPI+"settings", cfg, 200)
	select {
	case ctx := <-started:
		return f, cfg, ctx, resume
	case <-time.After(5 * time.Second):
		t.Fatal("metadata probe did not start")
		return nil, Policy{}, nil, nil
	}
}

func awaitWorkerCancellation(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("maintenance authorization was revoked but work continued")
	}
}

func TestMapCheckWorkerDiscardRevokedProbe(t *testing.T) {
	for _, action := range []string{"disable", "pause project", "disable and restore"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f, cfg, ctx, resume := blockedWorkerCheck(t)
			off := cfg
			if action == "pause project" {
				off.Enabled = false
			} else {
				off.MapRefresh = false
			}
			f.call(atlasAPI+"settings", off, 200)
			awaitWorkerCancellation(t, ctx)
			if action == "disable and restore" {
				// Skip the deployment-wide spacing interval for the next
				// probe only, keeping the stale read in flight across edits.
				f.s.mu.Lock()
				f.s.maintenance.earliest = time.Time{}
				f.s.mu.Unlock()
				f.call(atlasAPI+"settings", cfg, 200)
				resume()
				fresh := f.next()
				if fresh.job.Head != newCheckHead {
					t.Fatal("restoring permissions revived a canceled probe")
				}
				fresh.result <- review.Outcome{Status: "completed", MemoryVerified: true, Map: &codemap.Report{Base: newCheckHead}}
				view := f.idle()
				if p := view.project(t, checkProject); len(view.Runs) != 1 || p.Map == nil || p.Map.Base != newCheckHead {
					t.Fatal("expected exactly one check of the newly read revision")
				}
				return
			}
			resume()
			f.s.Close()
			db := workerSnapshot(f)
			if len(db.Runs) != 0 || len(db.MapChecks) != 0 || len(f.jobs) != 0 {
				t.Fatal("late read after opt-out created a job or a schedule")
			}
		})
	}
}

func TestMapCheckWorkerCanceled(t *testing.T) {
	for _, action := range []string{"disable", "disable and restore", "pause project", "operator stop", "public", "branch"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f, cfg := newMapCheckWorker(t, nil)
			// Keep a verified result in flight until after the policy edit.
			// A rapid opt-out and opt-in must not restore the old claim.
			claim := make(chan func() bool, 1)
			release := make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			t.Cleanup(resume)
			f.s.mu.Lock()
			execute := f.s.execute
			f.s.execute = func(ctx context.Context, r *review.Runner, j webhook.Job) review.Outcome {
				claim <- r.PolicyCurrent
				execute(ctx, r, j)
				<-release
				return review.Outcome{Status: "completed", MemoryVerified: true, Map: &codemap.Report{Base: checkHead}}
			}
			f.s.mu.Unlock()
			f.call(atlasAPI+"settings", cfg, 200)
			ev := f.next()
			current := <-claim
			switch action {
			case "disable", "disable and restore":
				cfg.MapRefresh = false
				f.call(atlasAPI+"settings", cfg, 200)
				if action == "disable and restore" {
					cfg.MapRefresh = true
					f.call(atlasAPI+"settings", cfg, 200)
				}
			case "pause project":
				cfg.Enabled = false
				f.call(atlasAPI+"settings", cfg, 200)
			case "operator stop":
				f.call("/api/runs/"+ev.job.ID+"/cancel", struct{}{}, 200)
			case "public", "branch":
				f.remote.mu.Lock()
				if action == "public" {
					f.remote.repos[0].Private = false
				} else {
					f.remote.repos[0].DefaultBranch = "stable"
				}
				f.remote.mu.Unlock()
				f.register(71, "Atlas/Beacon", 200)
			}
			awaitWorkerCancellation(t, ev.ctx)
			if current() {
				t.Fatal("revoked runner still authorized")
			}
			resume()
			view := f.idle()
			p := view.project(t, checkProject)
			if p.Map != nil || p.MapAt != nil || len(view.Runs) != 1 || view.Runs[0].Status != "canceled" ||
				view.Runs[0].MemoryVerified || view.Runs[0].FinishedAt == nil {
				t.Fatal("canceled check published a result")
			}
			if action == "operator stop" {
				expectWorkerCheck(t, f, "canceled", 24*time.Hour)
			}
			state, present := workerSnapshot(f).MapChecks[checkProject]
			if !state.LastSuccess.IsZero() || !p.MapRefresh && present {
				t.Fatal("canceled check marked successful or kept an opted-out schedule")
			}
		})
	}
}

func TestMapCheckWorkerConcurrentNote(t *testing.T) {
	f, cfg := newMapCheckWorker(t, nil)
	f.call(atlasAPI+"settings", cfg, 200)
	ev := f.next()
	f.call(atlasAPI+"memory", memory.Input{Text: "Project naming convention", Paths: []string{"parser.go"}}, 200)
	ev.result <- review.Outcome{Status: "completed", MemoryVerified: true, Map: &codemap.Report{Base: checkHead}}
	view := f.idle()
	if len(view.project(t, checkProject).Memories) != 1 {
		t.Fatal("concurrent project note was lost")
	}
	// The completed worker could have read memory before the edit.
	expectWorkerCheck(t, f, "refreshed", 5*time.Minute)
}

func TestMapCheckWorkerShutdown(t *testing.T) {
	t.Run("probe", func(t *testing.T) {
		t.Parallel()
		f, _, ctx, resume := blockedWorkerCheck(t)
		done := make(chan struct{})
		go func() {
			f.s.Close()
			close(done)
		}()
		awaitWorkerCancellation(t, ctx)
		resume()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("service did not join the canceled probe")
		}
		if len(workerSnapshot(f).Runs) != 0 || len(f.jobs) != 0 {
			t.Fatal("late reply enqueued a job during shutdown")
		}
	})
	t.Run("pending", func(t *testing.T) {
		t.Parallel()
		f, _, _, resume := blockedWorkerCheck(t)
		// Fill the only worker during the metadata read, after the initial
		// capacity check. The map job should remain pending until shutdown.
		f.register(72, "Hera/Beacon", 200)
		f.call("/api/projects/72-801/run", map[string]int{"number": 0}, 200)
		active := f.next()
		resume()
		deadline := time.Now().Add(5 * time.Second)
		for f.state().System.Waiting != 1 {
			if time.Now().After(deadline) {
				t.Fatal("expected one waiting map check")
			}
			time.Sleep(time.Millisecond)
		}
		expectWorkerCheck(t, f, "queued", time.Hour)
		f.s.Close()
		awaitWorkerCancellation(t, active.ctx)
		db := workerSnapshot(f)
		if len(db.Runs) != 2 || db.Runs[0].Reason != "map_refresh" || db.Runs[0].Status != "canceled" ||
			db.Runs[0].StartedAt != nil || db.Runs[0].FinishedAt == nil || !db.MapChecks[checkProject].LastSuccess.IsZero() ||
			db.project(checkProject).Map != nil || len(f.jobs) != 0 {
			t.Fatal("pending map check started or recorded a success at shutdown")
		}
	})
}
