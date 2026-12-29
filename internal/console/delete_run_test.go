package console

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/mapcheck"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/reviewlimit"
	"github.com/anemos-labs/argus/internal/watchstate"
	"github.com/anemos-labs/argus/internal/webhook"
)

const (
	deleteCurrentRun  = "/api/projects/8-81/runs/current/delete"
	confirmCurrentRun = `{"confirm":"current"}`
)

func TestDeleteRunRequiresExactConfirmationAndProject(t *testing.T) {
	f := newFeedbackFixture(t)
	before := f.service.db.clone()
	cookie := f.cookie
	f.cookie = nil
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 401)
	f.cookie = cookie
	f.expect(t, deleteCurrentRun, "", 405)
	for _, path := range []string{"/api/projects/8-82/runs/current/delete", "/api/projects/9-91/runs/current/delete", "/api/projects/8-99/runs/current/delete"} {
		f.expect(t, path, confirmCurrentRun, 404)
	}
	for _, raw := range []string{
		"{}", "null", "[]", confirmCurrentRun + " {}", `{"confirm":null}`, `{"confirm":true}`,
		`{"confirm":""}`, `{"confirm":"older"}`, `{"confirm":"CURRENT"}`, `{"confirm":"current "}`,
		`{"Confirm":"current"}`, `{"confirm":"current","extra":"private-marker"}`,
		`{"confirm":"older","confirm":"current"}`, `{"confirm":"current","confirm":null}`,
		`{"confirm":"current","conf\u0069rm":"current"}`,
	} {
		f.expect(t, deleteCurrentRun, raw, 400)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if f.send(ctx, deleteCurrentRun, confirmCurrentRun).Code != 408 {
		t.Fatal("disconnected request reached deletion")
	}
	w := httptest.NewRecorder()
	f.service.Webhook().ServeHTTP(w, httptest.NewRequest("POST", deleteCurrentRun, strings.NewReader(confirmCurrentRun)))
	if w.Code != 404 || !reflect.DeepEqual(before, f.service.db) {
		t.Fatal("unconfirmed or cross-project request changed the catalog")
	}
}

func TestDeleteRunAcceptsFinishedStatuses(t *testing.T) {
	for _, status := range []string{"failed", "canceled", "partial", "skipped", "completed"} {
		t.Run(status, func(t *testing.T) {
			f := newFeedbackFixture(t)
			run := f.service.db.run("current")
			run.Status = status
			if status == "completed" {
				run.Number, run.Reason = 0, "map_refresh"
			}
			f.expect(t, deleteCurrentRun, confirmCurrentRun, 200)
			if f.service.db.run("current") != nil || len(f.service.db.Runs) != 3 {
				t.Fatal("wrong removal count")
			}
		})
	}
}

func TestDeleteRunPersistsOnlySelectedHistoryRemoval(t *testing.T) {
	f := newFeedbackFixture(t)
	s := f.service
	f.expect(t, feedbackPath, feedbackBody(0, "helpful"), 200)
	next := s.db.clone()
	p, r := next.project("8-81"), next.run("current")
	now := time.Now().UTC()
	p.Private, p.Automatic, p.Polling, p.MapRefresh = true, true, true, true
	p.Map, p.MapAt = &codemap.Report{Files: 12, Base: r.Head}, &now
	r.GitHubReport = &review.GitHubReport{Mode: "threads", URL: "https://github.com/Demo/Basket/pull/17#issuecomment-42"}
	r.SupplyChain = policy.SupplyChain([]string{"go.mod"})
	prior := next.run("older")
	prior.Status, prior.SupplyReviewed = "completed", r.ID
	prior.SupplyChain, prior.SupplyChecks = r.SupplyChain, policy.SupplyChecklist(r.SupplyChain)
	next.MapChecks = map[string]mapcheck.State{p.ID: (mapcheck.State{}).Complete(now, "refreshed")}
	next.Watches = map[string]watchstate.State{p.ID: {Ready: true, Seen: []watchstate.Revision{{Number: r.Number, Head: r.Head}}}}
	usage, err := (reviewlimit.Usage{}).Spend(now, p.limit(), reviewlimit.Key{Number: r.Number, Head: r.Head})
	if err != nil {
		t.Fatal(err)
	}
	next.AutomaticUsage = map[string]reviewlimit.Usage{p.ID: usage}
	if !s.commit(next) {
		t.Fatal("could not prepare history")
	}
	note, err := s.mem.Add(p.scope(), memory.Input{Text: "Use integer cents.", Paths: []string{"basket.go"}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := load(s.cfg.State)
	if err != nil || len(before.Runs[0].Feedback) != 1 {
		t.Fatal("missing history fixture")
	}
	first := before.Runs[0]
	before.Runs = before.Runs[1:]
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 200)
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 404)
	f.expect(t, feedbackPath, feedbackBody(0, "clear"), 404)
	disk, err := load(s.cfg.State)
	if err != nil || !reflect.DeepEqual(before, disk) || s.db.run(first.ID) != nil {
		t.Fatal("deletion changed unrelated history, verification, quota, map or watch state")
	}
	notes, err := s.mem.List(p.scope())
	if err != nil || len(notes) != 1 || notes[0].ID != note.ID {
		t.Fatal("deletion affected project memory")
	}
}

