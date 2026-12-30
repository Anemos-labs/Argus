package console

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/appconfig"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

// localGitHub only serves an ephemeral App and its synthetic installations.
// The two organizations both own a "Beacon" repository. Installation tokens
// are requested by short name, which must never select another owner's data.
type localGitHub struct {
	mu              sync.Mutex
	public          *rsa.PublicKey
	repos           []github.Repository
	grants          map[string]localGrant
	partial         bool
	beforeList      func()
	listLimit       bool
	editPR          func(*github.PullRequest)
	report          func(http.ResponseWriter, *http.Request)
	discussionGraph func(http.ResponseWriter, *http.Request)
}

type localGrant struct {
	github.Repository
	inbox   bool
	publish bool
}

func (g *localGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		w.WriteHeader(401)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/app") {
		header, rest, ok := strings.Cut(token, ".")
		claims, sig, signed := strings.Cut(rest, ".")
		b, err := base64.RawURLEncoding.DecodeString(sig)
		sum := sha256.Sum256([]byte(header + "." + claims))
		if !ok || !signed || err != nil || rsa.VerifyPKCS1v15(g.public, crypto.SHA256, sum[:], b) != nil {
			w.WriteHeader(401)
			return
		}
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.Method == "GET" && r.URL.Path == "/app":
		reply(github.AppInfo{ID: 37, Slug: "argus-test", Name: "Argus Test",
			Permissions: map[string]string{"contents": "read", "pull_requests": "write", "checks": "write", "issues": "write"},
			Events:      []string{"pull_request", "issue_comment", "push"}})
		return
	case r.Method == "GET" && r.URL.Path == "/app/installations":
		fmt.Fprint(w, `[{"id":71,"account":{"login":"Atlas"}},{"id":72,"account":{"login":"Hera"}}]`)
		return
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/access_tokens"):
		var inst int64
		var request struct {
			Repositories []string
			Permissions  map[string]string
		}
		_, err := fmt.Sscanf(r.URL.Path, "/app/installations/%d/access_tokens", &inst)
		if err != nil || inst != 71 && inst != 72 || json.NewDecoder(r.Body).Decode(&request) != nil ||
			request.Permissions["metadata"] != "read" || len(request.Repositories) > 1 {
			w.WriteHeader(403)
			return
		}
		grant := localGrant{Repository: github.Repository{Installation: inst}}
		if len(request.Repositories) == 1 {
			for _, repo := range g.repos {
				_, short, _ := strings.Cut(repo.FullName, "/")
				if repo.Installation == inst && strings.EqualFold(request.Repositories[0], short) {
					grant.Repository = repo
				}
			}
			grant.inbox = maps.Equal(request.Permissions, map[string]string{"metadata": "read", "pull_requests": "read"})
			fetch := maps.Equal(request.Permissions, map[string]string{"metadata": "read", "contents": "read"})
			grant.publish = g.report != nil && maps.Equal(request.Permissions, map[string]string{"metadata": "read", "pull_requests": "write"})
			if grant.ID == 0 || !grant.inbox && !fetch && !grant.publish {
				w.WriteHeader(403)
				return
			}
		} else if len(request.Permissions) != 1 {
			w.WriteHeader(403)
			return
		}
		value := rand.Text()
		g.grants[value] = grant
		result := map[string]any{"token": value, "expires_at": time.Now().Add(time.Hour), "permissions": request.Permissions}
		if grant.ID != 0 {
			result["repositories"] = []github.Repository{grant.Repository}
		}
		reply(result)
		return
	}
	grant, ok := g.grants[token]
	if ok && grant.inbox && g.discussionGraph != nil && r.URL.Path == "/graphql" && r.Method == "POST" {
		g.discussionGraph(w, r)
		return
	}
	if ok && grant.publish && g.report != nil && (strings.HasPrefix(r.URL.Path, "/repos/"+grant.FullName+"/issues/") || strings.HasPrefix(r.URL.Path, "/repos/"+grant.FullName+"/pulls/")) {
		g.report(w, r)
		return
	}
	if !ok || r.Method != "GET" {
		w.WriteHeader(403)
		return
	}
	allowed := []github.Repository{}
	for _, repo := range g.repos {
		if grant.Installation != repo.Installation {
			continue
		}
		if grant.ID == repo.ID && strings.EqualFold(r.URL.Path, "/repos/"+repo.FullName) {
			reply(repo)
			return
		}
		if grant.inbox && grant.ID == repo.ID && strings.EqualFold(r.URL.Path, "/repos/"+repo.FullName+"/pulls") {
			if g.listLimit {
				w.Header().Set("Retry-After", "73")
				http.Error(w, "private-fixture-rate-limit", http.StatusForbidden)
				return
			}
			if g.beforeList != nil {
				g.beforeList()
			}
			reply([]any{map[string]any{
				"number": repo.ID, "state": "open", "draft": true, "title": "Fixture inbox " + repo.FullName,
				"updated_at": "2026-01-02T12:34:56Z", "body": "private-fixture-body",
				"user": map[string]any{"login": "private-fixture-author"},
				"head": map[string]any{"sha": strings.Repeat("a", 40)},
				"base": map[string]any{"sha": strings.Repeat("b", 40), "ref": repo.DefaultBranch, "repo": repo},
			}})
			return
		}
		if number, ok := strings.CutPrefix(r.URL.Path, "/repos/"+repo.FullName+"/pulls/"); grant.inbox && grant.ID == repo.ID && ok {
			n, err := strconv.Atoi(number)
			if err != nil || n <= 0 {
				w.WriteHeader(404)
				return
			}
			pr := github.PullRequest{Number: n, State: "open", Title: "private-fixture-title",
				Body: "private-fixture-body", URL: "private-fixture-url", AuthorAssociation: "MEMBER",
				User: github.User{ID: 55, Login: "private-fixture-author", Type: "User"}}
			pr.Base.Ref, pr.Base.SHA = repo.DefaultBranch, strings.Repeat("c", 40)
			pr.Head.Ref, pr.Head.SHA = "private-fixture-branch", strings.Repeat("d", 40)
			pr.Base.Repo.ID, pr.Base.Repo.FullName, pr.Base.Repo.Private = repo.ID, repo.FullName, repo.Private
			pr.Head.Repo = pr.Base.Repo
			if g.editPR != nil {
				g.editPR(&pr)
			}
			reply(pr)
			return
		}
		allowed = append(allowed, repo)
	}
	if grant.ID == 0 && r.URL.Path == "/installation/repositories" {
		n := len(allowed)
		if g.partial && grant.Installation == 72 {
			n++
		}
		reply(map[string]any{"repositories": allowed, "total_count": n})
		return
	}
	w.WriteHeader(404)
}

