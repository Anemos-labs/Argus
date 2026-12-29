// Package recoveryproof exercises cold recovery with generated, private
// fixtures. All HTTP requests go directly to in-memory handlers.
package recoveryproof_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/console"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

const (
	receiptPath = "webhooks/receipts.json"
	excluded    = "synthetic-exclusion-marker"
	noteText    = "Synthetic ledger note."
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	path := filepath.Join(dir, name)
	check(t, os.MkdirAll(filepath.Dir(path), 0o700))
	check(t, os.WriteFile(path, data, 0o600))
}

func read(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	check(t, err)
	return data
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	check(t, err)
	return data
}

// Registration needs live GitHub metadata. Seed the documented v1 storage
// shape with exported project and run types. The service handles later writes.
type catalog struct {
	Version  int               `json:"version"`
	Projects []console.Project `json:"projects"`
	Runs     []console.Run     `json:"runs"`
}

type view struct {
	System struct {
		Offline, GitHub bool
		Active, Waiting int
	}
	Projects []struct {
		console.Project
		Memories        []memory.Entry
		FeedbackSummary console.FeedbackSummary
	}
	Runs []console.Run
}

type session struct {
	t       *testing.T
	handler http.Handler
	cookie  *http.Cookie
}

func (s *session) call(path string, value any, want int) *httptest.ResponseRecorder {
	s.t.Helper()
	method := http.MethodGet
	var data []byte
	if value != nil {
		method = http.MethodPost
		data = encode(s.t, value)
	}
	req := httptest.NewRequest(method, "http://localhost"+path, bytes.NewReader(data))
	if value != nil {
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("X-Argus", "1")
		req.Header.Set("Content-Type", "application/json")
	}
	if s.cookie != nil {
		req.AddCookie(s.cookie)
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	if rec.Code != want {
		s.t.Fatalf("%s %s returned %d, want %d", method, path, rec.Code, want)
	}
	return rec
}

func (s *session) state() view {
	s.t.Helper()
	var v view
	check(s.t, json.Unmarshal(s.call("/api/state", nil, http.StatusOK).Body.Bytes(), &v))
	return v
}

func open(t *testing.T, state string) (*console.Service, error) {
	t.Helper()
	return console.Open(t.Context(), console.Config{
		State: state, Workers: 1, Live: false, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Review: review.Config{Work: filepath.Join(filepath.Dir(state), "work")},
	})
}

func withConsole(t *testing.T, state string, fn func(*session)) {
	t.Helper()
	service, err := open(t, state)
	check(t, err)
	defer service.Close()
	token := rand.Text() + rand.Text()
	handler, err := service.Admin(token)
	check(t, err)
	s := &session{t: t, handler: handler}
	s.call("/api/state", nil, http.StatusUnauthorized)
	reply := s.call("/api/login", map[string]string{"token": token}, http.StatusOK)
	cookies := reply.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("synthetic console sign-in failed")
	}
	s.cookie = cookies[0]
	fn(s)
}

