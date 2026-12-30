package console

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/review"
)

func operationReview(p Project, i int) Run {
	created := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	start := created.Add(time.Millisecond)
	end := start.Add(2 * time.Millisecond)
	return Run{
		ID: fmt.Sprintf("test-run-%d", i), Repo: p.Repo, ProjectID: p.ID, Number: 42,
		CreatedAt: created, StartedAt: &start, FinishedAt: &end,
		Outcome: review.Outcome{
			Status: "completed", Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), BaseRef: "main",
		},
	}
}

func operationJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOperationsEmptyAndObservedZero(t *testing.T) {
	got, at := operationScorecards(nil, nil)
	if at != nil || got.Projects == nil || got.Organizations == nil || got.All != (OperationScorecard{}) {
		t.Fatal("empty history must expose empty objects and an unknown sample time")
	}
	body := operationJSON(t, got)
	for _, part := range []string{
		`"queue":{"samples":0,"medianMs":null,"p95Ms":null}`,
		`"inputTokens":null,"outputTokens":null,"costSamples":0,"costUsd":null`,
		`"organizations":{}`, `"projects":{}`,
	} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %q in %s", part, body)
		}
	}

	p := feedbackProject(8, 11, "First/One")
	r := operationReview(p, 1)
	r.StartedAt, r.FinishedAt = &r.CreatedAt, &r.CreatedAt
	r.InputTokens, r.OutputTokens = 11, 7
	got, at = operationScorecards([]Project{p}, []Run{r})
	if at == nil || !at.Equal(r.CreatedAt) || at == r.FinishedAt {
		t.Fatal("sample timestamp must be an independent copy")
	}
	body = operationJSON(t, got.All)
	for _, part := range []string{
		`"queue":{"samples":1,"medianMs":0,"p95Ms":0}`, `"completion":{"samples":1,"medianMs":0,"p95Ms":0}`,
		`"execution":{"samples":1,"medianMs":0,"p95Ms":0}`,
		`"astra":{"started":1,"usageSamples":1,"inputTokens":11,"outputTokens":7,"costSamples":1,"costUsd":0}`,
	} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %q in %s", part, body)
		}
	}
}

func TestOperationsStatusesAndRevisionScopes(t *testing.T) {
	a := feedbackProject(8, 11, "First/One")
	b := feedbackProject(8, 12, "First/Two")
	c := feedbackProject(9, 13, "Second/One")
	d := feedbackProject(10, 14, "Empty/None")
	var runs []Run
	for i, status := range []string{"completed", "partial", "failed", "canceled", "skipped", "unknown", "completed", "partial"} {
		r := operationReview(a, i)
		r.Status = status
		switch i {
		case 0:
			r.Repo, r.GateConclusion = "first/one", "failure"
		case 1:
			r.Head, r.Base = strings.ToUpper(r.Head), strings.ToUpper(r.Base)
			r.GateConclusion = "action_required"
		case 2:
			r.GateConclusion = "other"
		case 3:
			r.StartedAt, r.GateConclusion, r.Base = nil, "cancelled", ""
		case 4:
			r.GateConclusion = "neutral"
			r.Head = strings.Repeat("d", 40)
		case 5:
			r.Number++
		case 6:
			r.BaseRef, r.GateConclusion = "Main", "success"
		case 7:
			r.Base = strings.Repeat("e", 40)
		}
		runs = append(runs, r)
	}
	runs = append(runs, operationReview(b, 8), operationReview(c, 9))
	got, _ := operationScorecards([]Project{a, b, c, d}, runs)
	x := got.Projects[a.ID]
	if x.Attempts != 8 || x.Completed != 2 || x.Partial != 2 || x.Failed != 1 || x.Canceled != 1 ||
		x.Skipped != 1 || x.Unavailable != 1 || x.RepeatAttempts != 2 || x.RevisionSamples != 7 ||
		x.Checks != (OperationChecks{Reported: 5, Success: 1, Neutral: 1, Failure: 1, ActionRequired: 1, Canceled: 1}) ||
		x.Queue.Samples != 7 || x.Completion.Samples != 2 || x.Execution.Samples != 2 || x.Providers.Astra.Started != 7 {
		t.Fatalf("wrong project summary %+v", x)
	}
	if len(got.Projects) != 4 || len(got.Organizations) != 3 || got.Organizations["Empty"] != (OperationScorecard{}) ||
		got.Projects[d.ID] != (OperationScorecard{}) || got.Organizations["First"].Attempts != 9 ||
		got.Organizations["Second"].Attempts != 1 || got.Organizations["First"].RepeatAttempts != 2 ||
		got.Organizations["Second"].RepeatAttempts != 0 || got.All.Attempts != 10 || got.All.RepeatAttempts != 2 ||
		got.All.RevisionSamples != 9 || got.Projects[b.ID].Attempts != 1 || got.Projects[c.ID].Attempts != 1 {
		t.Fatalf("wrong rollup %s", operationJSON(t, got))
	}
}

