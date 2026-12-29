package console

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

func approvalPost(f *githubConsole, path, data string) *httptest.ResponseRecorder {
	const origin = "http://localhost:3700"
	req := httptest.NewRequest("POST", origin+path, strings.NewReader(data))
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Argus", "1")
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(f.cookie)
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, req)
	return w
}

func approvedRun(v revisionPreview) map[string]any {
	return map[string]any{"number": v.Number, "permit": v.Permit}
}

func TestApprovalRequestContract(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	valid := map[string]int{"number": 5}
	f.call("/api/projects/71-999/preview", valid, 404)
	for _, path := range []string{atlasAPI + "preview", atlasAPI + "run"} {
		cookie := f.cookie
		f.cookie = nil
		f.call(path, valid, 401)
		f.cookie = cookie
		f.call(path, nil, 405)
		w := httptest.NewRecorder()
		f.s.Webhook().ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 404 {
			t.Fatal("manual authorization exposed on webhook listener")
		}
		for _, raw := range []string{
			"null", "[]", "{}", `{"number":null}`, `{"number":-1}`, `{"number":2147483648}`,
			`{"number":1.0}`, `{"number":"0"}`, `{"Number":0}`, `{"number":1,"number":0}`,
			`{"number":1,"Number":0}`, `{"number":5}{}`, `{"number":5,"head":"head"}`,
			`{"number":5,"baseRef":"main"}`, `{"number":5,"restricted":false}`,
			`{"number":0,"permit":null}`, `{"number":0,"permit":"x"}`, `{"number":0,"supplyRun":""}`,
			`{"number":1,"permit":"first","permit":"second"}`, `{"number":1,"permit":"x","supplyRun":null}`,
			`{"number":1,"permit":"x","supplyRun":"a","supplyRun":"b"}`,
		} {
			w := approvalPost(f, path, raw)
			if w.Code != 400 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s with %s returned %d or allowed caching", path, raw, w.Code)
			}
		}
	}
	f.call(atlasAPI+"preview", map[string]int{"number": 0}, 400)
	f.call(atlasAPI+"preview", map[string]any{"number": 5, "permit": "x"}, 400)
	f.call(atlasAPI+"run", valid, 400)
	f.call(atlasAPI+"run", map[string]any{"number": 5, "permit": "x"}, 409)
	if len(f.state().Runs) != 0 {
		t.Fatal("an invalid manual approval admitted a run")
	}
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	job := f.next()
	if job.job.Number != 0 || job.job.Head != "" || job.job.Approval != nil {
		t.Fatal("manual map refresh acquired a PR approval")
	}
	job.result <- review.Outcome{Status: "completed"}
	f.idle()
}

