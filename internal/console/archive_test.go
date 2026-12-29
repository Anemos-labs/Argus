package console

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/reviewer/internal/codemap"
	"github.com/anemos-labs/reviewer/internal/memory"
	"github.com/anemos-labs/reviewer/internal/review"
	"github.com/anemos-labs/reviewer/internal/webhook"
)

func confirmRemoval(repo string) map[string]any {
	return map[string]any{"repo": repo, "confirm": true}
}

func TestConsoleRemoveRequiresAuthenticationAndExactConfirmation(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	path := atlasAPI + "remove"
	valid := confirmRemoval("Atlas/Beacon")
	cookie := f.cookie
	f.cookie = nil
	f.call(path, valid, 401)
	f.cookie = cookie
	f.call(path, nil, 405)
	f.call("/api/projects/71-999/remove", valid, 404)
	for _, req := range []any{
		struct{}{}, map[string]any{"repo": "Atlas/Beacon"},
		map[string]any{"repo": "Atlas/Beacon", "confirm": false},
		map[string]any{"repo": "Atlas/Beacon", "confirm": "true"},
		map[string]any{"repo": "Atlas/Beacon", "confirm": true, "repositoryId": 999},
		confirmRemoval("Atlas/Beacon "), confirmRemoval("atlas/beacon"), confirmRemoval("Hera/Beacon"),
	} {
		f.call(path, req, 400)
	}
	w := httptest.NewRecorder()
	f.s.Webhook().ServeHTTP(w, httptest.NewRequest("POST", path, nil))
	if w.Code != 404 || !f.state().project(t, "71-701").Enabled {
		t.Fatal("unconfirmed removal reached the project")
	}
}

// Build an actual cache with a local, synthetic Git repository, then let
// the fixture worker return its report to the normal catalog path.
func archivedMap(t *testing.T, f *githubConsole, p Project) codemap.Request {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
			"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed: %v %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "fixture.go"), []byte("package fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "fixture.go")
	git("commit", "-qm", "synthetic fixture")
	req := codemap.Request{
		Dir: dir, CacheDir: f.s.cfg.Review.CacheDir, Installation: p.Installation,
		RepositoryID: p.RepositoryID, Repo: p.Repo, Base: git("rev-parse", "HEAD"),
	}
	index, err := codemap.Analyze(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	f.call("/api/projects/"+p.ID+"/run", map[string]int{"number": 0}, 200)
	f.next().result <- review.Outcome{Status: "completed", Base: req.Base, Map: &index}
	f.idle()
	if _, err := codemap.Lookup(t.Context(), req, "fixture.go"); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestConsoleRemoveScopesStorageAndHistory(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(71, "Atlas/Library", 200)
	f.register(72, "Hera/Beacon", 200)
	view := f.state()
	target := view.project(t, "71-701").Project
	sibling := view.project(t, "71-702").Project
	foreign := view.project(t, "72-801").Project
	for _, p := range []Project{target, sibling, foreign} {
		f.call("/api/projects/"+p.ID+"/memory", memory.Input{Text: p.Repo, Paths: []string{"fixture.go"}}, 200)
	}
	f.call(atlasAPI+"memory", memory.Input{Text: "shared policy", Org: true}, 200)
	removedMap := archivedMap(t, f, target)
	retainedMap := archivedMap(t, f, sibling)
	f.call(atlasAPI+"run", map[string]int{"number": 52}, 200)
	f.next().result <- review.Outcome{Status: "completed", Message: "private project history"}
	f.idle()
	f.call(atlasAPI+"remove", confirmRemoval(target.Repo), 200)
	f.call(atlasAPI+"remove", confirmRemoval(target.Repo), 404)
	if _, err := codemap.Lookup(t.Context(), removedMap, "fixture.go"); !errors.Is(err, codemap.ErrNoMap) {
		t.Fatalf("project cache remains: %v", err)
	}
	if _, err := codemap.Lookup(t.Context(), retainedMap, "fixture.go"); err != nil {
		t.Fatalf("removed sibling cache: %v", err)
	}
	f.s.Close()
	f.open()
	f.deliver("push", consoleDelivery("push", 0, strings.Repeat("c", 40)), 202)
	view = f.state()
	if len(view.Projects) != 2 || len(view.Runs) != 1 || view.Runs[0].ProjectID != sibling.ID ||
		view.project(t, sibling.ID).Map == nil || !view.System.GitHub {
		t.Fatal("unexpected history, app configuration or project after removal and restart")
	}
	b, c := view.project(t, sibling.ID), view.project(t, foreign.ID)
	if len(b.Memories) != 2 || len(c.Memories) != 1 || b.Memories[0].Text != sibling.Repo ||
		!b.Memories[1].Org || c.Memories[0].Text != foreign.Repo {
		t.Fatal("changed unrelated or shared notes")
	}
	f.register(71, target.Repo, 200)
	restored := f.state().project(t, target.ID)
	if restored.Map != nil || len(restored.Memories) != 1 || restored.Memories[0].ID != b.Memories[1].ID {
		t.Fatal("explicit re-registration restored removed data or lost a shared policy")
	}
}

func TestConsoleRemoveBlocksUntilWorkerExits(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(71, "Atlas/Library", 200)
	started := make(chan string, 1)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	f.s.execute = func(ctx context.Context, _ *review.Runner, j webhook.Job) review.Outcome {
		started <- j.ID
		<-ctx.Done()
		<-release
		return review.Outcome{Status: "canceled"}
	}
	f.call(atlasAPI+"run", map[string]int{"number": 17}, 200)
	var active string
	select {
	case active = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	const other = "/api/projects/71-702/"
	f.call(other+"run", map[string]int{"number": 0}, 200)
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 409)
	f.call(other+"remove", confirmRemoval("Atlas/Library"), 409)
	state := f.state()
	if !state.project(t, "71-701").Enabled || !state.project(t, "71-702").Enabled {
		t.Fatal("busy projects were modified")
	}
	f.call("/api/runs/"+active+"/cancel", struct{}{}, 200)
	for _, run := range f.state().Runs {
		if run.ID == active && run.FinishedAt == nil {
			t.Fatal("fixture must exercise cancellation after history already shows completion")
		}
		if run.ProjectID == "71-702" {
			f.call("/api/runs/"+run.ID+"/cancel", struct{}{}, 200)
		}
	}
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 409)
	f.call(other+"remove", confirmRemoval("Atlas/Library"), 200)
	unblock()
	f.idle()
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 200)
}

