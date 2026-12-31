package console

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

const (
	feedbackOrigin = "http://localhost:3815"
	feedbackToken  = "synthetic-administrator-for-feedback-tests"
	feedbackPath   = "/api/projects/8-81/runs/current/feedback"
)

type feedbackFixture struct {
	cfg     Config
	service *Service
	api     http.Handler
	cookie  *http.Cookie
}

func feedbackProject(installation, repo int64, name string) Project {
	return Project{
		ID: projectID(installation, repo), Installation: installation, RepositoryID: repo,
		Repo: name, Branch: "main",
		Policy: Policy{Enabled: true, Gate: "high", Depth: "standard", Team: 8, Budget: 4, TimeoutMinutes: 90, MemoryDays: 30},
	}
}

func feedbackReview(p Project, id string) Run {
	end := time.Now().UTC().Add(-time.Hour)
	return Run{
		ID: id, ProjectID: p.ID, Repo: p.Repo, Number: 17, Reason: "manual", Team: 8, Depth: "standard",
		CreatedAt: end.Add(-time.Minute), FinishedAt: &end,
		Outcome: review.Outcome{
			Status: "completed", GateConclusion: "failure", Head: strings.Repeat("a", 40),
			Findings: []review.Summary{
				{Title: "Unexpected quantity", Path: "basket.go", Line: 4, Confirms: 2},
				{Title: "Legacy finding", Path: "labels.go", Line: 13, Confirms: 1},
				{Title: "Missing label", Path: "labels.go", Line: 17, Confirms: 3},
			},
		},
	}
}

func newFeedbackFixture(t *testing.T) *feedbackFixture {
	t.Helper()
	f := &feedbackFixture{cfg: Config{
		State: filepath.Join(t.TempDir(), "state"), Review: review.Config{Work: t.TempDir()},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Workers: 1,
	}}
	f.open(t)
	t.Cleanup(func() { f.service.Close() })
	a := feedbackProject(8, 81, "Demo/Basket")
	b := feedbackProject(8, 82, "Demo/Catalog")
	c := feedbackProject(9, 91, "Sample/Basket")
	runs := []Run{feedbackReview(a, "current"), feedbackReview(a, "older"), feedbackReview(b, "sibling"), feedbackReview(c, "foreign")}
	runs[1].Depth, runs[1].Status = "deep", "partial"
	f.service.mu.Lock()
	committed := f.service.commit(catalog{DiscussionDefaults: true, Version: 1, Projects: []Project{a, b, c}, Runs: runs})
	f.service.mu.Unlock()
	if !committed {
		t.Fatal("could not initialize offline history")
	}
	return f
}

func (f *feedbackFixture) open(t *testing.T) {
	t.Helper()
	var err error
	f.service, err = Open(t.Context(), f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.api, err = f.service.Admin(feedbackToken)
	if err != nil {
		t.Fatal(err)
	}
	w := f.send(t.Context(), "/api/login", `{"token":"`+feedbackToken+`"}`)
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 1 {
		t.Fatal("login failed")
	}
	f.cookie = w.Result().Cookies()[0]
}

func (f *feedbackFixture) send(ctx context.Context, path, raw string) *httptest.ResponseRecorder {
	method := http.MethodPost
	if raw == "" {
		method = http.MethodGet
	}
	r := httptest.NewRequestWithContext(ctx, method, feedbackOrigin+path, strings.NewReader(raw))
	r.Header.Set("Origin", feedbackOrigin)
	r.Header.Set("X-Argus", "1")
	r.Header.Set("Content-Type", "application/json")
	if f.cookie != nil {
		r.AddCookie(f.cookie)
	}
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w
}

func (f *feedbackFixture) expect(t *testing.T, path, raw string, status int) {
	t.Helper()
	w := f.send(t.Context(), path, raw)
	if w.Code != status || strings.Contains(w.Body.String(), "private-marker") {
		t.Fatalf("%s got %d, want %d", path, w.Code, status)
	}
}

func feedbackBody(index int, outcome string) string {
	return fmt.Sprintf(`{"head":"%s","index":%d,"outcome":"%s"}`, strings.Repeat("a", 40), index, outcome)
}

type feedbackState struct {
	Projects []struct {
		Project
		FeedbackSummary FeedbackSummary `json:"feedbackSummary"`
		Memories        []any           `json:"memories"`
	} `json:"projects"`
	Runs []Run `json:"runs"`
}

func (f *feedbackFixture) state(t *testing.T) feedbackState {
	t.Helper()
	w := f.send(t.Context(), "/api/state", "")
	var v feedbackState
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Projects) == 0 {
		t.Fatal("could not read dashboard")
	}
	return v
}