func seed(t *testing.T, state string) view {
	t.Helper()
	policy := console.Policy{Enabled: true, Gate: "high", Depth: "standard", Team: 8, Budget: 1, TimeoutMinutes: 5, MemoryDays: 14}
	projects := []console.Project{
		{ID: "11-101", Installation: 11, RepositoryID: 101, Repo: "east/ledger", Branch: "main", Private: true, Policy: policy},
		{ID: "11-102", Installation: 11, RepositoryID: 102, Repo: "east/invoice", Branch: "main", Private: true, Policy: policy},
		{ID: "12-103", Installation: 12, RepositoryID: 103, Repo: "west/ledger", Branch: "main", Private: true, Policy: policy},
	}
	now := time.Now().UTC()
	run := console.Run{
		ID: "finished", ProjectID: projects[0].ID, Repo: projects[0].Repo, Number: 1, Depth: "standard",
		CreatedAt: now.Add(-time.Minute), FinishedAt: &now,
		Outcome: review.Outcome{Status: "completed", Head: strings.Repeat("a", 40),
			Findings: []review.Summary{{Title: "Round once", Path: "money.go", Line: 2, Confirms: 2}}},
	}
	write(t, state, "catalog.json", encode(t, catalog{Version: 1, Projects: projects, Runs: []console.Run{run}}))
	var initial view
	withConsole(t, state, func(s *session) {
		const p = "/api/projects/11-101/"
		policy.Enabled = false
		s.call(p+"settings", struct {
			console.Policy
			Revision string `json:"policyRevision"`
		}{policy, s.state().Projects[0].PolicyRevision}, http.StatusOK)
		s.call(p+"runs/finished/feedback", map[string]any{"head": run.Head, "index": 0, "outcome": "helpful"}, http.StatusOK)
		s.call(p+"memory", memory.Input{Text: excluded, Paths: []string{"retired.go"}}, http.StatusOK)
		discard := s.state()
		if len(discard.Projects) != 3 || len(discard.Projects[0].Memories) != 1 {
			t.Fatal("missing revocation fixture")
		}
		s.call(p+"memory/"+discard.Projects[0].Memories[0].ID+"/revoke", struct{}{}, http.StatusOK)
		s.call(p+"memory", memory.Input{Text: noteText, Paths: []string{"money.go"}}, http.StatusOK)
		s.call(p+"memory", memory.Input{Text: "Synthetic shared policy.", Org: true}, http.StatusOK)
		initial = s.state()
		if len(initial.Projects) != 3 || len(initial.Projects[0].Memories) != 2 {
			t.Fatal("incomplete memory seed")
		}
		id := initial.Projects[0].Memories[0].ID
		s.call(p+"memory/"+id+"/reconfirm", struct{}{}, http.StatusOK)
		initial = s.state()
	})
	// Only markers are written under excluded paths. Even the dummy App
	// placeholder would prevent a restart if the entire state were copied.
	for _, path := range []string{"credentials/github-app.json", "bench/console/results.json", ".catalog-pending",
		"memory/.pending", "webhooks/.webhook-receipts-pending.tmp", "unrelated.json"} {
		write(t, state, path, []byte(excluded))
	}
	for _, path := range []string{"admin.token", "auth/chatgpt.json", "heimdallm.key", "work/fixture", "run/fixture", "egress/fixture", ".guarded-upgrade"} {
		write(t, filepath.Dir(state), path, []byte(excluded))
	}
	return initial
}

// A synthetic push exercises the actual authenticated receipt store. The
// callback records admission only. It never starts a review or an indexer.
type delivery struct {
	key       []byte
	body      []byte
	signature string
	calls     int
}

func newDelivery(t *testing.T) *delivery {
	t.Helper()
	d := &delivery{key: []byte(rand.Text() + rand.Text())}
	d.body = encode(t, map[string]any{
		"installation": map[string]int{"id": 11},
		"repository":   map[string]any{"id": 102, "full_name": "east/invoice", "default_branch": "main", "private": true},
		"ref":          "refs/heads/main", "after": strings.Repeat("b", 40), "fixture": excluded,
	})
	mac := hmac.New(sha256.New, d.key)
	_, _ = mac.Write(d.body)
	d.signature = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return d
}

func (d *delivery) send(t *testing.T, state string, want int) {
	t.Helper()
	store, err := webhook.OpenReplayStore(filepath.Join(state, receiptPath), webhook.DefaultReplayWindow)
	check(t, err)
	h := webhook.Handler{Secret: d.key, Replay: store, Push: func(job webhook.Job) bool {
		if job.Installation != 11 || job.RepositoryID != 102 {
			t.Fatal("wrong synthetic delivery identity")
		}
		d.calls++
		return true
	}}
	req := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(d.body))
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-GitHub-Delivery", excluded+rand.Text())
	req.Header.Set("X-Hub-Signature-256", d.signature)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("synthetic delivery status %d, want %d", rec.Code, want)
	}
}
