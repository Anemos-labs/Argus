package console

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
	"github.com/anemos-labs/argus/internal/review"
)

const historyURL = "/api/evaluations/history"

func historyPreview(t testing.TB, o bench.Options) bench.Summary {
	t.Helper()
	s, err := bench.Preview(o)
	if err != nil {
		t.Fatal(err)
	}
	if s.Completed+s.Failed != 0 {
		t.Fatal("history tests must use only unstarted plans")
	}
	return s
}

func historyPayload(t testing.TB, s bench.Summary) []byte {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func historyRequest(method, path string, data []byte, cookie *http.Cookie) *http.Request {
	r := httptest.NewRequest(method, path, bytes.NewReader(data))
	r.Host = "127.0.0.1:18080"
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if method != "GET" {
		r.Header.Set("Origin", "http://"+r.Host)
		r.Header.Set("X-Argus", "1")
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	return r
}

func historyCheck(t *testing.T, h http.Handler, r *http.Request, want int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s got %d, want %d", r.Method, r.URL.Path, w.Code, want)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("evaluation data can be cached")
	}
	if bytes.Contains(w.Body.Bytes(), []byte("private-marker")) {
		t.Fatal("private data leaked")
	}
	return w
}

func historyHandler(t *testing.T, e *Evaluator) (http.Handler, *http.Cookie) {
	t.Helper()
	const credential = "synthetic-history-session-secret-sample"
	svc := &Service{eval: e}
	h, err := svc.Admin(credential)
	if err != nil {
		t.Fatal(err)
	}
	check := historyRequest("POST", "/api/login", []byte(`{"token":"`+credential+`"}`), nil)
	w := historyCheck(t, h, check, 200)
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatal("missing admin cookie")
	}
	return h, cs[0]
}

func historyGet(t *testing.T, h http.Handler, c *http.Cookie) historyList {
	t.Helper()
	w := historyCheck(t, h, historyRequest("GET", historyURL, nil, c), 200)
	if bytes.Contains(w.Body.Bytes(), []byte(`"breakdown"`)) || bytes.Contains(w.Body.Bytes(), []byte(`"comparisons"`)) {
		t.Fatal("history index contains full details")
	}
	var list historyList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || list.Items == nil || list.Limit != historyLimit || list.MaxBytes != historyMaxBytes {
		t.Fatal("invalid history response")
	}
	return list
}

func TestHistoryAdminImportAndRetrieve(t *testing.T) {
	e := evaluationFixture(t)
	offline := NewEvaluator(filepath.Dir(e.dir), "", review.Config{}, false)
	defer offline.Close()
	h, cookie := historyHandler(t, offline)
	s := historyPreview(t, e.defaults)
	data := historyPayload(t, s)
	id := historyID(data)
	for _, path := range []string{historyURL, historyURL + "/" + id} {
		historyCheck(t, h, historyRequest("GET", path, nil, nil), 401)
	}
	historyCheck(t, h, historyRequest("POST", historyURL, data, nil), 401)
	cross := historyRequest("POST", historyURL, data, cookie)
	cross.Header.Set("Origin", "http://127.0.0.1:18081")
	historyCheck(t, h, cross, 403)
	if list := historyGet(t, h, cookie); len(list.Items) != 0 || list.Skipped != 0 {
		t.Fatal("new state should have empty history")
	}

	for _, payload := range [][]byte{data, append(append([]byte("  "), data...), '\n')} {
		w := historyCheck(t, h, historyRequest("POST", historyURL, payload, cookie), 200)
		var out struct{ ID string }
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.ID != id {
			t.Fatal("identical data failed to deduplicate")
		}
	}
	list := historyGet(t, h, cookie)
	if len(list.Items) != 1 || list.Skipped != 0 {
		t.Fatal("unexpected history length")
	}
	row := list.Items[0]
	if row.Source != "import" || row.ID != id || row.SavedAt == nil || row.SavedAt.IsZero() || !row.Retained || len(row.Splits) != 1 || row.Splits[0] != "dev" ||
		row.GeneratedAt != s.GeneratedAt || row.PlanID != s.PlanID || row.Planned != s.Planned || !reflect.DeepEqual(row.Configs, s.Configs) {
		t.Fatal("missing aggregate or provenance")
	}
	w := historyCheck(t, h, historyRequest("GET", historyURL+"/"+id, nil, cookie), 200)
	report, err := bench.DecodeSummary(w.Body.Bytes())
	if err != nil || !reflect.DeepEqual(report, s) {
		t.Fatal("full summary did not survive retrieval")
	}
	conditional := historyRequest("GET", historyURL+"/"+id, nil, cookie)
	conditional.Header.Set("If-None-Match", w.Header().Get("ETag"))
	historyCheck(t, h, conditional, 304)
	if available, running, _, latest := offline.Status(); available || running || latest != nil {
		t.Fatal("imported history changed a live setting or current dashboard")
	}
	for _, missing := range []string{"results.json", strings.Repeat("g", 64), strings.ToUpper(id), strings.Repeat("0", 64), "bad%2Fpath"} {
		historyCheck(t, h, historyRequest("GET", historyURL+"/"+missing, nil, cookie), 404)
	}
	restarted := NewEvaluator(filepath.Dir(e.dir), "", review.Config{}, false)
	defer restarted.Close()
	h, cookie = historyHandler(t, restarted)
	historyCheck(t, h, historyRequest("GET", historyURL+"/"+id, nil, cookie), 200)
}