func TestFeedbackScopePersistenceAndRemoval(t *testing.T) {
	f := newFeedbackFixture(t)
	before := f.state(t)
	if before.Projects[0].FeedbackSummary != (FeedbackSummary{Eligible: 3}) {
		t.Fatal("wrong denominator for mixed depths and partial coverage")
	}
	f.expect(t, feedbackPath, feedbackBody(2, "helpful"), 200)
	first := f.state(t)
	votes := first.Runs[0].Feedback
	if len(votes) != 1 || votes[0].Index != 2 || votes[0].Outcome != "helpful" ||
		votes[0].UpdatedAt.Location() != time.UTC || votes[0].UpdatedAt.Before(*first.Runs[0].FinishedAt) {
		t.Fatal("unexpected vote")
	}
	f.expect(t, feedbackPath, feedbackBody(2, "helpful"), 200)
	if !reflect.DeepEqual(f.state(t).Runs[0].Feedback, votes) {
		t.Fatal("identical request changed the rating timestamp")
	}
	f.expect(t, feedbackPath, feedbackBody(0, "incorrect"), 200)
	f.expect(t, feedbackPath, feedbackBody(2, "duplicate"), 200)
	f.expect(t, "/api/projects/8-81/runs/older/feedback", feedbackBody(2, "follow_up"), 200)
	f.expect(t, "/api/projects/8-82/runs/sibling/feedback", feedbackBody(0, "helpful"), 200)
	after := f.state(t)
	if after.Projects[0].FeedbackSummary != (FeedbackSummary{Eligible: 3, Rated: 3, Incorrect: 1, Duplicate: 1, FollowUp: 1}) ||
		after.Projects[1].FeedbackSummary != (FeedbackSummary{Eligible: 2, Rated: 1, Helpful: 1}) ||
		after.Projects[2].FeedbackSummary != (FeedbackSummary{Eligible: 2}) {
		t.Fatal("project totals crossed a scope or counted an old vote")
	}
	if len(after.Runs[0].Feedback) != 2 || after.Runs[0].Feedback[0].Index != 0 || after.Runs[0].Feedback[1].Index != 2 ||
		!reflect.DeepEqual(before.Runs[0].Outcome, after.Runs[0].Outcome) ||
		!reflect.DeepEqual(before.Projects[0].Project, after.Projects[0].Project) || len(after.Projects[0].Memories) != 0 {
		t.Fatal("feedback affected the review, project policy or memory")
	}
	f.service.Close()
	f.open(t)
	if !reflect.DeepEqual(after, f.state(t)) {
		t.Fatal("feedback changed after restart")
	}
	for range 2 {
		f.expect(t, feedbackPath, feedbackBody(0, "clear"), 200)
	}
	if got := f.state(t).Projects[0].FeedbackSummary; got != (FeedbackSummary{Eligible: 3, Rated: 2, Duplicate: 1, FollowUp: 1}) {
		t.Fatal("clearing a vote changed unrelated ratings")
	}
	f.expect(t, "/api/projects/8-81/remove", `{"repo":"Demo/Basket","confirm":true}`, 200)
	f.expect(t, feedbackPath, feedbackBody(2, "helpful"), 404)
	f.service.Close()
	f.open(t)
	final := f.state(t)
	if len(final.Projects) != 2 || len(final.Runs) != 2 || final.Projects[0].ID != "8-82" ||
		final.Projects[0].FeedbackSummary != after.Projects[1].FeedbackSummary {
		t.Fatal("removal left ratings behind or affected a sibling")
	}
	for _, r := range final.Runs {
		if r.ProjectID == "8-81" {
			t.Fatal("removed project retained its feedback")
		}
	}
}