type consoleExecution struct {
	ctx    context.Context
	job    webhook.Job
	cfg    review.Config
	result chan review.Outcome
}

type githubConsole struct {
	t      *testing.T
	remote *localGitHub
	cfg    Config
	s      *Service
	api    http.Handler
	cookie *http.Cookie
	secret string
	jobs   chan consoleExecution
}

func newGitHubConsole(t *testing.T) *githubConsole {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &localGitHub{public: &key.PublicKey, grants: make(map[string]localGrant), repos: []github.Repository{
		{Installation: 71, ID: 701, FullName: "Atlas/Beacon", DefaultBranch: "main", Private: true},
		{Installation: 71, ID: 702, FullName: "Atlas/Library", DefaultBranch: "trunk"},
		{Installation: 71, ID: 703, FullName: "Atlas/Archive", DefaultBranch: "main", Archived: true},
		{Installation: 71, ID: 704, FullName: "Atlas/Disabled", DefaultBranch: "main", Disabled: true},
		{Installation: 72, ID: 801, FullName: "Hera/Beacon", DefaultBranch: "main", Private: true},
	}}
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	f := &githubConsole{
		t: t, remote: g, jobs: make(chan consoleExecution, 8), secret: rand.Text() + rand.Text(),
		cfg: Config{
			State: filepath.Join(dir, "state"), API: server.URL, Live: true, Workers: 1,
			Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			Review: review.Config{
				Work: filepath.Join(dir, "work"), Sleipnir: filepath.Join(dir, "absent"), Bot: "argus",
				Depth: "standard", Team: 8, Budget: 4, Timeout: 90 * time.Minute,
			},
		},
	}
	f.open()
	t.Cleanup(func() { f.s.Close() })
	pk := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	f.call("/api/setup", map[string]any{"appId": 37, "privateKey": string(pk), "webhookSecret": f.secret}, 200)
	return f
}

func (f *githubConsole) open() {
	f.t.Helper()
	s, err := Open(f.t.Context(), f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	// Only this function stands in for the worker. The login, credential
	// storage, GitHub client, webhook, queue and catalog are all real.
	s.execute = func(ctx context.Context, r *review.Runner, job webhook.Job) review.Outcome {
		event := consoleExecution{ctx, job, r.Cfg, make(chan review.Outcome, 1)}
		r.Progress(review.Outcome{Status: "running", Message: "Fixture worker ready.", Head: job.Head})
		select {
		case f.jobs <- event:
		case <-ctx.Done():
			return review.Outcome{Status: "canceled"}
		}
		select {
		case out := <-event.result:
			return out
		case <-ctx.Done():
			// A late worker completion must not erase a cancellation.
			return review.Outcome{Status: "completed"}
		}
	}
	s.engine = true
	f.s, f.cookie = s, nil
	token := rand.Text() + rand.Text()
	f.api, err = s.Admin(token)
	if err != nil {
		f.t.Fatal(err)
	}
	f.call("/api/login", map[string]string{"token": token}, 200)
}

func (f *githubConsole) call(path string, payload any, want int) []byte {
	f.t.Helper()
	// Tests expressing a new edit read the active revision just like the UI.
	// Pass a settingsRequest directly to test an old or missing revision.
	if cfg, ok := payload.(Policy); ok && strings.HasSuffix(path, "/settings") {
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/projects/"), "/settings")
		payload = settingsRequest{Policy: cfg, PolicyRevision: f.state().project(f.t, id).PolicyRevision}
	}
	verb := "GET"
	var data []byte
	if payload != nil {
		verb = "POST"
		var err error
		data, err = json.Marshal(payload)
		if err != nil {
			f.t.Fatal(err)
		}
	}
	const origin = "http://localhost:3700"
	req := httptest.NewRequest(verb, origin+path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	req.Header.Set("X-Argus", "1")
	if f.cookie != nil {
		req.AddCookie(f.cookie)
	}
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, req)
	if w.Code != want {
		f.t.Fatalf("%s %s returned %d, want %d", verb, path, w.Code, want)
	}
	if path == "/api/login" {
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			f.t.Fatal("expected a session cookie")
		}
		f.cookie = cookies[0]
	}
	if bytes.Contains(w.Body.Bytes(), []byte(f.secret)) || bytes.Contains(w.Body.Bytes(), []byte("PRIVATE KEY")) {
		f.t.Fatal("admin response contains credential data")
	}
	return w.Body.Bytes()
}

type ghProjectView struct {
	Project
	Memories []memory.Entry `json:"memories"`
}

