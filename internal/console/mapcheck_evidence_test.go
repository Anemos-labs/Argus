package console

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/mapcheck"
	"github.com/anemos-labs/argus/internal/memory"
)

// Real Git objects and two stores, entirely under the test directory. No
// provider, clone, network, user configuration or hooks are needed.
func TestMapCheckUnreviewedChanges(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, watchID).Project
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		data, err := cmd.Output()
		if err != nil {
			t.Fatal("fixture git", err)
		}
		return strings.TrimSpace(string(data))
	}
	run("init", "-q", "-b", "main")
	commit := func(file, body string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		run("add", "--all")
		run("commit", "-qm", "synthetic branch")
		return run("rev-parse", "HEAD")
	}
	head := commit("lib.ts", "export const base = 1;")
	check := func(want string, at time.Time) {
		t.Helper()
		if got := f.s.checkEvidence(t.Context(), p, head, at); got != want {
			t.Fatalf("branch evidence got %s want %s", got, want)
		}
	}
	build := func() {
		t.Helper()
		report, err := codemap.Analyze(t.Context(), codemap.Request{Dir: dir, CacheDir: f.s.cfg.Review.CacheDir, Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Base: head})
		if err != nil {
			t.Fatal(err)
		}
		p.Map = &report
	}
	check("refresh", time.Now())
	build()
	check("current", time.Now())
	// An organization policy has no file claims. A project note does.
	f.call(atlasAPI+"memory", memory.Input{Text: "An organization choice", Org: true}, 200)
	check("current", time.Now())
	f.call(atlasAPI+"memory", memory.Input{Text: "The base value is one", Paths: []string{"lib.ts"}}, 200)
	check("refresh", time.Now())
	proof := func() memory.Entry {
		t.Helper()
		notes, err := f.s.mem.List(p.scope())
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range notes {
			if !entry.Org {
				return entry
			}
		}
		t.Fatal("missing project note")
		return memory.Entry{}
	}
	validate := func() {
		t.Helper()
		if _, err := f.s.mem.ValidateFor(t.Context(), p.scope(), dir, head, nil); err != nil {
			t.Fatal(err)
		}
	}
	validate()
	entry := proof()
	if entry.BaseSHA != head || entry.Status != memory.Active {
		t.Fatal("first proof missing")
	}
	check("current", time.Now())
	check("refresh", entry.VerifiedAt.Add(8*24*time.Hour))
	if !reflect.DeepEqual(proof(), entry) {
		t.Fatal("a maintenance read changed evidence or renewed a note")
	}
	// Skip two updates entirely. A third changes the evidence file. Even
	// with an up-to-date map the earlier verification is no longer usable.
	commit("client.ts", "import './lib';")
	commit("client.ts", "import {base} from './lib';")
	head = commit("lib.ts", "export const base = 2;")
	check("refresh", time.Now())
	build()
	check("refresh", time.Now())
	validate()
	stale := proof()
	if stale.Status != memory.Stale || !stale.ExpiresAt.Equal(entry.ExpiresAt) {
		t.Fatal("changed evidence survived or extended human renewal")
	}
	check("current", time.Now())
	head = commit("lib.ts", "export const base = 1;")
	build()
	validate()
	if proof().Status != memory.Stale {
		t.Fatal("restoring a file silently renewed a stale note")
	}
	check("current", time.Now())
	// Same project and commit, but no cache on disk. A browser summary
	// cannot serve as proof that a map still works.
	original := f.s.cfg.Review.CacheDir
	f.s.cfg.Review.CacheDir = t.TempDir()
	check("refresh", time.Now())
	f.s.cfg.Review.CacheDir = original
	p.Map.Head = head
	check("refresh", time.Now())
	p.Map.Head = ""
	p.Map.Partial = true
	check("refresh", time.Now())
	// A true partial baseline is still searchable and must not cause
	// repeated Git fetches for identical unsupported files.
	if err := os.Mkdir(filepath.Join(dir, "vendor"), 0700); err != nil {
		t.Fatal(err)
	}
	head = commit("vendor/unused.ts", "// unsupported")
	build()
	if !p.Map.Partial {
		t.Fatal("expected a limited but usable map")
	}
	check("current", time.Now())
	p.Map.Partial = false
	check("refresh", time.Now())
	head = "not-a-head"
	check("unavailable", time.Now())
}

