package console

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Start offline so there are no probes, listeners or credentials. Reuse the
// console's in-memory HTTP requests and fake worker with a synthetic project.
func panelConsole(t *testing.T) (*githubConsole, Project) {
	t.Helper()
	f := &githubConsole{
		t: t, jobs: make(chan consoleExecution, 4), secret: "fixture-only",
		cfg: Config{State: filepath.Join(t.TempDir(), "state"), Workers: 1, Review: review.Config{
			Work: t.TempDir(), Depth: "standard", Team: 8, Budget: 4, Timeout: time.Hour,
			Panel: true, // A process default must never opt a project into a panel.
		}},
	}
	f.open()
	t.Cleanup(f.s.Close)
	f.s.cfg.Live, f.s.app = true, &github.App{ID: 7}
	p := f.s.candidate(github.Repository{
		Installation: 71, ID: 701, FullName: "Atlas/Beacon", DefaultBranch: "main", Private: true,
	})
	p.Automatic = true
	f.s.db.Projects = []Project{p}
	if p.Panel {
		t.Fatal("project opted into a panel without an explicit setting")
	}
	return f, p
}

func panelJob(p Project, n int) webhook.Job {
	return webhook.Job{Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Number: n, Reason: "opened", Head: strings.Repeat("b", 40)}
}

func TestConsolePanelSettingsAndAdmission(t *testing.T) {
	f, p := panelConsole(t)
	f.s.heimdallm = true
	p.Panel = true
	for _, edit := range []func(*Project){
		func(p *Project) { p.Depth = "survey" },
		func(p *Project) { p.Depth = "deep" },
		func(p *Project) { p.Models = []string{"heimdallm/example/one"} },
	} {
		bad := p
		edit(&bad)
		f.call(atlasAPI+"settings", bad.Policy, 400)
		if f.s.canStart(bad, 1) || f.state().project(t, p.ID).Panel {
			t.Fatal("incompatible panel settings reached admission or storage")
		}
	}
	f.call(atlasAPI+"settings", p.Policy, 200)
	f.s.engine = false
	if f.s.admit(panelJob(p, 1)) || len(f.state().Runs) != 0 {
		t.Fatal("panel admission fell back to another provider")
	}
	// A map has no model, even when the project uses independent sessions.
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	job := f.next()
	if job.cfg.Panel || job.job.Number != 0 {
		t.Fatal("map worker inherited a panel")
	}
	job.result <- review.Outcome{Status: "completed"}
	if r := f.idle().Runs[0]; r.Panel || r.Depth != "index" || r.Team != 0 {
		t.Fatal("map history inherited a panel")
	}
}

func TestConsolePanelQueueAndHistory(t *testing.T) {
	f, p := panelConsole(t)
	p.Panel = true
	f.call(atlasAPI+"settings", p.Policy, 200)
	if !f.s.admit(panelJob(p, 1)) {
		t.Fatal("panel admission failed")
	}
	first := f.next()
	p = f.state().project(t, p.ID).Project
	if !first.cfg.Panel || first.cfg.Depth != "standard" || len(first.cfg.Models) != 0 ||
		!f.s.currentPolicy(p, first.job.ID) {
		t.Fatal("worker did not receive the panel policy")
	}
	if !f.s.admit(panelJob(p, 2)) {
		t.Fatal("second admission failed")
	}
	view := f.state()
	if len(view.Runs) != 2 || !view.Runs[0].Panel || !view.Runs[1].Panel || view.Runs[0].Status != "queued" {
		t.Fatal("queued or running history lost the panel setting")
	}
	changed := p.Policy
	changed.Panel = false
	f.call(atlasAPI+"settings", changed, 200)
	if f.s.currentPolicy(p, first.job.ID) {
		t.Fatal("in-flight panel can publish after a profile change")
	}
	first.result <- review.Outcome{Status: "completed"}
	second := f.next()
	if second.cfg.Panel || second.job.Number != 2 {
		t.Fatal("automatic dispatch retained the old panel policy")
	}
	second.result <- review.Outcome{Status: "completed"}
	f.idle()
	db, err := load(f.cfg.State)
	if err != nil || len(db.Runs) != 2 || db.Projects[0].Panel || db.Runs[0].Panel || !db.Runs[1].Panel {
		t.Fatalf("history lost the actual profile used by each worker: %v", err)
	}
}