type ghConsoleView struct {
	System struct {
		Active, Waiting int
		GitHub, Webhook bool
	}
	Projects []ghProjectView
	Runs     []Run
}

func (f *githubConsole) read(path string, payload any) ghConsoleView {
	f.t.Helper()
	var result ghConsoleView
	if err := json.Unmarshal(f.call(path, payload, 200), &result); err != nil {
		f.t.Fatal(err)
	}
	return result
}

func (f *githubConsole) state() ghConsoleView { return f.read("/api/state", nil) }

func (v ghConsoleView) project(t *testing.T, id string) ghProjectView {
	t.Helper()
	for _, p := range v.Projects {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("project %s missing", id)
	return ghProjectView{}
}

func (f *githubConsole) register(install int, repo string, want int) {
	f.t.Helper()
	f.call("/api/projects", map[string]any{"installation": install, "repo": repo}, want)
}

func (f *githubConsole) preview(path string, number int) revisionPreview {
	f.t.Helper()
	raw := f.call(path+"preview", map[string]int{"number": number}, 200)
	var out revisionPreview
	if err := json.Unmarshal(raw, &out); err != nil || out.Number != number || bytes.Contains(raw, []byte("private-fixture-")) {
		f.t.Fatal("invalid preview or exposed private GitHub metadata")
	}
	return out
}

func (f *githubConsole) manual(path string, number int) {
	f.t.Helper()
	v := f.preview(path, number)
	if !v.Allowed || v.Permit == "" {
		f.t.Fatal("missing approval for manual review")
	}
	f.call(path+"run", map[string]any{"number": number, "permit": v.Permit}, 200)
}

func (f *githubConsole) next() consoleExecution {
	f.t.Helper()
	select {
	case job := <-f.jobs:
		return job
	case <-time.After(5 * time.Second):
		f.t.Fatal("timed out waiting for the queued job")
		return consoleExecution{}
	}
}

func (f *githubConsole) idle() ghConsoleView {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		// Building the entire dashboard takes the service lock also needed
		// by the worker. Poll the queue alone, then verify the API once.
		waiting, active := f.s.q.Snapshot()
		if len(waiting) == 0 && len(active) == 0 {
			view := f.state()
			if view.System.Waiting != 0 || view.System.Active != 0 {
				f.t.Fatalf("idle queue reported %d waiting, %d active", view.System.Waiting, view.System.Active)
			}
			return view
		}
		if !time.Now().Before(deadline) {
			f.t.Fatalf("worker did not become idle (%d waiting, %d active)", len(waiting), len(active))
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *githubConsole) deliver(event string, payload map[string]any, want int) {
	f.t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	if got := signedConsoleDelivery(f.s.Webhook(), f.secret, event, data); got != want {
		f.t.Fatalf("webhook %s returned %d, want %d", event, got, want)
	}
}

func signedConsoleDelivery(h http.Handler, key, event string, data []byte) int {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(data)
	req := httptest.NewRequest("POST", "/webhook", bytes.NewReader(data))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", rand.Text())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code
}

func consoleDelivery(action string, pr int, head string) map[string]any {
	repo := map[string]any{"id": 701, "full_name": "atlas/beacon", "default_branch": "main", "private": true}
	payload := map[string]any{
		"action": action, "installation": map[string]int{"id": 71},
		"repository": repo,
	}
	switch action {
	case "push":
		delete(payload, "action")
		payload["ref"], payload["after"] = "refs/heads/main", head
	case "created":
		payload["issue"] = map[string]any{"number": pr, "pull_request": struct{}{}}
		payload["comment"] = map[string]any{"id": 31, "body": "@argus review", "author_association": "MEMBER", "user": map[string]string{"type": "User"}}
	default:
		payload["number"] = pr
		payload["pull_request"] = map[string]any{"number": pr, "author_association": "MEMBER",
			"user": map[string]any{"id": 55, "login": "member", "type": "User"},
			"head": map[string]any{"sha": head, "repo": repo}, "base": map[string]any{"repo": repo}}
	}
	return payload
}

const atlasAPI = "/api/projects/71-701/"

func TestConsoleGitHubInboxCooldown(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.remote.mu.Lock()
	f.remote.listLimit = true
	f.remote.mu.Unlock()
	req := httptest.NewRequestWithContext(t.Context(), "GET", "http://localhost:3700"+atlasAPI+"pulls", nil)
	req.AddCookie(f.cookie)
	req.Header.Set("X-Argus", "1")
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "73" ||
		w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private-fixture") {
		t.Fatal("expected only a cooldown and a safe status message")
	}
	w = httptest.NewRecorder()
	inboxUnavailable(w, fmt.Errorf("grant: %w", &github.Error{Status: 429, RetryAfter: time.Second + 1}), "unavailable")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" {
		t.Fatal("a wrapped cooldown must round up to whole seconds")
	}
}

