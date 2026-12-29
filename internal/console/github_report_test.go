package console

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

const libraryAPI = "/api/projects/71-702/"

func reportFixture(t *testing.T) (*githubConsole, string) {
	t.Helper()
	f := trustConsole(t, true, false)
	f.register(71, "Atlas/Library", 200)
	if f.preview(libraryAPI, 4).GitHubReports {
		t.Fatal("enabled by default")
	}
	f.manual(libraryAPI, 4)
	job := f.next()
	if job.cfg.GitHubReports {
		t.Fatal("worker opted in by default")
	}
	job.result <- review.Outcome{Restricted: true, Head: job.job.Approval.Head, Base: job.job.Approval.Base, BaseRef: "trunk",
		Status: "partial", Message: "Incomplete review. Findings stay local.", GateConclusion: "action_required",
		Coverage: &review.ReviewCoverage{Paths: 12, Verified: 10}, Findings: []review.Summary{{Title: "Missing input", Path: "src/index.go", Line: 52, Confirms: 3, Severity: "high"}}}
	r := f.idle().Runs[0]
	if r.Status != "partial" || r.ProjectID != "71-702" {
		t.Fatal("failed to save restricted review")
	}
	return f, "/api/runs/" + r.ID + "/report"
}

func previewSaved(t *testing.T, f *githubConsole, path string) reportPreview {
	t.Helper()
	var v reportPreview
	if json.Unmarshal(f.call(path+"/preview", map[string]string{"mode": "findings"}, 200), &v) != nil || v.Permit == "" ||
		v.Number != 4 || v.Repo != "Atlas/Library" || v.Shown != 1 || v.Withheld != 0 || !strings.Contains(v.Body, "10 of 12") ||
		!strings.Contains(v.Body, "/blob/"+v.Head+"/src/index.go#L52") {
		t.Fatal("incorrect saved preview")
	}
	return v
}

func TestSavedGitHubReportDelivery(t *testing.T) {
	f, path := reportFixture(t)
	cookie := f.cookie
	f.cookie = nil
	f.call(path+"/preview", map[string]string{}, 401)
	f.call(path, map[string]string{}, 401)
	f.cookie = cookie
	f.call(path, map[string]string{"mode": "findings"}, 400)
	f.call(path+"/preview", map[string]string{"mode": "raw"}, 400)
	v := previewSaved(t, f, path)
	f.call(path, map[string]string{"permit": v.Permit, "mode": "findings", "body": "modified"}, 400)
	var bodies []string
	f.remote.mu.Lock()
	f.remote.report = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/Atlas/Library/issues/4/comments" {
			w.WriteHeader(404)
			return
		}
		if r.Method == "GET" {
			_ = json.NewEncoder(w).Encode([]any{})
			return
		}
		var in struct{ Body string }
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(400)
			return
		}
		bodies = append(bodies, in.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 888, "user": map[string]string{"type": "Bot", "login": "argus-test[bot]"}})
	}
	f.remote.mu.Unlock()
	data := map[string]string{"permit": v.Permit, "mode": "findings"}
	f.call(path, data, 200)
	f.call(path, data, 409)
	f.remote.mu.Lock()
	defer f.remote.mu.Unlock()
	if len(bodies) != 1 || bodies[0] != v.Body {
		t.Fatal("unexpected publication")
	}
	db, err := load(f.cfg.State)
	if err != nil {
		t.Fatal(err)
	}
	got := db.Runs[0]
	if got.GitHubReport == nil || got.GitHubReport.URL != "https://github.com/Atlas/Library/pull/4#issuecomment-888" || got.GitHubReport.Shown != 1 ||
		got.Status != "partial" || got.GateConclusion != "action_required" || got.Posted != 0 || strings.Contains(got.Message, "stay local") ||
		db.project("71-702").GitHubReports {
		t.Fatal("incorrect receipt, setting or gate")
	}
}

func TestSavedGitHubReportChanges(t *testing.T) {
	f, path := reportFixture(t)
	post := func(v reportPreview) { f.call(path, map[string]string{"mode": v.Mode, "permit": v.Permit}, 409) }
	v := previewSaved(t, f, path)
	v.Mode = "summary"
	post(v)
	v.Mode = "findings"
	post(v)
	for _, edit := range []func(*github.PullRequest){
		func(pr *github.PullRequest) { pr.Head.SHA = strings.Repeat("e", 40) },
		func(pr *github.PullRequest) { pr.Base.SHA = strings.Repeat("a", 40) },
		func(pr *github.PullRequest) { pr.Base.Ref = "other" },
		func(pr *github.PullRequest) { pr.State = "closed" },
		func(pr *github.PullRequest) { pr.Base.Repo.ID++ },
	} {
		v = previewSaved(t, f, path)
		f.remote.mu.Lock()
		f.remote.editPR = edit
		f.remote.mu.Unlock()
		post(v)
		f.call(path+"/preview", map[string]string{}, 409)
		f.remote.mu.Lock()
		f.remote.editPR = nil
		f.remote.mu.Unlock()
	}
	v = previewSaved(t, f, path)
	f.s.mu.Lock()
	key := permitKey(v.Permit)
	a := f.s.reportPermits[key]
	a.expires = time.Now().Add(-time.Minute)
	f.s.reportPermits[key] = a
	f.s.mu.Unlock()
	post(v)
	v = previewSaved(t, f, path)
	f.s.mu.Lock()
	f.s.db.Runs[0].Findings[0].Title = "Different title"
	f.s.mu.Unlock()
	post(v)
	v = previewSaved(t, f, path)
	cfg := f.state().project(t, "71-702").Policy
	cfg.GitHubReports = true
	f.call(libraryAPI+"settings", cfg, 200)
	post(v)
	if !f.preview(libraryAPI, 4).GitHubReports || f.preview(atlasAPI, 4).GitHubReports {
		t.Fatal("wrong scope of publication consent")
	}
	f.manual(libraryAPI, 4)
	job := f.next()
	if !job.cfg.GitHubReports || !job.job.Approval.Restricted {
		t.Fatal("missing worker policy")
	}
	job.result <- review.Outcome{Status: "completed"}
	f.idle()
}

func TestSavedGitHubReportRequiresVerification(t *testing.T) {
	f, path := reportFixture(t)
	for _, edit := range []func(*Run){
		func(r *Run) { r.Coverage = nil },
		func(r *Run) { r.Coverage = &review.ReviewCoverage{Paths: 12} },
		func(r *Run) { r.Restricted = false },
		func(r *Run) { r.FinishedAt = nil },
		func(r *Run) { r.Reason = "webhook" },
		func(r *Run) { r.Status = "failed" },
	} {
		f.s.mu.Lock()
		original := f.s.db.Runs[0]
		edit(&f.s.db.Runs[0])
		f.s.mu.Unlock()
		f.call(path+"/preview", map[string]string{}, 409)
		f.s.mu.Lock()
		f.s.db.Runs[0] = original
		f.s.mu.Unlock()
	}
}
