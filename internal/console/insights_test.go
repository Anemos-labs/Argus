package console

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/memory"
)

func TestTraceProjectEndpoint(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(71, "Atlas/Library", 200)
	p := f.state().project(t, "71-701").Project
	endpoint := atlasAPI + "map/trace"
	q := map[string]any{"base": strings.Repeat("f", 40), "from": "fixture.go", "direction": "callers", "depth": 3}
	f.call(endpoint, q, 409)
	req := archivedMap(t, f, p)
	f.call(endpoint, q, 409)
	q["base"] = req.Base
	f.call("/api/projects/71-702/map/trace", q, 409)
	f.call("/api/projects/71-799/map/trace", q, 404)
	saved := f.cookie
	f.cookie = nil
	f.call(endpoint, q, 401)
	f.cookie = saved
	f.call(endpoint, nil, 405)
	for _, field := range []struct {
		k    string
		v    any
		want int
	}{
		{"from", "not-indexed.go", 404}, {"from", "", 400}, {"direction", "", 400}, {"direction", "both", 400},
		{"depth", 0, 400}, {"depth", 7, 400}, {"depth", "3", 400}, {"target", "missing.go", 404}, {"target", "../x", 400},
		{"base", "", 400}, {"base", strings.Repeat("0", 40), 409}, {"repo", p.Repo, 400}, {"cacheDir", "unused", 400},
	} {
		val, ok := q[field.k]
		q[field.k] = field.v
		f.call(endpoint, q, field.want)
		if ok {
			q[field.k] = val
		} else {
			delete(q, field.k)
		}
	}
	q["target"] = "fixture.go"
	for _, dir := range []string{"callers", "dependencies"} {
		q["direction"] = dir
		data := f.call(endpoint, q, 200)
		var r codemap.TraceResult
		if err := json.Unmarshal(data, &r); err != nil || r.Base != req.Base || r.Direction != dir || !r.Reached || r.Depth != 3 || r.TotalNodes < 1 || !slices.ContainsFunc(r.Nodes, func(n codemap.TraceNode) bool { return n.Path == "fixture.go" && n.Depth == 0 }) {
			t.Fatal("failed to trace exact endpoint", err)
		}
		if bytes.Contains(data, []byte(req.CacheDir)) || bytes.Contains(data, []byte("package fixture")) {
			t.Fatal("sent map storage or source to browser")
		}
	}
}

func TestMemoryStateObservedTimeAndScope(t *testing.T) {
	f := newFeedbackFixture(t)
	sc := feedbackProject(8, 81, "Demo/Basket").scope()
	for _, in := range []memory.Input{
		{Text: "Test project note", Paths: []string{"a.go"}},
		{Text: "Test shared policy", Org: true},
	} {
		if _, err := f.service.mem.Add(sc, in); err != nil {
			t.Fatal(err)
		}
	}
	first := f.send(t.Context(), "/api/state", "")
	if first.Code != 200 {
		t.Fatal("state", first.Code)
	}
	at, err := time.Parse(time.RFC3339Nano, first.Header().Get("X-Argus-Observed-At"))
	if err != nil || at.After(time.Now()) {
		t.Fatal("invalid time reference")
	}
	var state struct {
		Projects []struct {
			ID        string                 `json:"id"`
			Entries   []memory.Entry         `json:"memories"`
			Breakdown memory.HealthBreakdown `json:"memoryBreakdown"`
		}
	}
	if err = json.Unmarshal(first.Body.Bytes(), &state); err != nil || len(state.Projects) != 3 {
		t.Fatal("invalid project snapshots", err)
	}
	for i, row := range state.Projects {
		if row.Breakdown != memory.ExplainHealth(row.Entries, at) || len(row.Entries) != 2-i {
			t.Fatal("breakdown disagrees with visible scope", row.ID)
		}
	}
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("expected validator")
	}
	request := httptest.NewRequest(http.MethodGet, feedbackOrigin+"/api/state", nil)
	request.Header.Set("Origin", feedbackOrigin)
	request.Header.Set("X-Argus", "1")
	request.Header.Set("If-None-Match", tag)
	request.AddCookie(f.cookie)
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, request)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("observation time invalidated an otherwise unchanged snapshot", w.Code)
	}
}

func TestFindingComparisonOnlySendsIndexes(t *testing.T) {
	f := newFeedbackFixture(t)
	const key = "dfac08223520d5de01351f217ac4be20"
	adjust := func() {
		f.service.mu.Lock()
		defer f.service.mu.Unlock()
		for i := 0; i < 2; i++ {
			r := &f.service.db.Runs[i]
			r.SummaryComplete = true
			r.Base, r.BaseRef = strings.Repeat("2", 40), "main"
			r.Status, r.Depth = "completed", "standard"
			r.Findings = r.Findings[:1]
			r.Findings[0].AnchorKey = key
			r.Findings[0].Category = "correctness"
			r.Findings[0].Line = 4 + i
			r.Findings[0].Severity = "medium"
			if i == 1 {
				r.Head = strings.Repeat("b", 40)
				end := f.service.db.Runs[0].CreatedAt.Add(-time.Minute)
				r.CreatedAt = end.Add(-time.Minute)
				r.FinishedAt = &end
			}
		}
	}
	adjust()
	route := "/api/runs/current/comparison"
	for _, path := range []string{"/api/state", route, "/api/state", route} {
		w := f.send(t.Context(), path, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), key) || strings.Contains(w.Body.String(), "anchorKey") {
			t.Fatal("comparison key in response or failed request", path, w.Code)
		}
		if path == route {
			var delta FindingDelta
			if err := json.Unmarshal(w.Body.Bytes(), &delta); err != nil || delta.State != "available" || delta.PriorRunID != "older" || len(delta.Current) != 1 || delta.Current[0].State != "possible_move" {
				t.Fatal("expected a recheck for the moved anchor", err, delta)
			}
			if strings.Contains(w.Body.String(), "basket.go") || strings.Contains(w.Body.String(), "Unexpected quantity") {
				t.Fatal("detail copied into index response")
			}
		}
	}
	f.service.mu.Lock()
	first := f.service.db.Runs[0].Findings[0].AnchorKey
	f.service.mu.Unlock()
	if first != key {
		t.Fatal("redaction mutated the private catalog")
	}
	f.expect(t, "/api/runs/not-a-run/comparison", "", 404)
	f.expect(t, route, "{}", 405)
	f.cookie = nil
	f.expect(t, route, "", 401)
}