func TestConsoleGitHubInbox(t *testing.T) {
	f := newGitHubConsole(t)
	const pulls = atlasAPI + "pulls"
	f.call(pulls, nil, 404)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	session := f.cookie
	f.cookie = nil
	f.call(pulls, nil, 401)
	f.cookie = session
	w := httptest.NewRecorder()
	f.s.Webhook().ServeHTTP(w, httptest.NewRequest("GET", pulls, nil))
	if w.Code != http.StatusNotFound {
		t.Fatal("inbox exposed on webhook listener")
	}

	catalogPath := filepath.Join(f.cfg.State, "catalog.json")
	before, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		repo string
		n    int
	}{
		{pulls, "Atlas/Beacon", 701},
		{"/api/projects/72-801/pulls", "Hera/Beacon", 801},
		{pulls, "Atlas/Beacon", 701},
	} {
		raw := f.call(tc.path, nil, 200)
		var list github.Inbox
		if err := json.Unmarshal(raw, &list); err != nil || list.Partial || len(list.Pulls) != 1 ||
			list.Pulls[0].Number != tc.n || list.Pulls[0].Title != "Fixture inbox "+tc.repo ||
			!list.Pulls[0].Draft || list.Pulls[0].BaseRef != "main" || bytes.Contains(raw, []byte("private-fixture-")) {
			t.Fatal("wrong inbox scope or unexpected metadata")
		}
	}
	after, err := os.ReadFile(catalogPath)
	if err != nil || !bytes.Equal(before, after) || len(f.state().Runs) != 0 {
		t.Fatal("reading the inbox changed project state or started a review")
	}
	f.remote.mu.Lock()
	grants := 0
	for _, grant := range f.remote.grants {
		if grant.inbox {
			grants++
		}
	}
	f.remote.mu.Unlock()
	if grants != 2 {
		t.Error("expected one scoped inbox grant per project")
	}

	// The fresh approval must carry the newly resolved head and base, even
	// when the inbox selection was made against an earlier revision.
	f.call(atlasAPI+"run", map[string]any{"number": 701, "head": strings.Repeat("a", 40)}, 400)
	f.call(atlasAPI+"run", map[string]int{"number": 701}, 400)
	f.manual(atlasAPI, 701)
	work := f.next()
	if work.job.Number != 701 || work.job.RepositoryID != 701 || work.job.Installation != 71 ||
		work.job.Repo != "Atlas/Beacon" || work.job.Head != strings.Repeat("d", 40) || work.job.Reason != "manual" ||
		work.job.Approval == nil || work.job.Approval.Head != work.job.Head || work.job.Approval.Base != strings.Repeat("c", 40) {
		t.Fatal("manual review trusted browser metadata or crossed projects")
	}
	work.result <- review.Outcome{Status: "completed"}
	f.idle()

	// GitHub access can change while the token is still fresh. A missing
	// repository must produce an error and never a cached inbox response.
	f.remote.mu.Lock()
	f.remote.repos = f.remote.repos[1:]
	f.remote.mu.Unlock()
	if raw := f.call(pulls, nil, 502); bytes.Contains(raw, []byte("Fixture inbox")) {
		t.Error("lost access returned a previous inbox")
	}
	f.call("/api/projects/72-801/pulls", nil, 200)
}

func TestConsoleGitHubInboxChangedDuringRefresh(t *testing.T) {
	t.Run("disabled", func(t *testing.T) { changedDuringList(t, true) })
	t.Run("automatic enabled", func(t *testing.T) { changedDuringList(t, false) })
}

func changedDuringList(t *testing.T, disable bool) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	cfg := f.state().project(t, "71-701").Policy
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	f.remote.mu.Lock()
	f.remote.beforeList = sync.OnceFunc(func() {
		close(entered)
		<-release
	})
	f.remote.mu.Unlock()

	const path = atlasAPI + "pulls"
	req := httptest.NewRequestWithContext(t.Context(), "GET", "http://localhost:3700"+path, nil)
	req.AddCookie(f.cookie)
	req.Header.Set("X-Argus", "1")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		f.api.ServeHTTP(w, req)
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("inbox lookup did not start")
	}
	if disable {
		cfg.Enabled = false
	} else {
		cfg.Automatic = true
	}
	f.call(atlasAPI+"settings", cfg, 200)
	unblock()
	<-done
	if w.Code != 409 || bytes.Contains(w.Body.Bytes(), []byte("Fixture inbox")) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("a late inbox response escaped after a policy change")
	}
	if disable {
		f.call(path, nil, 409)
	} else if !bytes.Contains(f.call(path, nil, 200), []byte(`"reviewStart":"preview"`)) {
		t.Fatal("new list missing the updated policy")
	}
}