func TestOperationsRepeatRequiresRecordedRevision(t *testing.T) {
	p := feedbackProject(8, 11, "First/One")
	var runs []Run
	for i := range 9 {
		r := operationReview(p, i)
		switch i {
		case 0:
			r.Head = ""
		case 1:
			r.Base = strings.Repeat("0", 40)
		case 2:
			r.Head = strings.Repeat("0", 40)
		case 3:
			r.Base = strings.Repeat("b", 64)
		case 4:
			r.BaseRef = ""
		case 5:
			r.BaseRef = "bad\nbranch"
		case 6:
			r.BaseRef = strings.Repeat("a", 1025)
		case 7, 8:
			r.Head, r.Base = strings.Repeat("a", 64), strings.Repeat("b", 64)
		}
		runs = append(runs, r)
	}
	got, _ := operationScorecards([]Project{p}, runs)
	if got.All.Attempts != len(runs) || got.All.RevisionSamples != 2 || got.All.RepeatAttempts != 1 {
		t.Fatalf("invented a revision from incomplete data %+v", got.All)
	}
}

func TestOperationsIgnoredScopesAndBounds(t *testing.T) {
	p := feedbackProject(8, 11, "First/One")
	q := feedbackProject(9, 13, "Second/One")
	var runs, ignored []Run
	for i := range maxHistory + 1 {
		r := operationReview(p, i)
		if i == maxHistory {
			end := r.FinishedAt.Add(time.Hour)
			r.FinishedAt, r.Status = &end, "failed"
		}
		runs = append(runs, r)
		outside := r
		later := r.FinishedAt.Add(2 * time.Hour)
		outside.FinishedAt, outside.Status = &later, "failed"
		switch i % 6 {
		case 0:
			outside.ProjectID = q.ID
		case 1:
			outside.Repo = q.Repo
		case 2:
			outside.Number = 0
		case 3:
			outside.Number = -1
		case 4:
			outside.FinishedAt = nil
		case 5:
			outside.ID = ""
		}
		ignored = append(ignored, outside)
	}
	projects := []Project{p}
	want, at := operationScorecards(projects, runs)
	if want.All.Attempts != maxHistory || want.All.Completed != maxHistory || want.All.RepeatAttempts != maxHistory-1 ||
		at == nil || !at.Equal(*runs[0].FinishedAt) {
		t.Fatal("retained history bound incorrect")
	}
	forged := q
	forged.ID = p.ID
	got, gotAt := operationScorecards([]Project{forged, p}, append(ignored, runs...))
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotAt, at) {
		t.Fatal("ignored scopes changed valid rollups or timestamp")
	}
	got, gotAt = operationScorecards(projects, []Run{runs[0], runs[0]})
	if got.All.Attempts != 1 || got.All.RepeatAttempts != 0 || !reflect.DeepEqual(gotAt, at) {
		t.Fatal("duplicated record counted as another attempt")
	}
}