func TestConsolePanelIsProjectScoped(t *testing.T) {
	f, p := panelConsole(t)
	f.s.cfg.Review.Panel = false
	sibling := f.s.candidate(github.Repository{
		Installation: p.Installation, ID: 702, FullName: "Atlas/Library", DefaultBranch: "main", Private: true,
	})
	sibling.Automatic = true
	f.s.db.Projects = append(f.s.db.Projects, sibling)
	p.Panel = true
	f.call(atlasAPI+"settings", p.Policy, 200)
	for _, target := range []Project{p, sibling} {
		if !f.s.admit(panelJob(target, 7)) {
			t.Fatal("project admission failed")
		}
		job := f.next()
		if job.job.RepositoryID != target.RepositoryID || job.cfg.Panel != target.Panel {
			t.Fatal("an independent session setting crossed project boundaries")
		}
		job.result <- review.Outcome{Status: "completed"}
	}
	view := f.idle()
	if view.project(t, sibling.ID).Panel || len(view.Runs) != 2 || view.Runs[0].Panel || !view.Runs[1].Panel {
		t.Fatal("sibling project inherited a panel setting or history")
	}
}

func TestConsolePanelRevokesPendingAuthorizations(t *testing.T) {
	f, p := panelConsole(t)
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	blocker := f.next()
	// Seed two completed previews without requesting any remote metadata.
	for _, token := range []string{"queued", "preview"} {
		f.s.approvals[permitKey(token)] = permit{
			app: f.s.app, project: approvalProject(p), number: 3, expires: time.Now().Add(permitLifetime),
			approval: webhook.Approval{Head: strings.Repeat("1", 40), Base: strings.Repeat("2", 40), BaseRef: "main"},
		}
	}
	f.call(atlasAPI+"run", map[string]any{"number": 3, "permit": "queued"}, 200)
	p.Panel = true
	f.call(atlasAPI+"settings", p.Policy, 200)
	p.Panel = false
	f.call(atlasAPI+"settings", p.Policy, 200)
	f.call(atlasAPI+"run", map[string]any{"number": 3, "permit": "preview"}, 409)
	blocker.result <- review.Outcome{Status: "completed"}
	view := f.idle()
	if len(view.Runs) != 2 || view.Runs[0].Status != "canceled" || view.Runs[0].StartedAt != nil ||
		len(f.s.approvedJobs) != 0 || len(f.s.approvals) != 0 {
		t.Fatal("switching profiles and back restored an earlier review authorization")
	}
}

func TestConsolePanelDispatchRequiresAstra(t *testing.T) {
	f, p := panelConsole(t)
	f.s.engine, f.s.heimdallm = false, true
	p.Models = []string{"heimdallm/example/one"}
	f.call(atlasAPI+"settings", p.Policy, 200)
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	blocker := f.next()
	if !f.s.admit(panelJob(p, 5)) {
		t.Fatal("expected the original provider to be available")
	}
	p.Models, p.Panel = nil, true
	f.call(atlasAPI+"settings", p.Policy, 200)
	blocker.result <- review.Outcome{Status: "completed"}
	if r := f.idle().Runs[0]; r.Status != "canceled" || r.StartedAt != nil {
		t.Fatal("automatic request dispatched an unavailable panel")
	}
}

func TestConsolePanelSnapshotCompatibility(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if _, err := load(dir); err != nil {
		t.Fatal(err)
	}
	p := feedbackProject(1, 2, "Atlas/Beacon")
	r := feedbackReview(p, "previous")
	db := catalog{Version: 1, Projects: []Project{p}, Runs: []Run{r}}
	raw, err := json.Marshal(db)
	if err != nil || bytes.Contains(raw, []byte(`"panel"`)) {
		t.Fatal("legacy profile changed its serialized shape")
	}
	if err := db.save(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := load(dir)
	if err != nil || loaded.Projects[0].Panel || loaded.Runs[0].Panel {
		t.Fatalf("old snapshot did not default to delegated review: %v", err)
	}
	for _, edit := range []func(*Run){
		func(r *Run) { r.Number = 0 },
		func(r *Run) { r.Depth = "deep" },
		func(r *Run) { r.Models = []string{"heimdallm/example/one"} },
	} {
		bad := r
		bad.Panel = true
		edit(&bad)
		db.Runs[0] = bad
		if err := db.save(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := load(dir); err == nil {
			t.Fatal("impossible panel history accepted")
		}
	}
}