func TestFeedbackRejectsWrongTargetsAndAmbiguousRequests(t *testing.T) {
	f := newFeedbackFixture(t)
	valid := feedbackBody(0, "helpful")
	before := f.state(t)
	cookie := f.cookie
	f.cookie = nil
	f.expect(t, feedbackPath, valid, 401)
	f.cookie = cookie
	f.expect(t, feedbackPath, "", 405)
	f.expect(t, "/api/projects/8-81/runs/unknown/feedback", valid, 404)
	f.expect(t, "/api/projects/8-82/runs/current/feedback", valid, 404)
	f.expect(t, "/api/projects/9-91/runs/current/feedback", valid, 404)
	f.expect(t, "/api/projects/8-81/runs/foreign/feedback", valid, 404)
	f.expect(t, feedbackPath, strings.ReplaceAll(valid, strings.Repeat("a", 40), strings.Repeat("b", 40)), 409)
	f.expect(t, feedbackPath, feedbackBody(1, "incorrect"), 409)
	f.expect(t, feedbackPath, feedbackBody(3, "helpful"), 409)
	f.expect(t, "/api/projects/8-81/runs/older/feedback", valid, 409)
	change := func(a, b string) string { return strings.Replace(valid, a, b, 1) }
	for _, raw := range []string{
		"{}", "null", "[]", valid + " {}", feedbackBody(-1, "helpful"), feedbackBody(100, "helpful"),
		feedbackBody(0, "other"), feedbackBody(0, "follow-up"), change("helpful", ""), change("helpful", "HELPFUL"),
		change(`"index":0,`, ""), change(`"index":0`, `"index":null`), change(`"index":0`, `"index":0.0`),
		change(`"index":0`, `"index":0,"index":2`), change(`"index":0`, `"Index":0`),
		change(`"outcome"`, `"outcome":"clear","outcome"`), change(`"head"`, `"head":null,"head"`),
		change(strings.Repeat("a", 40), "deadbee"), change("{", `{"note":"private-marker",`),
		change("{", `{"updatedAt":"2026-01-01T00:00:00Z",`),
	} {
		f.expect(t, feedbackPath, raw, 400)
	}
	w := httptest.NewRecorder()
	f.service.Webhook().ServeHTTP(w, httptest.NewRequest("POST", feedbackPath, strings.NewReader(valid)))
	if w.Code != 404 {
		t.Fatal("feedback exposed through webhook")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if f.send(ctx, feedbackPath, valid).Code != 408 {
		t.Fatal("disconnected request mutated feedback")
	}
	if !reflect.DeepEqual(before, f.state(t)) {
		t.Fatal("a rejected request changed state")
	}
}

func TestFeedbackEligibilityAndStoredValidation(t *testing.T) {
	p := feedbackProject(8, 81, "Demo/Basket")
	r := feedbackReview(p, "current")
	vote := FindingFeedback{Index: 0, Outcome: "helpful", UpdatedAt: time.Now().UTC()}
	r.Feedback = []FindingFeedback{vote}
	if !validFeedback(r) {
		t.Fatal("eligible review rejected")
	}
	for _, change := range []func(*Run){
		func(r *Run) { r.FinishedAt = nil }, func(r *Run) { r.Number = 0 },
		func(r *Run) { r.Head = "bad" }, func(r *Run) { r.Status = "queued" },
		func(r *Run) { r.Status = "canceled" }, func(r *Run) { r.Status = "failed" },
		func(r *Run) { r.Status = "skipped" }, func(r *Run) { r.Depth = "deep" },
		func(r *Run) { r.Findings[0].Line = 0 }, func(r *Run) { r.Findings[0].Path = "" },
		func(r *Run) { r.Findings[0].Title = " " }, func(r *Run) { r.Findings[0].Confirms = 1 },
		func(r *Run) { r.Feedback[0].Index = 3 }, func(r *Run) { r.Feedback[0].Outcome = "clear" },
		func(r *Run) { r.Feedback[0].UpdatedAt = time.Time{} },
		func(r *Run) { r.Feedback = append(r.Feedback, vote) },
		func(r *Run) { r.Feedback = make([]FindingFeedback, maxFeedbackFindings+1) },
	} {
		bad := r
		bad.Feedback = slices.Clone(r.Feedback)
		bad.Findings = slices.Clone(r.Findings)
		change(&bad)
		if validFeedback(bad) || feedbackTotals([]Run{bad})[p.ID].Rated != 0 {
			t.Fatal("accepted an invalid stored rating")
		}
	}
	r.Head = strings.Repeat("b", 64)
	if !validFeedback(r) {
		t.Fatal("valid full object ID rejected")
	}
	r.Feedback = append(r.Feedback, vote)
	dir := t.TempDir()
	if err := (catalog{Version: 1, Projects: []Project{p}, Runs: []Run{r}}).save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := load(dir); err == nil {
		t.Fatal("catalog accepted duplicate ratings")
	}
	for _, malformed := range []string{
		`{"outcome":"helpful","updatedAt":"2026-01-01T00:00:00Z"}`,
		`{"index":0,"index":1,"outcome":"helpful","updatedAt":"2026-01-01T00:00:00Z"}`,
		`{"index":0,"outcome":"clear","updatedAt":"2026-01-01T00:00:00Z"}`,
		`{"index":0,"outcome":"incorrect","updatedAt":"2026-01-01T00:00:00+03:00"}`,
	} {
		var invalid FindingFeedback
		if json.Unmarshal([]byte(malformed), &invalid) == nil {
			t.Fatal("invalid vote record accepted")
		}
	}
}

func TestFeedbackSnapshotsRollbackAndPruning(t *testing.T) {
	f := newFeedbackFixture(t)
	f.expect(t, feedbackPath, feedbackBody(0, "helpful"), 200)
	f.expect(t, feedbackPath, feedbackBody(2, "duplicate"), 200)
	s := f.service
	s.mu.Lock()
	snapshot := s.db.clone()
	s.mu.Unlock()
	original := slices.Clone(snapshot.run("current").Feedback)
	f.expect(t, feedbackPath, feedbackBody(0, "incorrect"), 200)
	f.expect(t, feedbackPath, feedbackBody(2, "clear"), 200)
	if !reflect.DeepEqual(snapshot.run("current").Feedback, original) {
		t.Fatal("earlier catalog snapshot was mutated")
	}
	before := f.state(t)
	s.mu.Lock()
	s.cfg.State = filepath.Join(f.cfg.State, "missing")
	s.mu.Unlock()
	f.expect(t, feedbackPath, feedbackBody(0, "follow_up"), 500)
	s.mu.Lock()
	s.cfg.State = f.cfg.State
	s.mu.Unlock()
	if !reflect.DeepEqual(before, f.state(t)) {
		t.Fatal("failed persistence changed feedback")
	}
	s.mu.Lock()
	next := s.db.clone()
	for i := range maxHistory {
		newer := feedbackReview(next.Projects[0], fmt.Sprintf("new-%d", i))
		newer.Findings = nil
		next.Runs = append([]Run{newer}, next.Runs...)
	}
	ok := s.commit(next)
	s.mu.Unlock()
	if !ok {
		t.Fatal("failed to prune history")
	}
	f.expect(t, feedbackPath, feedbackBody(0, "helpful"), 404)
	if got := f.state(t).Projects[0].FeedbackSummary; got != (FeedbackSummary{}) {
		t.Fatal("pruned votes contributed to the sample")
	}
}

func TestFeedbackConcurrentSnapshots(t *testing.T) {
	f := newFeedbackFixture(t)
	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			vote := []string{"helpful", "incorrect", "duplicate", "follow_up"}[i%4]
			if w := f.send(t.Context(), feedbackPath, feedbackBody(i%2*2, vote)); w.Code != 200 {
				t.Errorf("concurrent write returned %d", w.Code)
			}
		})
		group.Go(func() {
			w := f.send(t.Context(), "/api/state", "")
			var state feedbackState
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || len(state.Projects) == 0 {
				t.Error("invalid concurrent snapshot")
				return
			}
			got := state.Projects[0].FeedbackSummary
			if got != feedbackTotals(state.Runs)["8-81"] || got.Rated > 2 {
				t.Error("feedback summary assembled from different catalog versions")
			}
		})
	}
	group.Wait()
	state := f.state(t)
	if len(state.Runs[0].Feedback) != 2 || state.Projects[0].FeedbackSummary.Rated != 2 {
		t.Fatal("concurrent replacement lost or duplicated a vote")
	}
}

func BenchmarkFeedbackTotals(b *testing.B) {
	// Exercise the full retained history with all summaries present, half
	// of them rated. This measures aggregation, excluding disk and HTTP.
	now := time.Now().UTC()
	p := feedbackProject(8, 81, "Demo/Basket")
	runs := make([]Run, maxHistory)
	for i := range runs {
		r := feedbackReview(p, fmt.Sprint(i))
		r.Findings = make([]review.Summary, maxFeedbackFindings)
		for j := range r.Findings {
			r.Findings[j] = review.Summary{Confirms: 3, Title: "Label changed", Path: "labels.go", Line: j + 1}
			if j%2 == 0 {
				r.Feedback = append(r.Feedback, FindingFeedback{Index: j, Outcome: "helpful", UpdatedAt: now})
			}
		}
		runs[i] = r
	}
	b.ReportAllocs()
	for b.Loop() {
		got := feedbackTotals(runs)[p.ID]
		if got.Eligible != maxHistory*maxFeedbackFindings || got.Rated != got.Eligible/2 {
			b.Fatal("wrong totals")
		}
	}
}