func TestDeleteRunRequiresTerminalIdleJob(t *testing.T) {
	f := newFeedbackFixture(t)
	s := f.service
	run := s.db.run("current")
	original := *run
	for _, status := range []string{"queued", "running", "unknown"} {
		run.Status = status
		f.expect(t, deleteCurrentRun, confirmCurrentRun, 409)
	}
	*run = original
	run.FinishedAt = nil
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 409)
	*run = original
	s.postingReports = map[string]int{run.ID: 1}
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 409)
	delete(s.postingReports, run.ID)
	run.Status = "canceled"
	s.activity = map[string]*runActivity{run.ID: {}}
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 409)
	delete(s.activity, run.ID)
	*run = original

	// The active worker has consumed its permit. Its queue entry continues
	// to bind the source evidence until the worker exits.
	s.q.Close()
	active := make(chan struct{})
	s.q = queue.New(1, func(ctx context.Context, _ webhook.Job) {
		close(active)
		<-ctx.Done()
	})
	job := webhook.Job{ID: "active", Installation: 8, RepositoryID: 81, Number: 17, Approval: &webhook.Approval{SupplyRun: "current"}}
	if !s.q.TryAdd(job) {
		t.Fatal("active fixture refused")
	}
	select {
	case <-active:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	job.ID, job.Approval = "queued", &webhook.Approval{SupplyRun: "older"}
	if !s.q.TryAdd(job) {
		t.Fatal("queued fixture refused")
	}
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 409)
	f.expect(t, "/api/projects/8-81/runs/older/delete", `{"confirm":"older"}`, 409)
	f.expect(t, "/api/projects/8-82/runs/sibling/delete", `{"confirm":"sibling"}`, 200)
	s.q.Close()
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 200)
}

func TestDeleteRunRevokesOnlyDependentPermitsAfterCommit(t *testing.T) {
	f := newFeedbackFixture(t)
	s := f.service
	s.cfg.Live, s.app = true, &github.App{}
	s.reportPermits = make(map[string]reportPermit)
	for _, id := range []string{"current", "older"} {
		a := permit{app: s.app, project: approvalProject(*s.db.project("8-81")), expires: time.Now().Add(time.Hour),
			approval: webhook.Approval{SupplyRun: id}}
		s.approvals[id] = a
		s.reportPermits[id] = reportPermit{permit: a, runID: id}
		s.approvedJobs[&a.approval] = a
	}
	before := s.db.clone()
	s.cfg.State = filepath.Join(f.cfg.State, "missing")
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 500)
	s.cfg.State = f.cfg.State
	if !reflect.DeepEqual(s.db, before) || len(s.approvals) != 2 || len(s.reportPermits) != 2 || len(s.approvedJobs) != 2 {
		t.Fatal("failed write modified history or authorization")
	}
	f.expect(t, deleteCurrentRun, confirmCurrentRun, 200)
	if len(s.approvals) != 1 || s.approvals["older"].approval.SupplyRun != "older" ||
		len(s.reportPermits) != 1 || s.reportPermits["older"].runID != "older" || len(s.approvedJobs) != 1 {
		t.Fatal("dependent previews survived or unrelated previews were revoked")
	}
	for a := range s.approvedJobs {
		if a.SupplyRun != "older" {
			t.Fatal("stale supply evidence still authorized")
		}
	}
}