func TestQuietMapChecksReserveFairly(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	now := time.Now().UTC()
	s := f.s
	m := s.maintenance
	// Step the scheduler without starting a timer or a network operation.
	s.mu.Lock()
	m.done = make(chan struct{})
	close(m.done)
	for i := range s.db.Projects {
		s.db.Projects[i].MapRefresh = true
	}
	s.mu.Unlock()
	read := func(id string, at time.Time, reason string) {
		t.Helper()
		req, wait := s.nextMapProbe(m, at)
		if req == nil || wait != 0 || req.project.ID != id {
			t.Fatal("unexpected selection")
		}
		s.finishMapProbe(m, req, strings.Repeat("d", 40), reason, at)
		req.cancel()
	}
	delay := func(at time.Time, want time.Duration) {
		t.Helper()
		if req, wait := s.nextMapProbe(m, at); req != nil || wait != want {
			t.Fatalf("delay %v want %v", wait, want)
		}
	}
	read(watchID, now, "current")
	delay(now, checkSpacing)
	read("72-801", now.Add(checkSpacing), "unavailable")
	delay(now.Add(checkSpacing), 15*time.Minute)
	prior := s.db.MapChecks[watchID]
	f.call(atlasAPI+"memory", memory.Input{Text: "org policy", Org: true}, 200)
	if s.db.MapChecks[watchID] != prior {
		t.Fatal("organization note started project work")
	}
	f.call(atlasAPI+"memory", memory.Input{Text: "one project", Paths: []string{"main.ts"}}, 200)
	if s.db.MapChecks[watchID].NextDue.After(time.Now().Add(5 * time.Minute)) {
		t.Fatal("pending note did not advance the schedule")
	}
	if len(s.db.Runs) != 0 {
		t.Fatal("a quiet check evicted history")
	}
	db, err := load(f.cfg.State)
	if err != nil || !reflect.DeepEqual(db.MapChecks, s.db.MapChecks) {
		t.Fatal("check diagnostics did not survive restart", err)
	}
}

func TestMapCheckLateReadCannotOverrideChangedAuthorization(t *testing.T) {
	for _, change := range []string{"disable", "branch", "app", "remove", "pause", "note", "deadline"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			f := newGitHubConsole(t)
			f.register(71, "Atlas/Beacon", 200)
			s := f.s
			m := s.maintenance
			s.mu.Lock()
			m.done = make(chan struct{})
			close(m.done)
			s.db.project(watchID).MapRefresh = true
			p := *s.db.project(watchID)
			s.mu.Unlock()
			now := time.Now().UTC()
			req, _ := s.nextMapProbe(m, now)
			if req == nil {
				t.Fatal("missing probe")
			}
			defer req.cancel()
			switch change {
			case "disable":
				p.MapRefresh = false
				f.call(watchSettings, p.Policy, 200)
				p.MapRefresh = true
				f.call(watchSettings, p.Policy, 200)
			case "branch":
				f.remote.mu.Lock()
				f.remote.repos[0].DefaultBranch = "stable"
				f.remote.mu.Unlock()
				f.register(71, "Atlas/Beacon", 200)
			case "app":
				s.mu.Lock()
				saved := s.app
				s.app = &github.App{ID: saved.ID}
				s.wakeMaintenance()
				s.app = saved
				s.mu.Unlock()
			case "remove":
				f.call(atlasAPI+"remove", map[string]any{"repo": p.Repo, "confirm": true}, 200)
			case "pause":
				f.call("/api/model/pause", struct{}{}, 200)
			case "note":
				f.call(atlasAPI+"memory", memory.Input{Text: "during read", Paths: []string{"lib.ts"}}, 200)
			case "deadline":
				req.cancel()
			}
			s.finishMapProbe(m, req, strings.Repeat("7", 40), "current", now)
			state := s.db.MapChecks[watchID]
			switch change {
			case "note":
				if state.NextDue.Sub(now) != 5*time.Minute {
					t.Fatal("concurrent edit waited a full day")
				}
			case "pause":
				if state.Reason != "current" {
					t.Fatal("model pause interrupted model-free check")
				}
			case "deadline":
				if state.Reason != "unavailable" || !errors.Is(req.ctx.Err(), context.Canceled) {
					t.Fatal("late result accepted")
				}
			default:
				if req.ctx.Err() == nil || state != (mapcheck.State{}) {
					t.Fatal("stale check survived authorization change")
				}
			}
		})
	}
}