func TestConsoleGitHubDiscoveryAndAccessChanges(t *testing.T) {
	f := newGitHubConsole(t)
	inventory := f.read("/api/discover", struct{}{})
	if len(inventory.Projects) != 3 || len(f.state().Projects) != 0 {
		t.Fatal("discovery included archived projects or silently enrolled a repository")
	}
	atlas := inventory.project(t, "71-701")
	if atlas.Repo != "Atlas/Beacon" || !atlas.Private || atlas.Automatic || atlas.Gate != "off" {
		t.Fatal("unexpected enrollment defaults")
	}
	if inventory.project(t, "72-801").Repo != "Hera/Beacon" {
		t.Fatal("missing second installation")
	}
	f.remote.mu.Lock()
	f.remote.partial = true
	f.remote.mu.Unlock()
	f.call("/api/discover", struct{}{}, 502)
	f.remote.mu.Lock()
	f.remote.partial = false
	f.remote.mu.Unlock()

	// The browser cannot claim another installation's identically named
	// project, override the repository ID, or enroll an unavailable project.
	f.register(71, "Hera/Beacon", 403)
	f.register(71, "invalid.owner/Beacon", 400)
	f.register(71, "Atlas/Archive", 422)
	f.register(71, "Atlas/Disabled", 422)
	f.register(73, "Atlas/Beacon", 403)
	f.call("/api/projects", map[string]any{"installation": 71, "repo": "Atlas/Beacon", "repositoryId": 801}, 400)
	if len(f.state().Projects) != 0 {
		t.Fatal("invalid registration altered inventory")
	}
	f.register(71, "atlas/beacon", 200)
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	index := f.next()
	index.result <- review.Outcome{Status: "completed", Map: &codemap.Report{Base: strings.Repeat("a", 40)}}
	p := f.idle().project(t, "71-701")
	if p.Map == nil || p.MapAt == nil {
		t.Fatal("manual map missing before default branch change")
	}
	p.Gate = "high"
	f.call(atlasAPI+"settings", p.Policy, 200)
	// An index can be running while a GitHub refresh detects a new branch.
	// Hold it until the original cached map has already been invalidated.
	f.call(atlasAPI+"run", map[string]int{"number": 0}, 200)
	refresh := f.next()
	f.remote.mu.Lock()
	f.remote.repos[0].DefaultBranch, f.remote.repos[0].Private = "stable", false
	f.remote.mu.Unlock()
	f.register(71, "Atlas/Beacon", 200)
	view := f.state()
	p = view.project(t, "71-701")
	if len(view.Projects) != 1 || !p.Enabled || p.Gate != "high" || p.Branch != "stable" || p.Private {
		t.Error("re-registration replaced project policy or failed to refresh metadata")
	}
	if p.Map != nil || p.MapAt != nil {
		t.Error("old map retained after default branch change")
	}
	refresh.result <- review.Outcome{Status: "completed", Map: &codemap.Report{Base: strings.Repeat("b", 40)}}
	view = f.idle()
	p = view.project(t, "71-701")
	if p.Map != nil || p.MapAt != nil || view.Runs[0].Map == nil || view.Runs[0].Status != "completed" {
		t.Error("late map for the prior branch escaped its run history")
	}

	// A missing provider key must never prevent an operator from disabling
	// a project. This validation-only model ID is never dispatched.
	p.Enabled, p.Models = false, []string{"heimdallm/fixture/astra-6.3"}
	f.call(atlasAPI+"settings", p.Policy, 200)
	p.Enabled = true
	f.call(atlasAPI+"settings", p.Policy, 409)
	f.register(71, "Atlas/Beacon", 200)
	if f.state().project(t, "71-701").Enabled {
		t.Fatal("metadata refresh re-enabled a disabled project")
	}
	f.remote.mu.Lock()
	f.remote.repos[0].FullName = "Atlas/Renamed"
	f.remote.mu.Unlock()
	f.register(71, "Atlas/Renamed", 409)
	f.register(71, "Atlas/Beacon", 422)
	if f.state().project(t, "71-701").Repo != "Atlas/Beacon" {
		t.Error("changed repository silently inherited a prior project's identity")
	}
	f.remote.mu.Lock()
	f.remote.repos = f.remote.repos[1:]
	f.remote.mu.Unlock()
	if got := f.read("/api/discover", struct{}{}); len(got.Projects) != 2 {
		t.Error("discovery retained a repository after GitHub access was removed")
	}
	f.register(71, "Atlas/Renamed", 422)
}

func TestConsoleGitHubPolicyAndMemoryIsolation(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(71, "Atlas/Library", 200)
	f.register(72, "Hera/Beacon", 200)
	p := f.state().project(t, "71-701").Policy
	p.Automatic, p.Gate, p.MemoryDays, p.Depth, p.Team = true, "high", 19, "deep", 12
	p.Budget, p.TimeoutMinutes = 6.25, 41
	p.Rules = []policy.Rule{{Name: "Schema checks", When: "schemas/**", Require: "tests/**"}}
	f.call(atlasAPI+"settings", p, 200)
	bad := p
	bad.Gate = "approve"
	f.call(atlasAPI+"settings", bad, 400)
	bad = p
	bad.Rules = []policy.Rule{{Name: "bad", When: "../outside"}}
	f.call(atlasAPI+"settings", bad, 400)
	bad = p
	bad.Budget = 3.001
	f.call(atlasAPI+"settings", bad, 400)
	f.call(atlasAPI+"memory", memory.Input{Text: "Project invariant", Paths: []string{"src/schema.go"}}, 200)
	f.call(atlasAPI+"memory", memory.Input{Text: "Atlas policy", Org: true}, 200)
	f.call(atlasAPI+"memory", memory.Input{Text: "No project evidence"}, 400)
	f.call(atlasAPI+"memory", memory.Input{Text: "No shared files", Org: true, Paths: []string{"test.go"}}, 400)

	f.s.Close()
	f.open()
	view := f.state()
	a, b, c := view.project(t, "71-701"), view.project(t, "71-702"), view.project(t, "72-801")
	if !view.System.GitHub || !view.System.Webhook || !reflect.DeepEqual(a.Policy, p) || b.Gate != "off" || c.Gate != "off" {
		t.Fatal("credentials or project-scoped review settings did not survive restart")
	}
	if len(a.Memories) != 2 || len(b.Memories) != 1 || len(c.Memories) != 0 {
		t.Fatal("incorrect project or organization memory scope")
	}
	project, org := a.Memories[0], a.Memories[1]
	if project.Org || project.Status != memory.Pending || project.TTLDays != 19 ||
		!org.Org || org.Status != memory.Active || org.ID != b.Memories[0].ID {
		t.Fatal("invalid memory evidence state or expiry policy")
	}
	const sibling = "/api/projects/71-702/memory/"
	const foreign = "/api/projects/72-801/memory/"
	f.call(sibling+project.ID+"/revoke", struct{}{}, 404)
	f.call(foreign+org.ID+"/reconfirm", struct{}{}, 404)
	f.call(foreign+org.ID+"/revoke", struct{}{}, 404)
	f.call(sibling+org.ID+"/reconfirm", struct{}{}, 200)
	f.call(sibling+org.ID+"/revoke", struct{}{}, 200)
	after := f.state()
	if len(after.project(t, "71-702").Memories) != 0 || len(after.project(t, "71-701").Memories) != 1 {
		t.Error("organization revocation affected project memory")
	}

	f.manual(atlasAPI, 19)
	work := f.next()
	if work.cfg.Gate != "high" || work.cfg.Timeout != 41*time.Minute || work.cfg.Team != 12 || work.cfg.Budget != 6.25 ||
		work.cfg.Depth != "deep" || !reflect.DeepEqual(work.cfg.Rules, p.Rules) {
		t.Fatal("worker did not use stored policy")
	}
	// A synthetic sentinel in the worker-only prompt must not surface in
	// either state response, even after history has been read back from disk.
	work.result <- review.Outcome{
		Status: "completed", GateConclusion: "failure", Posted: 1,
		Memory: memory.Result{Included: 1, Context: f.secret},
	}
	f.idle()
	f.s.Close()
	f.open()
	history := f.state().Runs
	if len(history) != 1 || history[0].GateConclusion != "failure" || history[0].Posted != 1 ||
		history[0].Memory.Included != 1 || history[0].FinishedAt == nil {
		t.Error("completed gate evidence did not survive restart")
	}

	// A repository recreated under the same name has a new immutable GitHub
	// ID. Registration and signed events must leave the old project intact.
	f.remote.mu.Lock()
	f.remote.repos[0].ID = 799
	f.remote.mu.Unlock()
	f.register(71, "Atlas/Beacon", 409)
	event := consoleDelivery("opened", 21, strings.Repeat("c", 40))
	event["repository"].(map[string]any)["id"] = 799
	f.deliver("pull_request", event, 202)
	view = f.state()
	if len(view.Projects) != 3 || len(view.Runs) != 1 || len(view.project(t, "71-701").Memories) != 1 ||
		view.Runs[0].ProjectID != "71-701" {
		t.Error("reused repository name inherited an old project's private state")
	}
}

