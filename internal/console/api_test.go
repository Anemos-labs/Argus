package console

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/modelcatalog"
)

func TestModelCatalogRequiresOptIn(t *testing.T) {
	f := newGitHubConsole(t)
	const path = "/api/models/heimdallm"
	calls := 0
	f.s.models = func(ctx context.Context) (modelcatalog.Snapshot, error) {
		calls++
		if calls > 1 {
			return modelcatalog.Snapshot{}, errors.New("internal provider details")
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		return modelcatalog.Snapshot{Status: "fresh", Models: []modelcatalog.Model{{ID: "heimdallm/example/first", Title: "First"}}}, nil
	}
	f.call(path, nil, 409)
	f.s.heimdallm = true
	f.s.cfg.Live = false
	f.call(path, nil, 409)
	f.s.cfg.Live = true
	f.call("/api/state", nil, 200)
	f.call(path+"?q=private", nil, 400)
	saved := f.cookie
	f.cookie = nil
	f.call(path, nil, 401)
	f.cookie = saved
	if calls != 0 {
		t.Fatal("unexpected public catalogue request")
	}
	var data modelcatalog.Snapshot
	if json.Unmarshal(f.call(path, nil, 200), &data) != nil || len(data.Models) != 1 || data.Models[0].ID != "heimdallm/example/first" {
		t.Fatal("catalogue response")
	}
	if body := f.call(path, nil, 503); bytes.Contains(body, []byte("internal provider")) || calls != 2 {
		t.Fatal("provider error leaked or extra request")
	}
}

func TestDashboardConditionalRequests(t *testing.T) {
	get := func(value any, accept, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1/api/state", nil)
		r.Header.Set("Accept-Encoding", accept)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		snapshot(w, r, value)
		return w
	}
	testData := map[string]string{"label": strings.Repeat("Item with accents à", 520)}
	want, _ := json.Marshal(testData)
	w := get(testData, "br, gzip", "")
	tag := w.Header().Get("ETag")
	if tag == "" || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatal("cache headers")
	}
	unpack, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(unpack)
	if err != nil || unpack.Close() != nil || !bytes.Equal(got, want) {
		t.Error("inconsistent compressed snapshot")
	}
	if fresh := get(testData, "identity", tag); fresh.Code != 304 || fresh.Body.Len() != 0 {
		t.Error("unchanged body sent to caller")
	}
	if plain := get(testData, "gzip;q=0", ""); !bytes.Equal(plain.Body.Bytes(), want) || plain.Header().Get("ETag") != tag {
		t.Error("ignored client encoding preference")
	}
	if changed := get("different", "gzip", tag); changed.Code != 200 || changed.Header().Get("ETag") == tag || changed.Header().Get("Content-Encoding") != "" {
		t.Error("copied stale or compressed tiny result")
	}
	if bad := get(make(chan int), "", ""); bad.Code != 500 || bad.Header().Get("ETag") != "" {
		t.Error("invalid view was cached")
	}
}

func TestChangedPolicyWithholdsInflightResults(t *testing.T) {
	p := Project{ID: "13-42", Installation: 13, RepositoryID: 42, Repo: "atlas/maps", Branch: "main", Policy: Policy{Enabled: true, Gate: "high", Depth: "standard", Team: 8, Budget: 4, TimeoutMinutes: 10}}
	s := Service{db: catalog{Projects: []Project{p}, Runs: []Run{{ID: "run", ProjectID: p.ID}}}}
	if !s.currentPolicy(p, "run") || s.currentPolicy(p, "other") {
		t.Fatal("did not bind job identity")
	}
	for _, edit := range []func(*Project){
		func(c *Project) { c.Enabled = false },
		func(c *Project) { c.Installation++ },
		func(c *Project) { c.Branch = "release" },
		func(c *Project) { c.Team++ },
		func(c *Project) { c.Gate = "all" },
		func(c *Project) { c.Depth = "deep" },
		func(c *Project) { c.Budget = 5 },
		func(c *Project) { c.TimeoutMinutes++ },
		func(c *Project) { c.Models = []string{"heimdallm/example/test"} },
	} {
		s.db.Projects[0] = p
		edit(&s.db.Projects[0])
		if s.currentPolicy(p, "run") {
			t.Fatal("in-flight result survived a policy change")
		}
	}
	s.db.Projects[0] = p
	s.db.Projects[0].MemoryDays = 14
	if !s.currentPolicy(p, "run") {
		t.Error("a default for future notes invalidated current evidence")
	}
	s.db.finish("run", "canceled", "stopped")
	if s.currentPolicy(p, "run") {
		t.Error("finished job can publish again")
	}
}
