package console

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
			`{"number":5,"policyRevision":"old"}`,
			`{"number":0,"passes":1}`, `{"number":1,"passes":null}`, `{"number":1,"passes":0}`,
			`{"number":1,"passes":-1}`, `{"number":1,"passes":1001}`, `{"number":1,"passes":"2"}`,
			`{"number":1,"passes":1.0}`, `{"number":1,"passes":1e1}`, `{"number":1,"passes":true}`,
			`{"number":1,"Passes":1}`, `{"number":1,"passes":1,"passes":2}`,
			`{"number":1,"passes":1,"pass\u0065s":1}`, `{"number":1,"permit":"x","passes":1}`,
			`{"number":0,"permit":null}`, `{"number":0,"permit":"x"}`, `{"number":0,"supplyRun":""}`,
			`{"number":1,"permit":"first","permit":"second"}`, `{"number":1,"permit":"x","supplyRun":null}`,
			`{"number":1,"permit":"x","supplyRun":"a","supplyRun":"b"}`,
			`{"number":1,"permit":"x","supplyChecks":null}`,
			`{"number":1,"permit":"x","supplyChecks":[]}`,
			`{"number":1,"permit":"x","supplyChecks":[null,"b"]}`,
			`{"number":1,"permit":"x","supplyChecks":["a","b",4]}`,
			`{"number":1,"permit":"x","supplyChecks":["a","b","c","d","e","f","g","h"]}`,
			`{"number":1,"permit":"x","supplyChecks":["a","b"],"supplyChecks":["a","b"]}`,
			`{"number":0,"supplyChecks":["full_diff","path_list"]}`,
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

func previewWithPassLimit(t *testing.T, f *githubConsole, number, passes int) revisionPreview {
	t.Helper()
	raw := f.call(atlasAPI+"preview", map[string]int{"number": number, "passes": passes}, 200)
	var v revisionPreview
	if json.Unmarshal(raw, &v) != nil || !v.Allowed || v.Permit == "" || v.Number != number || v.Passes != passes {
		t.Fatalf("preview did not confirm the requested %d passes", passes)
	}
	return v
}

func TestApprovalPassLimitBoundToPermit(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	// Two previews of the same commits must not overwrite one another.
	first := previewWithPassLimit(t, f, 23, 1000)
	second := previewWithPassLimit(t, f, 23, 1)
	for _, v := range []revisionPreview{first, second} {
		req := approvedRun(v)
		req["passes"] = 2
		f.call(atlasAPI+"run", req, 400)
		f.call(atlasAPI+"run", approvedRun(v), 200)
		work := f.next()
		if work.job.Approval == nil || work.job.Approval.Passes != v.Passes {
			t.Fatal("worker lost the pass limit or accepted a submission override")
		}
		work.result <- review.Outcome{Status: "completed"}
		f.idle()
	}
}

func TestApprovalPassLimitAstraOnly(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.s.mu.Lock()
	f.s.db.project("71-701").Models = []string{"heimdallm/lyra/slot-1"}
	f.s.mu.Unlock()
	for _, passes := range []int{1, 1000} {
		f.call(atlasAPI+"preview", map[string]int{"number": 23, "passes": passes}, 400)
	}
	raw := f.call(atlasAPI+"preview", map[string]int{"number": 23}, 200)
	if bytes.Contains(raw, []byte(`"passes"`)) {
		t.Fatal("automatic Heimdallm preview exposed a manual pass limit")
	}
}

func TestApprovalPreviewReflectsProviderChangeBeforePreview(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	displayed := f.state().project(t, "71-701")
	before := f.preview(atlasAPI, 31)
	if before.PolicyRevision == "" || before.PolicyRevision != displayed.PolicyRevision {
		t.Fatal("Astra preview did not identify the displayed policy")
	}

	// A second editor changes the provider before the first editor asks
	// for another preview of exactly the same commits.
	f.s.mu.Lock()
	f.s.heimdallm = true
	f.s.mu.Unlock()
	paid := displayed.Policy
	paid.Models, paid.Budget = []string{"heimdallm/lyra/slot-1"}, 7.25
	f.call(atlasAPI+"settings", paid, 200)
	current := f.state().project(t, "71-701")
	after := f.preview(atlasAPI, 31)
	if !after.Allowed || after.Head != before.Head || after.Base != before.Base ||
		after.PolicyRevision == "" || after.PolicyRevision == displayed.PolicyRevision ||
		after.PolicyRevision != current.PolicyRevision {
		t.Fatal("preview did not signal a provider change on unchanged commits")
	}
	f.call(atlasAPI+"run", approvedRun(before), 409)
	f.call(atlasAPI+"run", approvedRun(after), 200)
	work := f.next()
	if !slices.Equal(work.cfg.Models, paid.Models) || work.cfg.Budget != paid.Budget {
		t.Fatal("worker settings diverged from the previewed policy")
	}
	work.result <- review.Outcome{Status: "completed"}
	f.idle()
}