func TestHistoryRejectsUntrustedData(t *testing.T) {
	e := evaluationFixture(t)
	h, cookie := historyHandler(t, e)
	s := historyPreview(t, e.defaults)
	data := historyPayload(t, s)
	s.Failed = s.Planned + 1
	for _, bad := range [][]byte{
		nil, []byte("null"), []byte(`{"results":{"private-marker":true}}`),
		append(bytes.Clone(data), []byte("{}")...), historyPayload(t, s),
		bytes.Replace(data, []byte("{"), []byte(`{"trials":"private-marker",`), 1),
		bytes.Replace(data, []byte("{"), []byte(`{"completed":0,`), 1),
		bytes.Replace(data, []byte("correctness"), []byte("private-marker"), 1),
	} {
		historyCheck(t, h, historyRequest("POST", historyURL, bad, cookie), 400)
	}
	oversized := historyRequest("POST", historyURL, append(data, bytes.Repeat([]byte{' '}, historyMaxBytes)...), cookie)
	historyCheck(t, h, oversized, 413)
	oversized.ContentLength = -1
	historyCheck(t, h, oversized, 413)
	media := historyRequest("POST", historyURL, data, cookie)
	media.Header.Set("Content-Type", "text/plain")
	historyCheck(t, h, media, 415)
	compressed := historyRequest("POST", historyURL, data, cookie)
	compressed.Header.Set("Content-Encoding", "gzip")
	historyCheck(t, h, compressed, 415)
	if _, err := os.Stat(e.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a rejected import reached storage")
	}
}