func TestOperationsServiceTimeline(t *testing.T) {
	p := feedbackProject(8, 11, "First/One")
	var runs []Run
	for i := 1; i <= 20; i++ {
		r := operationReview(p, i)
		start := r.CreatedAt.Add(time.Duration(i) * time.Millisecond)
		finish := start.Add(250 * time.Microsecond).In(time.FixedZone("synthetic", 2*3600))
		r.StartedAt, r.FinishedAt = &start, &finish
		runs = append(runs, r)
	}
	slices.Reverse(runs[3:17])
	got, at := operationScorecards([]Project{p}, runs)
	if at == nil || at.Location() != time.UTC || !at.Equal(*runs[19].FinishedAt) {
		t.Fatal("timestamp must be the actual latest finish in UTC")
	}
	for _, check := range []struct {
		series      OperationTiming
		median, p95 float64
	}{
		{got.All.Queue, 10.5, 19},
		{got.All.Execution, .25, .25},
		{got.All.Completion, 10.75, 19.25},
	} {
		v := check.series
		if v.Samples != 20 || v.MedianMs == nil || v.P95Ms == nil || *v.MedianMs != check.median || *v.P95Ms != check.p95 {
			t.Fatalf("unexpected timing %s", operationJSON(t, v))
		}
	}
	r := runs[0]
	r.StartedAt = nil
	got, _ = operationScorecards([]Project{p}, []Run{r})
	if got.All.Completion.Samples != 1 || got.All.Execution.Samples != 0 || got.All.Queue.Samples != 0 {
		t.Fatal("missing dispatch cannot establish queue or worker time")
	}
	r = runs[0]
	start := r.CreatedAt.Add(-time.Millisecond)
	r.StartedAt = &start
	got, _ = operationScorecards([]Project{p}, []Run{r})
	if got.All.Completion.Samples != 1 || got.All.Execution.Samples != 0 || got.All.Queue.Samples != 0 {
		t.Fatal("dispatch before admission must be excluded from time samples")
	}
	r.StartedAt = &r.CreatedAt
	r.FinishedAt = &start
	got, _ = operationScorecards([]Project{p}, []Run{r})
	if got.All.Completion.Samples != 0 || got.All.Execution.Samples != 0 || got.All.Queue.Samples != 0 {
		t.Fatal("reversed timeline contributed durations")
	}
	r.StartedAt = nil
	for _, invalid := range []time.Time{{}, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)} {
		r.FinishedAt = &invalid
		got, at = operationScorecards([]Project{p}, []Run{r})
		if at != nil || got.All.Attempts != 1 || got.All.Completion != (OperationTiming{}) {
			t.Fatal("bad finish must preserve status only")
		}
	}
	tooLate := r.CreatedAt.AddDate(500, 0, 0)
	if got := operationInterval(nil, &r.CreatedAt, &tooLate); len(got) != 0 {
		t.Fatal("saturated duration was reported as measured")
	}
}

func TestOperationsTimingsCombineObservations(t *testing.T) {
	a := feedbackProject(8, 11, "First/One")
	b := feedbackProject(8, 12, "First/Two")
	runs := []Run{operationReview(a, 1), operationReview(b, 2), operationReview(b, 3)}
	for i, ms := range []int{99, 3, 1} {
		start := runs[i].CreatedAt.Add(time.Duration(ms) * time.Millisecond)
		finish := start.Add(time.Millisecond)
		runs[i].StartedAt, runs[i].FinishedAt = &start, &finish
	}
	got, _ := operationScorecards([]Project{a, b}, runs)
	if *got.Projects[a.ID].Queue.MedianMs != 99 || *got.Projects[b.ID].Queue.MedianMs != 2 ||
		*got.Organizations["First"].Queue.MedianMs != 3 || *got.All.Queue.MedianMs != 3 {
		t.Fatal("organization or overall timing lost the individual measurements")
	}
}