func TestDiscussionContextRequiresCurrentApprovalAndVisibility(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	start := f.state().project(t, "71-701")
	first := f.preview(atlasAPI, 31)
	if !start.DiscussionContext || !first.DiscussionContext || !start.MergedDiscussions || !first.MergedDiscussions {
		t.Fatal("missing discussion defaults")
	}
	edit := settingsEdit(start)
	edit.DiscussionContext = false
	f.call(atlasSettings, edit, 400)
	edit.MergedDiscussions = false
	edit.DiscussionContext = true
	f.call(atlasSettings, edit, 200)
	f.call(atlasAPI+"run", approvedRun(first), 409)
	current := f.state().project(t, "71-701")
	preview := f.preview(atlasAPI, 31)
	if !preview.DiscussionContext || preview.MergedDiscussions || preview.EarlierCode || preview.PolicyRevision != current.PolicyRevision || preview.PolicyRevision == first.PolicyRevision {
		t.Fatal("missing project choice")
	}
	edit = settingsEdit(current)
	edit.MergedDiscussions = true
	f.call(atlasSettings, edit, 200)
	f.call(atlasAPI+"run", approvedRun(preview), 409)
	current = f.state().project(t, "71-701")
	preview = f.preview(atlasAPI, 31)
	if !preview.MergedDiscussions || !preview.DiscussionContext {
		t.Fatal("preview lost permission scope")
	}
	f.call(atlasAPI+"run", approvedRun(preview), 200)
	work := f.next()
	if !work.cfg.DiscussionContext || !work.cfg.MergedDiscussions || work.cfg.EarlierCode || !f.s.currentPolicy(current.Project, work.job.ID) || f.s.currentPolicy(start.Project, work.job.ID) {
		t.Fatal("wrong policy on dispatch")
	}
	work.result <- review.Outcome{Status: "completed"}
	if run := f.idle().Runs[0]; !run.DiscussionContext || !run.MergedDiscussions {
		t.Fatal("missing discussion setting in the saved review")
	}
	f.remote.mu.Lock()
	f.remote.repos[0].Private = false
	f.remote.mu.Unlock()
	f.call(atlasAPI+"preview", map[string]int{"number": 31}, 409)
	f.register(71, "Atlas/Beacon", 200)
	if p := f.state().project(t, "71-701"); p.DiscussionContext || p.MergedDiscussions {
		t.Fatal("discussion sharing survived a visibility change")
	}
}