func TestApprovalExactRevisionSingleUse(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.remote.mu.Lock()
	f.remote.editPR = func(pr *github.PullRequest) { pr.Draft, pr.Base.Ref = true, "release/next" }
	f.remote.mu.Unlock()
	w := approvalPost(f, atlasAPI+"preview", `{"number":42}`)
	var v revisionPreview
	var fields map[string]any
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), &v) != nil || json.Unmarshal(w.Body.Bytes(), &fields) != nil ||
		len(fields) != 9 || v.Number != 42 || !v.Allowed || !v.Private || !v.Draft || v.Restricted ||
		v.Head != strings.Repeat("d", 40) || v.Base != strings.Repeat("c", 40) || v.BaseRef != "release/next" ||
		len(v.Permit) < 22 || v.SupplyRun != "" || strings.Contains(w.Body.String(), "private-fixture-") {
		t.Fatal("preview disclosed unnecessary fields or failed to identify the live revision")
	}
	if len(f.state().Runs) != 0 {
		t.Fatal("preview started the review")
	}
	raw, _ := json.Marshal(approvedRun(v))
	results := make(chan int, 12)
	for range cap(results) {
		go func() {
			results <- approvalPost(f, atlasAPI+"run", string(raw)).Code
		}()
	}
	count := map[int]int{}
	for range cap(results) {
		count[<-results]++
	}
	if count[200] != 1 || count[409] != cap(results)-1 {
		t.Fatalf("unexpected concurrent permit admissions %v", count)
	}
	work := f.next()
	want := webhook.Approval{Head: v.Head, Base: v.Base, BaseRef: v.BaseRef}
	if work.job.Approval == nil || *work.job.Approval != want || work.job.Head != v.Head || work.job.Number != 42 {
		t.Fatal("job lost its approved revision")
	}
	work.result <- review.Outcome{Status: "completed"}
	if len(f.idle().Runs) != 1 {
		t.Fatal("concurrent admissions duplicated the run")
	}
	disk, err := os.ReadFile(filepath.Join(f.cfg.State, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{disk, f.call("/api/state", nil, 200), f.call(atlasAPI+"run", approvedRun(v), 409)} {
		if bytes.Contains(raw, []byte(v.Permit)) || bytes.Contains(raw, []byte("private-fixture-")) {
			t.Fatal("permit or private PR metadata escaped the preview")
		}
	}
}

func TestApprovalFreshProvenanceAndVisibility(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	for _, change := range []func(*github.PullRequest){
		func(pr *github.PullRequest) { pr.Head.Repo.ID++ },
		func(pr *github.PullRequest) { pr.User.Type = "Bot" },
		func(pr *github.PullRequest) { pr.AuthorAssociation = "NONE" },
	} {
		f.remote.mu.Lock()
		f.remote.editPR = change
		f.remote.mu.Unlock()
		v := f.preview(atlasAPI, 1)
		if v.Allowed || !v.Restricted || !v.Private || v.Permit != "" || v.SupplyRun != "" {
			t.Fatal("restricted contribution received permission without file-only mode")
		}
	}
	f.remote.mu.Lock()
	f.remote.editPR = nil
	f.remote.repos[0].Private = false
	f.remote.mu.Unlock()
	v := f.preview(atlasAPI, 1)
	if v.Private || !v.Restricted || v.Allowed || v.Permit != "" {
		t.Fatal("stale registration privacy overrode live GitHub metadata")
	}
	f.s.mu.Lock()
	active := len(f.s.approvals)
	f.s.cfg.Review.FileOnly = true
	f.s.mu.Unlock()
	if active != 0 {
		t.Fatal("blocked previews retained permits")
	}
	v = f.preview(atlasAPI, 1)
	if !v.Allowed || v.Private || !v.Restricted || v.Permit == "" {
		t.Fatal("file-only review could not obtain a restricted approval")
	}
	f.call(atlasAPI+"run", approvedRun(v), 200)
	work := f.next()
	if !work.cfg.FileOnly || work.job.Approval == nil || !work.job.Approval.Restricted {
		t.Fatal("restricted decision did not reach the file-only worker")
	}
	work.result <- review.Outcome{Status: "completed"}
	f.idle()
}

func TestApprovalRejectsUnverifiableGitHubMetadata(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	for _, tc := range []struct {
		edit func(*github.PullRequest)
		want int
	}{
		{func(pr *github.PullRequest) { pr.Number++ }, 502},
		{func(pr *github.PullRequest) { pr.Base.Repo.ID++ }, 502},
		{func(pr *github.PullRequest) { pr.Base.Repo.FullName = "Hera/Beacon" }, 502},
		{func(pr *github.PullRequest) { pr.Base.Ref = "bad..ref" }, 502},
		{func(pr *github.PullRequest) { pr.Head.SHA = "" }, 502},
		{func(pr *github.PullRequest) { pr.State = "closed" }, 409},
	} {
		f.remote.mu.Lock()
		f.remote.editPR = tc.edit
		f.remote.mu.Unlock()
		raw := f.call(atlasAPI+"preview", map[string]int{"number": 1}, tc.want)
		if bytes.Contains(raw, []byte("private-fixture-")) || bytes.Contains(raw, []byte("permit")) {
			t.Fatal("failed validation disclosed GitHub metadata or an approval")
		}
	}
	f.remote.mu.Lock()
	f.remote.editPR = nil
	f.remote.repos[0].Archived = true
	f.remote.mu.Unlock()
	f.call(atlasAPI+"preview", map[string]int{"number": 1}, 502)
	f.remote.mu.Lock()
	f.remote.repos[0].Archived = false
	f.remote.repos[0].ID++
	f.remote.mu.Unlock()
	f.call(atlasAPI+"preview", map[string]int{"number": 1}, 502)
	if n := len(f.s.approvals); n != 0 {
		t.Fatalf("failed previews retained %d permits", n)
	}
}

func TestApprovalScopeExpiryAndRevocation(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	run := atlasAPI + "run"
	v := f.preview(atlasAPI, 7)
	f.call("/api/projects/72-801/run", approvedRun(v), 409)
	f.call(run, approvedRun(v), 409)
	v = f.preview(atlasAPI, 7)
	wrong := approvedRun(v)
	wrong["number"] = 8
	f.call(run, wrong, 409)
	f.call(run, approvedRun(v), 409)

	v = f.preview(atlasAPI, 7)
	f.s.mu.Lock()
	a := f.s.approvals[permitKey(v.Permit)]
	left := time.Until(a.expires)
	a.expires = time.Now().Add(-time.Second)
	f.s.approvals[permitKey(v.Permit)] = a
	f.s.mu.Unlock()
	if left <= 4*time.Minute || left > 5*time.Minute {
		t.Fatalf("unexpected approval lifetime %v", left)
	}
	f.call(run, approvedRun(v), 409)

	// Failed queue admission also consumes the permit.
	v = f.preview(atlasAPI, 7)
	f.s.mu.Lock()
	f.s.engine = false
	f.s.mu.Unlock()
	f.call(run, approvedRun(v), 409)
	f.s.mu.Lock()
	f.s.engine = true
	f.s.mu.Unlock()
	f.call(run, approvedRun(v), 409)

	v = f.preview(atlasAPI, 7)
	p := f.state().project(t, "71-701").Policy
	changed := p
	changed.Gate = "high"
	f.call(atlasAPI+"settings", changed, 200)
	f.call(atlasAPI+"settings", p, 200)
	f.call(run, approvedRun(v), 409)
	v = f.preview(atlasAPI, 7)
	f.call(atlasAPI+"remove", confirmRemoval("Atlas/Beacon"), 200)
	f.register(71, "Atlas/Beacon", 200)
	f.call(run, approvedRun(v), 409)

	v = f.preview(atlasAPI, 7)
	f.s.mu.Lock()
	f.s.cfg.Review.FileOnly = true
	f.s.mu.Unlock()
	f.call(run, approvedRun(v), 409)
	v = f.preview(atlasAPI, 7)
	f.s.Close()
	f.open()
	f.call(run, approvedRun(v), 409)
	if len(f.state().Runs) != 0 {
		t.Fatal("expired, consumed or revoked permission started work")
	}
}

func TestApprovalPreviewBound(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	tokens := map[string]bool{}
	for range maxPermits {
		v := f.preview(atlasAPI, 3)
		if v.Permit == "" || tokens[v.Permit] {
			t.Fatal("reused an existing approval")
		}
		tokens[v.Permit] = true
	}
	f.call(atlasAPI+"preview", map[string]int{"number": 3}, 429)
	f.s.mu.Lock()
	for key, a := range f.s.approvals {
		a.expires = time.Now().Add(-time.Minute)
		f.s.approvals[key] = a
	}
	f.s.mu.Unlock()
	v := f.preview(atlasAPI, 3)
	if tokens[v.Permit] || len(f.s.approvals) != 1 {
		t.Fatal("expired approvals retained or reused")
	}
}

func TestApprovalRevocationDuringPreview(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, "71-701").Policy
	for _, change := range []func(){
		func() {
			changed := p
			changed.Depth = "deep"
			f.call(atlasAPI+"settings", changed, 200)
			f.call(atlasAPI+"settings", p, 200)
		},
		func() {
			f.s.mu.Lock()
			f.s.app = &github.App{}
			f.s.mu.Unlock()
		},
	} {
		entered, release := make(chan struct{}), make(chan struct{})
		f.remote.mu.Lock()
		f.remote.editPR = func(*github.PullRequest) {
			close(entered)
			<-release
		}
		f.remote.mu.Unlock()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			done <- approvalPost(f, atlasAPI+"preview", `{"number":10}`)
		}()
		func() {
			defer close(release)
			select {
			case <-entered:
				change()
			case <-time.After(5 * time.Second):
				t.Fatal("GitHub detail lookup did not start")
			}
		}()
		w := <-done
		if w.Code != 409 || strings.Contains(w.Body.String(), "permit") || len(f.s.approvals) != 0 {
			t.Fatal("a midflight settings or GitHub App change failed to invalidate the reservation")
		}
	}
}