func TestConsoleSignedPRAndDefaultBranchAdmission(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	f.deliver("pull_request", consoleDelivery("opened", 2, a), 202)
	if len(f.state().Runs) != 0 {
		t.Fatal("automatic PR review bypassed disabled automation")
	}
	push := consoleDelivery("push", 0, a)
	push["ref"] = "refs/heads/preview"
	f.deliver("push", push, 204)
	push["ref"] = "refs/heads/main"
	raw, err := json.Marshal(push)
	if err != nil {
		t.Fatal(err)
	}
	if got := signedConsoleDelivery(f.s.Webhook(), "wrong-key", "push", raw); got != 401 {
		t.Fatalf("wrong signature returned %d, want 401", got)
	}
	// Point just the catalog writer at a regular fixture file to simulate a
	// failed durable commit. No job may run until a successful redelivery.
	f.s.mu.Lock()
	f.s.cfg.State = filepath.Join(f.cfg.State, "catalog.json")
	f.s.mu.Unlock()
	f.deliver("push", push, 503)
	f.s.mu.Lock()
	f.s.cfg.State = f.cfg.State
	f.s.mu.Unlock()
	if v := f.state(); len(v.Runs) != 0 || v.System.Waiting != 0 || v.System.Active != 0 {
		t.Fatal("worker admitted a job before its catalog write succeeded")
	}
	f.deliver("push", push, 202)
	f.deliver("push", push, 204)
	index := f.next()
	if index.job.Number != 0 || index.job.Head != a || index.job.Reason != "push" || index.job.Repo != "Atlas/Beacon" {
		t.Fatal("default branch push did not schedule an isolated map job")
	}
	index.result <- review.Outcome{Status: "completed", Map: &codemap.Report{Base: a, Files: 10}}
	view := f.idle()
	p := view.project(t, "71-701")
	if len(view.Runs) != 1 || view.Runs[0].Team != 0 || view.Runs[0].Depth != "index" || p.Map == nil || p.Map.Base != a {
		t.Fatal("map run was duplicated or lost")
	}

	f.deliver("issue_comment", consoleDelivery("created", 1, ""), 202)
	if len(f.state().Runs) != 1 {
		t.Fatal("a signed command started a review without opting in")
	}
	p.AllowCommands = true
	f.call(atlasAPI+"settings", p.Policy, 200)
	f.deliver("issue_comment", consoleDelivery("created", 2, ""), 202)
	command := f.next()
	if command.job.CommentID != 31 || command.job.Reason != "command" || command.job.Number != 2 {
		t.Fatal("trusted command should work in manual mode")
	}
	command.result <- review.Outcome{Status: "completed", Map: &codemap.Report{Base: a, Head: b, Files: 17}}
	view = f.idle()
	if project := view.project(t, "71-701"); project.Map.Files != 10 || project.Map.Head != "" || view.Runs[0].Map.Head != b {
		t.Fatal("PR overlay replaced the trusted default-branch map")
	}
	p.Automatic = true
	f.call(atlasAPI+"settings", p.Policy, 200)
	pr := consoleDelivery("opened", 3, b)
	pr["installation"] = map[string]int{"id": 72}
	f.deliver("pull_request", pr, 202)
	pr["installation"] = map[string]int{"id": 71}
	pr["repository"].(map[string]any)["full_name"] = "Atlas/Wrong"
	f.deliver("pull_request", pr, 202)
	if len(f.state().Runs) != 2 {
		t.Fatal("wrong installation or owner/name admitted")
	}

	pr = consoleDelivery("opened", 3, b)
	f.s.mu.Lock()
	f.s.engine = false
	f.s.mu.Unlock()
	f.deliver("pull_request", pr, 503)
	f.s.mu.Lock()
	f.s.engine = true
	f.s.mu.Unlock()
	f.deliver("pull_request", pr, 202)
	f.deliver("pull_request", pr, 204)
	first := f.next()
	f.deliver("pull_request", consoleDelivery("synchronize", 3, b), 202)
	if view := f.state(); len(view.Runs) != 3 || view.System.Waiting != 0 {
		t.Fatal("same-head delivery duplicated history")
	}
	f.deliver("pull_request", consoleDelivery("synchronize", 3, a), 202)
	second := f.next()
	if first.ctx.Err() == nil || second.job.Head != a || second.job.Reason != "synchronize" {
		t.Fatal("new head failed to supersede the running review")
	}
	f.manual(atlasAPI, 3)
	f.deliver("pull_request", consoleDelivery("closed", 3, a), 202)
	view = f.idle()
	if len(view.Runs) != 5 {
		t.Fatal("incorrect history after supersession and close")
	}
	for _, run := range view.Runs[:3] {
		if run.Status != "canceled" || run.FinishedAt == nil || run.Number != 3 {
			t.Error("closed PR retained running, pending or completed work")
		}
	}
}