func TestEarlierCodeSavedOnceAndBoundToApproval(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	start := f.state().project(t, "71-701")
	first := f.preview(atlasAPI, 31)
	if start.EarlierCode || first.EarlierCode {
		t.Fatal("history on by default")
	}
	edit := settingsEdit(start)
	edit.EarlierCode = true
	f.call(atlasSettings, edit, 200)
	f.call(atlasAPI+"run", approvedRun(first), 409)
	current := f.state().project(t, "71-701")
	for _, number := range []int{31, 32} {
		preview := f.preview(atlasAPI, number)
		if !preview.EarlierCode || preview.PolicyRevision != current.PolicyRevision || preview.PolicyRevision == first.PolicyRevision {
			t.Fatal("missing project choice")
		}
		f.call(atlasAPI+"run", approvedRun(preview), 200)
		work := f.next()
		if !work.cfg.EarlierCode || !f.s.currentPolicy(current.Project, work.job.ID) || f.s.currentPolicy(start.Project, work.job.ID) {
			t.Fatal("wrong policy on dispatch")
		}
		work.result <- review.Outcome{Status: "completed"}
		if !f.idle().Runs[0].EarlierCode {
			t.Fatal("missing dispatched history setting in the saved review")
		}
	}
	f.remote.mu.Lock()
	f.remote.repos[0].Private = false
	f.remote.mu.Unlock()
	f.register(71, "Atlas/Beacon", 200)
	if f.state().project(t, "71-701").EarlierCode {
		t.Fatal("history opt-in survived a visibility change")
	}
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
		len(fields) != 12 || !v.DiscussionContext || !v.MergedDiscussions || v.PolicyRevision == "" || fields["policyRevision"] != v.PolicyRevision ||
		v.Number != 42 || !v.Allowed || !v.Private || !v.Draft || v.Restricted ||
		v.Head != strings.Repeat("d", 40) || v.Base != strings.Repeat("c", 40) || v.BaseRef != "release/next" ||
		len(v.Permit) < 22 || strings.Contains(w.Body.String(), "private-fixture-") {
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
	if !reflect.DeepEqual(work.job.Approval, &want) || work.job.Head != v.Head || work.job.Number != 42 {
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
		if v.Allowed || !v.Restricted || !v.Private || v.Permit != "" {
			t.Fatal("restricted contribution received permission without file-only mode")
		}
	}
	f.remote.mu.Lock()
	f.remote.editPR = nil
	f.remote.repos[0].Private = false
	f.remote.mu.Unlock()
	f.call(atlasAPI+"preview", map[string]int{"number": 1}, 409)
	f.register(71, "Atlas/Beacon", 200)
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

func TestBuildChangesNeedOnlyTheCurrentRevisionPermit(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	v := f.preview(atlasAPI, 13)
	f.call(atlasAPI+"run", approvedRun(v), 200)
	prior := f.next()
	prior.result <- review.Outcome{
		Status: "completed", Head: v.Head, Base: v.Base, BaseRef: v.BaseRef, Restricted: v.Restricted,
		SupplyChain: policy.SupplyChainWithGitlinks([]string{"package-lock.json", ".npmrc", ".github/workflows/test.yml"}, nil),
	}
	if old := f.idle().Runs[0]; old.ID != prior.job.ID || len(old.SupplyChain) != 3 {
		t.Fatal("missing build change summary")
	}
	w := approvalPost(f, atlasAPI+"preview", `{"number":13}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), "supply") || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Permit == "" {
		t.Fatal("preview must only request permission to review the current revision")
	}
	obsolete := approvedRun(v)
	obsolete["supplyRun"] = prior.job.ID
	obsolete["supplyChecks"] = []string{"full_diff", "publishers", "versions_integrity", "registries", "build_sources"}
	f.call(atlasAPI+"run", obsolete, 400)
	f.call(atlasAPI+"run", approvedRun(v), 200)
	work := f.next()
	if a := work.job.Approval; a == nil || a.Head != v.Head || a.Base != v.Base || a.BaseRef != v.BaseRef {
		t.Fatal("lost revision approval")
	}
	work.result <- review.Outcome{Status: "completed"}
	if run := f.idle().Runs[0]; run.SupplyReviewed != "" || len(run.SupplyChecks) > 0 || run.SupplyInventory {
		t.Fatal("new run recorded a human decision")
	}
}

func TestPreviewSizeUsesGitHubCountsWithoutChangingThePermit(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	first := f.preview(atlasAPI, 23)
	if first.Size != nil || !first.Allowed {
		t.Fatal("missing size changed the availability of a preview")
	}
	f.remote.mu.Lock()
	f.remote.editPR = func(pr *github.PullRequest) {
		// Exercise the GitHub wire names independently of the UI response.
		if json.Unmarshal([]byte(`{"changed_files":29,"additions":0,"deletions":218,"commits":3}`), pr) != nil {
			panic("bad fixture")
		}
	}
	f.remote.mu.Unlock()
	v := f.preview(atlasAPI, 23)
	if v.Size == nil || v.Size.Files != 29 || v.Size.Commits == nil || *v.Size.Commits != 3 ||
		v.Size.Additions == nil || *v.Size.Additions != 0 || v.Size.Deletions == nil || *v.Size.Deletions != 218 {
		t.Fatalf("preview lost counts %#v", v.Size)
	}
	if v.Head != first.Head || v.Base != first.Base || v.PolicyRevision != first.PolicyRevision {
		t.Fatal("counts changed the approved revision")
	}
	extra := approvedRun(v)
	extra["size"] = v.Size
	f.call(atlasAPI+"run", extra, 400)
	f.call(atlasAPI+"run", approvedRun(v), 200)
	work := f.next()
	if work.job.Approval == nil || work.job.Approval.Head != v.Head || work.job.Approval.Base != v.Base {
		t.Fatal("revision was not bound to the original commits")
	}
	work.result <- review.Outcome{Status: "completed"}
	f.idle()
}

func TestPreviewSizeTreatsAbsentOrInvalidCountsAsUnknown(t *testing.T) {
	zero, one, negative := 0, 1, -1
	for _, tc := range []struct {
		pr   github.PullRequest
		want *revisionSize
	}{
		{github.PullRequest{Additions: &one, Commits: &one}, nil},
		{github.PullRequest{ChangedFiles: &negative}, nil},
		{github.PullRequest{ChangedFiles: &zero, Additions: &one, Deletions: &one}, &revisionSize{}},
		{github.PullRequest{ChangedFiles: &one, Additions: &zero}, &revisionSize{Files: 1}},
		{github.PullRequest{ChangedFiles: &one, Additions: &negative, Deletions: &one, Commits: &one}, &revisionSize{Files: 1, Commits: &one}},
		{github.PullRequest{ChangedFiles: &one, Additions: &zero, Deletions: &zero, Commits: &zero}, &revisionSize{Files: 1, Additions: &zero, Deletions: &zero}},
	} {
		if got := previewSize(&tc.pr); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("previewSize() = %#v, want %#v", got, tc.want)
		}
	}
}