func TestApprovalRevocationWhileQueued(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.manual(atlasAPI, 11)
	first := f.next()
	f.manual(atlasAPI, 12)
	p := f.state().project(t, "71-701").Policy
	p.Gate = "all"
	f.call(atlasAPI+"settings", p, 200)
	first.result <- review.Outcome{Status: "completed"}
	view := f.idle()
	if len(view.Runs) != 2 || view.Runs[0].Status != "canceled" || view.Runs[0].StartedAt != nil ||
		view.Runs[1].Status != "completed" || len(f.s.approvedJobs) != 0 {
		t.Fatal("manual review retained an obsolete approval across a policy change")
	}
}

func TestApprovalSupplyEvidence(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	v := f.preview(atlasAPI, 13)
	if v.SupplyRun != "" {
		t.Fatal("no prior evidence exists")
	}
	f.call(atlasAPI+"run", approvedRun(v), 200)
	prior := f.next()
	prior.result <- review.Outcome{
		Status: "completed", Head: v.Head, Base: v.Base, BaseRef: v.BaseRef, Restricted: v.Restricted,
		SupplyChain: []policy.Failure{{Name: "fixture", Path: "manifest", Reason: "verify"}},
	}
	evidence := f.idle().Runs[0]
	if evidence.ID != prior.job.ID {
		t.Fatal("missing evidence fixture")
	}
	v = f.preview(atlasAPI, 13)
	if v.SupplyRun != evidence.ID {
		t.Fatal("eligible completed evidence missing from preview")
	}
	// An unchecked verification box omits supplyRun. The worker must not
	// infer independent verification merely from the prior report.
	f.call(atlasAPI+"run", approvedRun(v), 200)
	unchecked := f.next()
	if unchecked.job.Approval == nil || unchecked.job.Approval.SupplyRun != "" {
		t.Fatal("supply verification was implicitly granted")
	}
	unchecked.result <- review.Outcome{Status: "completed", Head: v.Head, Base: v.Base, BaseRef: v.BaseRef}
	f.idle()

	v = f.preview(atlasAPI, 13)
	request := approvedRun(v)
	request["supplyRun"] = unchecked.job.ID
	f.call(atlasAPI+"run", request, 409)
	for _, edit := range []func(*Run){
		func(r *Run) { r.ProjectID = "72-801" },
		func(r *Run) { r.Repo = "Hera/Beacon" },
		func(r *Run) { r.Restricted = !r.Restricted },
		func(r *Run) { r.Number++ },
		func(r *Run) { r.Head = strings.Repeat("f", 40) },
		func(r *Run) { r.Base = strings.Repeat("e", 40) },
		func(r *Run) { r.BaseRef = "different-branch" },
		func(r *Run) { r.BaseRef = "" },
		func(r *Run) { r.Status = "partial" },
		func(r *Run) { r.FinishedAt = nil },
		func(r *Run) { r.SupplyChain = nil },
		func(r *Run) { r.SupplyReviewed = "already-reviewed" },
	} {
		v = f.preview(atlasAPI, 13)
		request = approvedRun(v)
		request["supplyRun"] = evidence.ID
		f.s.mu.Lock()
		edit(f.s.db.run(evidence.ID))
		f.s.mu.Unlock()
		f.call(atlasAPI+"run", request, 409)
		if f.preview(atlasAPI, 13).SupplyRun != "" {
			t.Fatal("ineligible supply evidence offered for verification")
		}
		f.s.mu.Lock()
		*f.s.db.run(evidence.ID) = evidence
		f.s.mu.Unlock()
	}
	v = f.preview(atlasAPI, 13)
	request = approvedRun(v)
	request["supplyRun"] = evidence.ID
	f.call(atlasAPI+"run", request, 200)
	verified := f.next()
	if verified.job.Approval == nil || verified.job.Approval.SupplyRun != evidence.ID ||
		verified.job.Approval.BaseRef != v.BaseRef || v.BaseRef != evidence.BaseRef {
		t.Fatal("explicit supply verification did not reach the worker")
	}
	verified.result <- review.Outcome{Status: "completed", Head: v.Head, Base: v.Base, BaseRef: v.BaseRef, SupplyReviewed: evidence.ID}
	f.idle()
}