func TestHistoryRetainsLegacyAndRotates(t *testing.T) {
	e := evaluationFixture(t)
	pilot := savePreview(t, e.dir, e.defaults)
	previous := historyPreview(t, e.defaults)
	previous.GeneratedAt = pilot.GeneratedAt.Add(-time.Minute)
	if err := os.WriteFile(filepath.Join(e.dir, "console-previous.json"), historyPayload(t, previous), 0o600); err != nil {
		t.Fatal(err)
	}
	o := e.defaults
	o.Configs = "A,D"
	current := savePreview(t, o.Out, o)
	if err := os.WriteFile(filepath.Join(o.Out, "report.md"), []byte("private-marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, c := historyHandler(t, e)
	list := historyGet(t, h, c)
	if len(list.Items) != 3 || list.Items[0].Source != "console" || list.Items[1].Source != "pilot" || list.Items[2].Source != "previous" {
		t.Fatal("wrong legacy order or sources")
	}
	// A manually supplied copy cannot override the live source label.
	historyCheck(t, h, historyRequest("POST", historyURL, historyPayload(t, current), c), 200)
	list = historyGet(t, h, c)
	if len(list.Items) != 3 || list.Items[0].Source != "console" || !list.Items[0].Retained {
		t.Fatal("duplicate current summary displayed as an independent measurement")
	}
	if err := e.prepare(t.Context(), &o, pilot.PlanID); err != nil {
		t.Fatal(err)
	}
	list = historyGet(t, h, c)
	if len(list.Items) != 3 || list.Items[0].Source != "previous" || list.Items[2].Source != "archive" ||
		!list.Items[0].Retained || !list.Items[2].Retained {
		t.Fatal("a legacy report was lost on rotation")
	}
	for _, s := range []bench.Summary{pilot, previous, current} {
		id := historyID(historyPayload(t, s))
		w := historyCheck(t, h, historyRequest("GET", historyURL+"/"+id, nil, c), 200)
		if !bytes.Equal(bytes.TrimSpace(w.Body.Bytes()), historyPayload(t, s)) {
			t.Fatal("replaced report changed")
		}
	}
	if b, err := os.ReadFile(filepath.Join(e.dir, "summary.json")); err != nil || !bytes.Equal(b, historyPayload(t, pilot)) {
		t.Fatal("UI rotation modified a CLI report")
	}
}

func TestHistoryBoundedPrivateSlots(t *testing.T) {
	e := evaluationFixture(t)
	s := historyPreview(t, e.defaults)
	ids := make([]string, 0, historyLimit+1)
	for i := 0; i <= historyLimit; i++ {
		// Backdated imports cannot force the newest observation to be evicted.
		s.GeneratedAt = s.GeneratedAt.Add(-time.Minute)
		id, err := e.retain(t.Context(), s, "import")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	list, _, err := e.history(t.Context(), "")
	if err != nil || len(list.Items) != historyLimit || list.Skipped != 0 {
		t.Fatal("history capacity violated")
	}
	for i, item := range list.Items {
		if item.ID != ids[i+1] || !item.Retained {
			t.Fatal("eviction used caller-controlled time or wrong order")
		}
	}
	dir := filepath.Join(e.dir, "history")
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal("missing private directory")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != historyLimit {
		t.Fatal("storage grew beyond the slot limit")
	}
	for _, f := range files {
		if info, err := f.Info(); err != nil || info.Mode() != 0o600 || info.Size() > historyRecordSize {
			t.Fatal("non-private or unbounded record")
		}
	}
}

func TestHistoryWritesFailBeforeRotation(t *testing.T) {
	e := evaluationFixture(t)
	s := savePreview(t, e.defaults.Out, e.defaults)
	dir := filepath.Join(e.dir, "history")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// An untrusted object cannot be followed as a pending file.
	marker := filepath.Join(t.TempDir(), "unchanged")
	if err := os.WriteFile(marker, []byte("private-marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(marker, filepath.Join(dir, ".pending")); err != nil {
		t.Skip("symlinks unavailable")
	}
	o := e.defaults
	if err := e.prepare(t.Context(), &o, "changed"); err == nil {
		t.Fatal("rotated after failed archival")
	}
	preserved, err := bench.ReadSummary(filepath.Join(o.Out, "summary.json"))
	if err != nil || !reflect.DeepEqual(preserved, s) {
		t.Fatal("failed archive lost the previous report")
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "private-marker" {
		t.Fatal("followed a link during archival")
	}
}

func TestHistoryRejectsTamperedSlots(t *testing.T) {
	e := evaluationFixture(t)
	s := historyPreview(t, e.defaults)
	id, err := e.retain(t.Context(), s, "archive")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.dir, "history")
	file := filepath.Join(dir, historyName(0))
	if list, _, err := e.history(t.Context(), ""); err != nil || len(list.Items) != 1 {
		t.Fatal("could not verify initial report")
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte(id), []byte(strings.Repeat("0", 64)), 1)
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, historyName(1)), []byte("private-marker"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, historyName(2)), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(dir, historyName(2)), historyRecordSize+1); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, historyName(3))); err != nil {
		t.Skip("symlinks unavailable")
	}
	h, c := historyHandler(t, e)
	if list := historyGet(t, h, c); len(list.Items) != 0 || list.Skipped != 4 {
		t.Fatal("unusable slots were accepted or hidden")
	}
	historyCheck(t, h, historyRequest("GET", historyURL+"/"+id, nil, c), 404)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	historyCheck(t, h, historyRequest("GET", historyURL, nil, c), 503)
	historyCheck(t, h, historyRequest("POST", historyURL, historyPayload(t, s), c), 503)
}

func TestHistoryConcurrentImports(t *testing.T) {
	e := evaluationFixture(t)
	s := historyPreview(t, e.defaults)
	id := historyID(historyPayload(t, s))
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			got, err := e.retain(t.Context(), s, "import")
			if err != nil || got != id {
				t.Error("concurrent import was lost")
			}
		})
	}
	group.Wait()
	list, _, err := e.history(t.Context(), "")
	if err != nil || len(list.Items) != 1 {
		t.Fatal("duplicate concurrent imports")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.retain(cancelled, s, "archive"); !errors.Is(err, context.Canceled) {
		t.Fatal("accepted canceled archival request")
	}
}

func TestHistoryDirectoryIsolation(t *testing.T) {
	e := evaluationFixture(t)
	dir := t.TempDir()
	if err := os.MkdirAll(e.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(e.dir, "history")); err != nil {
		t.Skip("symlinks unavailable")
	}
	h, c := historyHandler(t, e)
	historyCheck(t, h, historyRequest("GET", historyURL, nil, c), 503)
	historyCheck(t, h, historyRequest("POST", historyURL, historyPayload(t, historyPreview(t, e.defaults)), c), 503)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatal("history followed an external directory")
	}
}