func TestOperationsProviderCoverage(t *testing.T) {
	p := feedbackProject(8, 11, "First/One")
	var runs []Run
	for i := range 13 {
		r := operationReview(p, i)
		r.InputTokens, r.OutputTokens = 12, 5
		r.Teams = []review.TeamEvidence{{InputTokens: 12, OutputTokens: 5, CostUSD: 100}}
		if i >= 3 {
			r.Models = []string{"heimdallm/test/one", "heimdallm/test/two"}
		}
		switch i {
		case 0:
			r.Panel = true
		case 1:
			r.Status = "partial"
		case 2:
			r.Status, r.InputTokens, r.OutputTokens = "failed", 0, 0
		case 3:
			r.CostUSD = .25
		case 4:
			r.Status, r.CostUSD = "partial", .125
		case 5:
			r.Status, r.InputTokens, r.OutputTokens = "failed", -2, 0
		case 6:
			r.CostUSD, r.OutputTokens = math.Inf(1), 0
		case 7:
			r.CostUSD, r.InputTokens = math.NaN(), 0
		case 8:
			r.CostUSD, r.InputTokens = math.MaxFloat64, -1
		case 9:
			r.CostUSD, r.OutputTokens = -1, -1
		case 10:
			r.Models = []string{"malformed"}
		case 11:
			r.Panel = true
		case 12:
			r.StartedAt, r.Status = nil, "canceled"
		}
		runs = append(runs, r)
	}
	got, _ := operationScorecards([]Project{p}, runs)
	body := operationJSON(t, got.All.Providers)
	want := `{"astra":{"started":3,"usageSamples":2,"inputTokens":24,"outputTokens":10,"costSamples":1,"costUsd":0},"heimdallm":{"started":7,"usageSamples":2,"inputTokens":24,"outputTokens":10,"costSamples":2,"costUsd":0.375}}`
	if body != want {
		t.Fatalf("unexpected provider coverage %s", body)
	}
	got, _ = operationScorecards([]Project{p}, runs[1:2])
	a := got.All.Providers.Astra
	if a.UsageSamples != 1 || a.CostSamples != 0 || a.CostUSD != nil {
		t.Fatalf("unconfirmed zero charge on partial result %+v", a)
	}
	got, _ = operationScorecards([]Project{p}, runs[2:3])
	a = got.All.Providers.Astra
	if a != (OperationUsage{Started: 1}) {
		t.Fatalf("failed job without usage counted as zero consumption %+v", a)
	}
}

func TestOperationsNoPayloadAndIndependentReaders(t *testing.T) {
	p := feedbackProject(8, 11, "First/One")
	r := operationReview(p, 1)
	r.Models = []string{"heimdallm/test/one"}
	r.InputTokens, r.OutputTokens, r.CostUSD = 20, 2, .125
	r.Findings = []review.Summary{{Title: "private-title", Path: "private-path", AnchorKey: "private-anchor"}}
	r.Message, r.Reason, r.BaseRef = "private-message", "private-trigger", "private-branch"
	projects := []Project{p}
	runs := []Run{r, operationReview(p, 2)}
	before := operationJSON(t, runs)
	want, at := operationScorecards(projects, runs)
	body := operationJSON(t, want.All)
	for _, marker := range []string{
		r.ID, r.Head, r.Base, r.BaseRef, r.Models[0], r.Message, r.Reason, p.ID, p.Repo, "First", "private-",
	} {
		if strings.Contains(body, marker) {
			t.Errorf("card includes catalog detail %q", marker)
		}
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			got, gotAt := operationScorecards(projects, runs)
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotAt, at) {
				t.Error("non-deterministic snapshot")
				return
			}
			*gotAt = time.Time{}
			*got.All.Providers.Heimdallm.CostUSD = 999
			*got.All.Execution.P95Ms = 999
			if !reflect.DeepEqual(got.Projects[p.ID], want.Projects[p.ID]) {
				t.Error("rollups share mutable fields")
			}
		})
	}
	wg.Wait()
	if before != operationJSON(t, runs) {
		t.Fatal("aggregation changed review history")
	}
}