func TestApprovalSupplyEvidencePrunedWhileQueued(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.manual(atlasAPI, 17)
	prior := f.next()
	grant := prior.job.Approval
	prior.result <- review.Outcome{
		Status: "completed", Head: grant.Head, Base: grant.Base, BaseRef: grant.BaseRef,
		SupplyChain: []policy.Failure{{Name: "fixture", Path: "manifest", Reason: "verify"}},
	}
	f.idle()
	f.manual(atlasAPI, 18)
	blocker := f.next()
	v := f.preview(atlasAPI, 17)
	req := approvedRun(v)
	req["supplyRun"] = prior.job.ID
	f.call(atlasAPI+"run", req, 200)

	// Other workers may finish enough work to rotate the original report
	// before this approval reaches the front of its queue.
	f.s.mu.Lock()
	evidence := *f.s.db.run(prior.job.ID)
	f.s.db.Runs = f.s.db.Runs[:len(f.s.db.Runs)-1]
	for i := range maxHistory {
		f.s.db.Runs = append(f.s.db.Runs, Run{ID: fmt.Sprintf("retained-%d", i), ProjectID: evidence.ProjectID,
			Repo: evidence.Repo, Number: 19, FinishedAt: evidence.FinishedAt, Outcome: review.Outcome{Status: "completed"}})
	}
	f.s.db.Runs = append(f.s.db.Runs, evidence)
	f.s.persist()
	pruned := f.s.db.run(evidence.ID) == nil
	f.s.mu.Unlock()

	blocker.result <- review.Outcome{Status: "completed"}
	runs := f.idle().Runs
	if !pruned || runs[0].Number != 17 || runs[0].StartedAt != nil || runs[0].Status != "canceled" {
		t.Fatal("job retained verification after its prior evidence was pruned")
	}
}