func TestConsoleManualRerunsProjectDisableAndRestart(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	f.register(72, "Hera/Beacon", 200)
	pr := map[string]int{"number": 14}
	f.manual(atlasAPI, 14)
	first := f.next()
	f.manual(atlasAPI, 14)
	f.manual(atlasAPI, 14)
	view := f.state()
	if len(view.Runs) != 3 || view.Runs[1].Status != "canceled" || view.Runs[0].Status != "queued" || view.System.Waiting != 1 {
		t.Fatal("queued replacement did not cancel exactly its predecessor")
	}
	f.call("/api/runs/"+view.Runs[1].ID+"/cancel", struct{}{}, 409)
	f.call("/api/runs/"+first.job.ID+"/cancel", struct{}{}, 200)
	next := f.next()
	if next.job.ID != view.Runs[0].ID || first.ctx.Err() == nil {
		t.Fatal("canceling active run affected the queued rerun")
	}
	f.manual(atlasAPI, 15)
	f.manual("/api/projects/72-801/", 14)
	p := view.project(t, "71-701")
	p.Enabled, p.Automatic = false, true
	f.call(atlasAPI+"settings", p.Policy, 200)
	other := f.next()
	if other.job.Installation != 72 || other.job.Number != 14 || next.ctx.Err() == nil {
		t.Fatal("disabling a project interrupted another tenant or retained disabled work")
	}
	f.call(atlasAPI+"preview", pr, 409)
	f.deliver("pull_request", consoleDelivery("opened", 14, strings.Repeat("a", 40)), 202)
	f.deliver("push", consoleDelivery("push", 0, strings.Repeat("b", 40)), 202)
	view = f.state()
	if len(view.Runs) != 5 || view.System.Waiting != 0 {
		t.Fatal("disabled project admitted work")
	}
	for _, run := range view.Runs[1:] {
		if run.Status != "canceled" || run.FinishedAt == nil {
			t.Error("disabled project retained a pending run")
		}
	}

	// Restore the last durable snapshot before orderly shutdown to emulate
	// an abrupt restart with both running and queued work.
	f.manual("/api/projects/72-801/", 14)
	path := filepath.Join(f.cfg.State, "catalog.json")
	snapshot, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(snapshot, []byte(f.secret)) || bytes.Contains(snapshot, []byte("PRIVATE KEY")) {
		t.Fatal("history contains credentials")
	}
	f.s.Close()
	if err := os.WriteFile(path, snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	f.open()
	view = f.idle()
	if len(view.Runs) != 6 || view.project(t, "71-701").Enabled {
		t.Fatal("restart lost history or re-enabled a disabled project")
	}
	for _, run := range view.Runs[:2] {
		if run.ProjectID != "72-801" || run.Status != "canceled" || run.FinishedAt == nil || !strings.Contains(run.Message, "restarted") {
			t.Error("restart replayed work or treated interrupted work as complete")
		}
	}
	f.manual("/api/projects/72-801/", 14)
	retry := f.next()
	if retry.job.ID == other.job.ID || retry.job.Installation != 72 {
		t.Fatal("post-restart rerun lost tenant or job identity")
	}
	retry.result <- review.Outcome{Status: "completed"}
	if f.idle().Runs[0].Status != "completed" {
		t.Fatal("explicit post-restart rerun did not complete")
	}
}

func TestConsoleSignedBackpressureAndPolicyWhileQueued(t *testing.T) {
	f := newGitHubConsole(t)
	// Use the real scheduler with a one-slot lane so backpressure can be
	// tested without hundreds of durable admissions.
	f.s.q.Close()
	f.s.q = queue.NewWithLimits(1, f.s.work, queue.Limits{Waiting: 2, PerInstallation: 1})
	f.register(71, "Atlas/Beacon", 200)
	p := f.state().project(t, "71-701").Policy
	p.Automatic = true
	f.call(atlasAPI+"settings", p, 200)
	f.manual(atlasAPI, 1)
	first := f.next()
	// An automatic request uses the latest project policy at dispatch.
	f.deliver("pull_request", consoleDelivery("opened", 2, strings.Repeat("e", 40)), 202)
	body := consoleDelivery("opened", 3, strings.Repeat("f", 40))
	f.deliver("pull_request", body, 503)
	if view := f.state(); len(view.Runs) != 2 || view.System.Waiting != 1 {
		t.Fatal("failed admission left a phantom job")
	}

	p.Gate, p.Depth, p.Team = "all", "deep", 14
	f.call(atlasAPI+"settings", p, 200)
	first.result <- review.Outcome{Status: "completed"}
	second := f.next()
	if first.cfg.Gate != "off" || second.cfg.Gate != "all" || second.cfg.Team != 14 || second.cfg.Depth != "deep" {
		t.Fatal("worker failed to snapshot current policy at execution")
	}

	// The earlier 503 was retryable. Only one simultaneous redelivery may
	// enter history even when GitHub assigns a fresh delivery ID each time.
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	h := f.s.Webhook()
	results := make(chan int, 8)
	for range cap(results) {
		go func() { results <- signedConsoleDelivery(h, f.secret, "pull_request", payload) }()
	}
	counts := map[int]int{}
	for range cap(results) {
		counts[<-results]++
	}
	if counts[202] != 1 || counts[204] != 7 {
		t.Fatalf("unexpected concurrent delivery statuses %v", counts)
	}
	view := f.state()
	if len(view.Runs) != 3 || view.Runs[0].Number != 3 || view.System.Waiting != 1 {
		t.Fatal("redelivery lost work or duplicated history")
	}
	f.call("/api/runs/"+view.Runs[0].ID+"/cancel", struct{}{}, 200)
	second.result <- review.Outcome{Status: "completed"}
	view = f.idle()
	if view.Runs[0].Status != "canceled" || view.Runs[0].StartedAt != nil ||
		view.Runs[1].Status != "completed" || view.Runs[1].Team != 14 || view.Runs[1].Depth != "deep" {
		t.Error("queued cancellation affected a live run or retained stale settings")
	}
}

func TestGenerateInactiveWebhookSecret(t *testing.T) {
	f := newGitHubConsole(t)
	old, err := appconfig.Load(f.s.credentialsDir())
	if err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"appId": old.AppID, "privateKey": old.PrivateKey, "generateWebhookSecret": true, "webhookSecret": old.WebhookSecret}
	f.call("/api/setup", in, 400)
	delete(in, "webhookSecret")
	for range 2 {
		body := f.call("/api/setup", in, 200)
		current, err := appconfig.Load(f.s.credentialsDir())
		if err != nil || !current.WebhookDisabled || f.s.hook != nil || len(current.WebhookSecret) < 32 || current.WebhookSecret == old.WebhookSecret ||
			bytes.Contains(body, []byte(current.WebhookSecret)) || bytes.Contains(f.call("/api/state", nil, 200), []byte(current.WebhookSecret)) {
			t.Fatal("expected fresh private signing material")
		}
		old = current
	}
}