func TestConsoleRemovePartialFailureRemainsPausedAndRetryable(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.call(atlasAPI+"memory", memory.Input{Text: "note", Paths: []string{"file.go"}}, 200)
	cache := f.s.cfg.Review.CacheDir
	outside := t.TempDir()
	if err := os.Symlink(outside, cache); err != nil {
		t.Fatal(err)
	}
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 500)
	f.s.Close()
	f.open()
	if p := f.state().project(t, "71-701"); p.Enabled || len(p.Memories) != 1 {
		t.Fatal("partial removal lost its retry handle or left the project live")
	}
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 409)
	if target, err := os.Readlink(cache); err != nil || target != outside {
		t.Fatal("followed or removed an indirect cache path")
	}
	if err := os.Remove(cache); err != nil {
		t.Fatal(err)
	}
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 200)
	if len(f.state().Projects) != 0 {
		t.Fatal("retry did not complete")
	}
}

func TestConsoleRemoveSerializesNoteWrites(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	scope := f.state().project(t, "71-701").scope()
	start := make(chan struct{})
	writes := make(chan int, 12)
	post := func(path, data string) int {
		const origin = "http://localhost:3700"
		req := httptest.NewRequest("POST", origin+atlasAPI+path, strings.NewReader(data))
		req.Header.Set("Origin", origin)
		req.Header.Set("X-Argus", "1")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(f.cookie)
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, req)
		return w.Code
	}
	for range cap(writes) {
		go func() {
			<-start
			writes <- post("memory", `{"text":"fixture","paths":["file.go"]}`)
		}()
	}
	close(start)
	code := post("remove", `{"repo":"Atlas/Beacon","confirm":true}`)
	for range cap(writes) {
		if got := <-writes; got != 200 && got != 404 {
			t.Errorf("concurrent note returned %d", got)
		}
	}
	if code != 200 {
		t.Fatalf("remove returned %d", code)
	}
	if notes, err := f.s.mem.List(scope); err != nil || len(notes) > 0 {
		t.Fatalf("orphaned note after removal: %d %v", len(notes), err)
	}
}

func TestConsoleHistoryRetentionPreservesUnfinishedWork(t *testing.T) {
	db := catalog{}
	now := time.Now()
	for i := range maxHistory + 10 {
		db.Runs = append(db.Runs, Run{ID: fmt.Sprint(i), ProjectID: fmt.Sprint(i % 3), FinishedAt: &now})
	}
	db.Runs = append(db.Runs, Run{ID: "active"})
	db.prune()
	if len(db.Runs) != maxHistory+1 || db.run("active") == nil ||
		db.run(fmt.Sprint(maxHistory-1)) == nil || db.run(fmt.Sprint(maxHistory)) != nil {
		t.Fatal("retention evicted pending work or kept expired history")
	}
}