func BenchmarkEvaluationHistory(b *testing.B) {
	e := evaluationFixture(b)
	s := historyPreview(b, e.defaults)
	for range historyLimit {
		s.GeneratedAt = s.GeneratedAt.Add(-time.Second)
		if _, err := e.retain(b.Context(), s, "import"); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		list, _, err := e.history(b.Context(), "")
		if err != nil || len(list.Items) != historyLimit {
			b.Fatal(fmt.Errorf("history unavailable: %w", err))
		}
	}
}

func TestHistoryRuntimeIdentity(t *testing.T) {
	e := evaluationFixture(t)
	h, c := historyHandler(t, e)
	o := e.defaults
	o.Binary, o.Configs = "sleipnir", "A,B,C,D,E"
	docker := historyPreview(t, o)
	o.FileOnly, o.Image = true, ""
	confined := historyPreview(t, o)
	if docker.Runtime != "" || confined.Runtime != "file-only" || docker.PlanID == confined.PlanID {
		t.Fatal("execution environments share a plan identity")
	}
	for _, s := range []bench.Summary{docker, confined} {
		report := historyPayload(t, s)
		historyCheck(t, h, historyRequest("POST", historyURL, report, c), 200)
		w := historyCheck(t, h, historyRequest("GET", historyURL+"/"+historyID(report), nil, c), 200)
		got, err := bench.DecodeSummary(w.Body.Bytes())
		if err != nil || got.Runtime != s.Runtime || len(got.Comparisons) != 10 {
			t.Fatal("full report lost its runtime or a configuration")
		}
	}
	items := historyGet(t, h, c).Items
	if len(items) != 2 {
		t.Fatal("distinct runtime summaries were merged")
	}
	want := map[string]string{docker.PlanID: "", confined.PlanID: "file-only"}
	for _, item := range items {
		if runtime, known := want[item.PlanID]; !known || item.Runtime != runtime {
			t.Fatal("history row lost its runtime")
		}
	}
}

func TestHistoryLegacyAndEightConfigurationReports(t *testing.T) {
	e := evaluationFixture(t)
	h, c := historyHandler(t, e)
	o := e.defaults
	o.Binary = "sleipnir"
	reports := map[string]bench.Summary{}
	for _, configs := range []string{"A,B,C", "A,B,C,D,E", "A,B,C,D,E,F,G,H"} {
		o.Configs = configs
		for _, runtime := range []string{"", bench.FileOnlyRuntime, bench.EvidenceOnlyRuntime} {
			o.FileOnly, o.Restricted = runtime != "", runtime == bench.EvidenceOnlyRuntime
			s := historyPreview(t, o)
			b := historyPayload(t, s)
			id := historyID(b)
			n := len(strings.Split(configs, ","))
			if len(s.Configs) != n || len(s.Comparisons) != n*(n-1)/2 || s.Runtime != runtime {
				t.Fatal("configuration or comparison count changed")
			}
			historyCheck(t, h, historyRequest("POST", historyURL, b, c), 200)
			reports[id] = s
		}
	}
	// Reopen offline to check both the durable index and the full reports,
	// including all 28 pairwise comparisons in each eight-arm selection.
	offline := NewEvaluator(filepath.Dir(e.dir), "", review.Config{}, false)
	defer offline.Close()
	h, c = historyHandler(t, offline)
	list := historyGet(t, h, c)
	if len(reports) != 9 || len(list.Items) != len(reports) || list.Skipped != 0 {
		t.Fatal("different configuration sets or runtimes were merged or lost")
	}
	for _, item := range list.Items {
		s, ok := reports[item.ID]
		if !ok || item.PlanID != s.PlanID || item.Runtime != s.Runtime || !reflect.DeepEqual(item.Configs, s.Configs) {
			t.Fatal("archived index metadata changed after restart")
		}
		w := historyCheck(t, h, historyRequest("GET", historyURL+"/"+item.ID, nil, c), 200)
		got, err := bench.DecodeSummary(w.Body.Bytes())
		if err != nil || !reflect.DeepEqual(got, s) {
			t.Fatal("archived panel report changed after restart")
		}
		delete(reports, item.ID)
	}
	bad := historyPreview(t, o)
	bad.Comparisons[27] = bad.Comparisons[0]
	historyCheck(t, h, historyRequest("POST", historyURL, historyPayload(t, bad), c), 400)
	bad = historyPreview(t, o)
	bad.Comparisons = bad.Comparisons[:27]
	historyCheck(t, h, historyRequest("POST", historyURL, historyPayload(t, bad), c), 400)
}