func TestOperationsAuthenticatedEndpoint(t *testing.T) {
	f := newFeedbackFixture(t)
	const path = "/api/operations"
	get := func(tag string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, feedbackOrigin+path, nil)
		r.Header.Set("Origin", feedbackOrigin)
		r.Header.Set("If-None-Match", tag)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d, want %d on private operations endpoint", w.Code, want)
		}
		for _, marker := range []string{
			"Demo/Basket", "Sample/Basket", "Demo/Catalog", "basket.go", "labels.go", "Unexpected quantity",
			"private-marker", "current", "sibling", strings.Repeat("a", 40),
		} {
			if strings.Contains(w.Body.String(), marker) {
				t.Fatalf("operations payload contained %q", marker)
			}
		}
		return w
	}
	f.expect(t, path, "{}", http.StatusMethodNotAllowed)
	first := get("", f.cookie, http.StatusOK)
	var payload struct {
		Operations
		SampleAt *time.Time `json:"sampleAt"`
	}
	d := json.NewDecoder(first.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.SampleAt == nil || payload.All.Attempts != 4 || payload.All.Completed != 3 || payload.All.Partial != 1 ||
		payload.Organizations["Demo"].Attempts != 3 || payload.Organizations["Sample"].Attempts != 1 ||
		payload.Projects["8-81"].Attempts != 2 || payload.Projects["8-82"].Attempts != 1 ||
		payload.Projects["9-91"].Attempts != 1 || payload.All.Checks.Failure != 4 {
		t.Fatal("GET did not expose the expected scoped scorecards")
	}
	tag := first.Header().Get("ETag")
	if tag == "" || get(tag, nil, http.StatusUnauthorized).Header().Get("ETag") != "" {
		t.Fatal("expected a private validator on authenticated responses only")
	}

	f.service.mu.Lock()
	scan := operationReview(f.service.db.Projects[0], 5)
	scan.Number, scan.Message = 0, "private-marker"
	newer := payload.SampleAt.Add(time.Minute)
	scan.FinishedAt = &newer
	f.service.db.Runs = append([]Run{scan}, f.service.db.Runs...)
	f.service.mu.Unlock()
	same := get(tag, f.cookie, http.StatusNotModified)
	if same.Header().Get("ETag") != tag || same.Body.Len() != 0 {
		t.Fatal("excluded scan changed the snapshot")
	}
	f.service.mu.Lock()
	f.service.db.Runs[0].Number = 7
	f.service.mu.Unlock()
	changed := get(tag, f.cookie, http.StatusOK)
	if changed.Header().Get("ETag") == tag || json.Unmarshal(changed.Body.Bytes(), &payload) != nil ||
		payload.All.Attempts != 5 || payload.SampleAt == nil || !payload.SampleAt.Equal(newer) {
		t.Fatal("newly eligible review did not update the snapshot")
	}
}

func TestOperationsCatalogLimits(t *testing.T) {
	projects := make([]Project, maxProjects+1)
	for i := range projects {
		projects[i] = feedbackProject(int64(i+1), 1, fmt.Sprintf("Owner%d/Example", i))
	}
	runs := []Run{operationReview(projects[maxProjects], 1), operationReview(projects[0], 2)}
	got, _ := operationScorecards(projects, runs)
	if len(got.Projects) != maxProjects || len(got.Organizations) != maxProjects || got.All.Attempts != 1 ||
		got.Organizations["Owner0"].Attempts != 1 || got.Projects[projects[0].ID].Attempts != 1 {
		t.Fatal("scope counts must honor the registration bound")
	}
}

func BenchmarkOperationsSnapshot(b *testing.B) {
	projects := make([]Project, maxProjects)
	for i := range projects {
		projects[i] = feedbackProject(int64(i+1), 1, fmt.Sprintf("Owner%d/Example", i))
	}
	runs := make([]Run, maxHistory)
	for i := range runs {
		r := operationReview(projects[i%len(projects)], i)
		r.InputTokens, r.OutputTokens, r.CostUSD = 100, 25, .125
		r.Models = []string{"heimdallm/test/a", "heimdallm/test/b"}
		runs[i] = r
	}
	b.ReportAllocs()
	for b.Loop() {
		operationScorecards(projects, runs)
	}
}