// Exercise the actual admin endpoint with a synthetic GitHub transport.
// Neither lookup may request an installation token, configuration change
// or a project listing.
func TestConnectedAppInstallationGuide(t *testing.T) {
	f := newGitHubConsole(t)
	f.register(71, "Atlas/Beacon", 200)
	prior := f.state().Projects
	const endpoint = "/api/github/install"
	f.call(endpoint, struct{}{}, 409) // a custom API cannot produce github.com links
	f.call(endpoint, map[string]string{"slug": "unexpected"}, 400)
	app := f.s.app
	app.API = "https://api.github.com"
	const identity = `{"id":37,"slug":"argus-test","owner":{"login":"Atlas","type":"Organization"},"html_url":"https://invalid.example","permissions":{"contents":"read"}}`
	for _, tc := range []struct {
		name                string
		info                string
		status              int
		listing, visibility string
	}{
		{"public", identity, 200, identity, "public"},
		{"private", identity, 404, "", "private"},
		{"limited", identity, 429, "", "unknown"},
		{"wrong App", identity, 200, `{"id":38,"slug":"argus-test"}`, "unknown"},
		{"redirect", identity, 302, "", "unknown"},
		{"bad owner", strings.Replace(identity, "Atlas", "../Atlas", 1), 200, identity, "public"},
		{"bad slug", strings.Replace(identity, "argus-test", "../apps", 1), 200, identity, ""},
		{"mismatched identity", strings.Replace(identity, "37", "38", 1), 200, identity, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			app.HTTP.Transport = archiveTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.Method != "GET" || r.URL.Host != "api.github.com" || r.URL.RawQuery != "" {
					t.Fatal("unexpected GitHub request")
				}
				status, data := 200, tc.info
				h := make(http.Header)
				switch r.URL.Path {
				case "/app":
					if r.Header.Get("Authorization") == "" || requests != 1 {
						t.Fatal("unverified App lookup")
					}
				case "/apps/argus-test":
					if requests != 2 || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
						t.Fatal("public lookup must be anonymous")
					}
					status, data = tc.status, tc.listing
					if status == 302 {
						h.Set("Location", "https://example.invalid/redirect")
					}
				default:
					t.Fatal("unexpected installation action")
				}
				return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(data))}, nil
			})
			if tc.visibility == "" {
				f.call(endpoint, struct{}{}, 502)
				if requests != 1 {
					t.Fatal("unverified App used for public lookup")
				}
				return
			}
			b := f.call(endpoint, struct{}{}, 200)
			var got map[string]string
			want := map[string]string{"slug": "argus-test", "visibility": tc.visibility}
			if tc.name != "bad owner" {
				want["owner"] = "Atlas"
				want["ownerType"] = "Organization"
			}
			if json.Unmarshal(b, &got) != nil || !maps.Equal(got, want) || requests != 2 {
				t.Fatal("unexpected fields or visibility in installation guide")
			}
		})
	}
	if !reflect.DeepEqual(prior, f.state().Projects) || len(app.API) == 0 || f.s.app != app {
		t.Fatal("installation guidance modified connected projects or credentials")
	}
}
