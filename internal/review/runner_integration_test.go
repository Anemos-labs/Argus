package review

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Everything here is generated locally. Git reads real commits, the GitHub
// client speaks only to a loopback listener, and a shell fixture prints the
// Sleipnir event protocol. No network checkout, login or model is required.
const (
	pipelineRepo  = "fixture/board"
	pipelineNote  = "Use the inclusive minimum quantity."
	pipelineStale = "The previous label is still supported."
	pipelineOther = "Another project uses a different minimum."
	pipelineTitle = "Minimum quantity is excluded"
	pipelineToken = "synthetic-installation-"
	pipelineEnv   = "synthetic-parent-environment"
)

type pipelineHistory struct {
	git, origin                                                       string
	earlier, fork, main, head, moved, clean, gap, large, lost, masked string
}

func pipelineWrite(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func newPipelineHistory(t *testing.T) pipelineHistory {
	return buildPipelineHistory(t, false)
}

func buildPipelineHistory(t *testing.T, withEarlier bool) pipelineHistory {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	h := pipelineHistory{git: git, origin: t.TempDir()}
	run := func(args ...string) string {
		t.Helper()
		c := exec.CommandContext(t.Context(), git, append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
		c.Dir = h.origin
		c.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALLOW_PROTOCOL=file",
			"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("building synthetic history: %v: %s", err, b)
		}
		return strings.TrimSpace(string(b))
	}
	write := func(name, content string) { pipelineWrite(t, filepath.Join(h.origin, name), content+"\n", 0600) }
	commit := func(subject string) string {
		run("add", "-A")
		run("commit", "-qm", subject)
		return run("rev-parse", "HEAD")
	}
	run("init", "-q", "--template=", "--initial-branch=main")
	if withEarlier {
		write("quota.py", "# retired header\ndef available(items):\n    return items >= 2")
		h.earlier = commit("Original quota")
	}
	write("quota.py", "def available(items):\n    return items >= 2")
	write("badge.py", "from quota import available\nVISIBLE = available(2)")
	write("label.py", "LABEL = 'old'")
	// Only the import through badge.py connects this test to quota.py.
	write("test_old.py", "from badge import VISIBLE\nassert VISIBLE")
	h.fork = commit("Require two items")
	run("branch", "release", h.fork)
	run("checkout", "-q", "--detach", h.fork)
	write("quota.py", "def available(items):\n    return items > 2")
	h.head = commit("Change minimum handling")
	run("update-ref", "refs/pull/7/head", h.head)
	run("mv", "test_old.py", "test_quota.py")
	h.moved = commit("Rename a test without adding coverage")
	run("update-ref", "refs/pull/8/head", h.moved)
	run("checkout", "-q", "--detach", h.fork)
	write("quota.py", "def available(items):\n    return 2 <= items")
	write("test_quota.py", "from quota import available\nassert not available(1)")
	h.clean = commit("Preserve the boundary and add a negative control")
	run("update-ref", "refs/pull/9/head", h.clean)
	run("checkout", "-q", "--detach", h.head)
	write("omitted.ts", fmt.Sprintf("const %s = 'synthetic-value';", "cookie"))
	h.gap = commit("Include a withheld file")
	run("update-ref", "refs/pull/10/head", h.gap)
	run("checkout", "-q", "--detach", h.head)
	write("quota.py", fmt.Sprintf("def available(items):\n    return items > 2\n%s = 'synthetic-value';", "cookie"))
	h.masked = commit("Keep one change visible")
	run("update-ref", "refs/pull/13/head", h.masked)
	run("checkout", "-q", "--detach", h.head)
	// Enough text for two passes. The first has quota.py and one guide.
	for _, name := range []string{"first.md", "last.md"} {
		write(name, strings.Repeat(strings.Repeat("An example sentence. ", 5)+"\n", 130))
	}
	h.large = commit("Add two guides")
	run("update-ref", "refs/pull/11/head", h.large)
	run("checkout", "-q", "--detach", h.head)
	run("rm", "-q", "test_old.py")
	h.lost = commit("Drop the only test of the badge")
	run("update-ref", "refs/pull/12/head", h.lost)
	run("checkout", "-q", "main")
	write("label.py", "LABEL = 'current'")
	write("ui.py", "from quota import available\nSTATUS = available(2)")
	h.main = commit("Advance the target after the PR fork")
	run("branch", "stable", h.main)
	return h
}

func pipelineShell(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func pipelineBasic() string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + pipelineToken + "contents"))
}

// Intercept only the synthetic fetch URL. The file-only transport allowlist
// also blocks outbound traffic if production checkout arguments ever change.
func (h pipelineHistory) localFetch(t *testing.T, dir string) {
	t.Helper()
	script := `#!/bin/sh
set -eu
export GIT_ALLOW_PROTOCOL=file
fetch=0
local_url=0
for arg in "$@"; do
    shift
    case "$arg" in
        fetch) fetch=1 ;;
        https://github.com/fixture/board.git) local_url=1; arg=` + pipelineShell("file://"+h.origin) + ` ;;
        *://*|*synthetic-installation-*|*'` + pipelineBasic() + `'*) exit 12 ;;
    esac
    set -- "$@" "$arg"
done
[ "$fetch" = "$local_url" ]
[ -z "${GITHUB_APP_PRIVATE_KEY-}${GITHUB_WEBHOOK_SECRET-}${GH_TOKEN-}${HEIMDALLM_API_KEY-}" ]
if [ "$fetch" = 1 ]; then
    [ "$GIT_CONFIG_COUNT" = 1 ]
    [ "$GIT_CONFIG_KEY_0" = http.https://github.com/.extraHeader ]
    [ "$GIT_CONFIG_VALUE_0" = 'Authorization: Basic ` + pipelineBasic() + `' ]
    echo checked >> ` + pipelineShell(filepath.Join(dir, "fetches")) + `
else
    [ -z "${GIT_CONFIG_COUNT-}${GIT_CONFIG_KEY_0-}${GIT_CONFIG_VALUE_0-}" ]
fi
exec ` + pipelineShell(h.git) + ` "$@"
`
	pipelineWrite(t, filepath.Join(dir, "git"), script, 0700)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+filepath.Dir(h.git)+":/usr/bin:/bin")
	for _, k := range []string{"GITHUB_APP_PRIVATE_KEY", "GITHUB_WEBHOOK_SECRET", "GH_TOKEN", "HEIMDALLM_API_KEY"} {
		t.Setenv(k, pipelineEnv)
	}
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("DOCKER_HOST", "")
}

type pipelineCase struct {
	name, gate         string
	number             int
	change             string
	status, conclusion string
	publish            bool
}

// Emit one completed structured assessment per independent worker. The
// coordinator reports the same location, and never supplies its own quote.
func (tc pipelineCase) cli(t *testing.T, dir string) string {
	t.Helper()
	line := 2
	if tc.change == "invalid-anchor" {
		line = 1
	}
	checked := []string{"quota.py"}
	if tc.number == 8 {
		checked = append(checked, "test_old.py", "test_quota.py")
	} else if tc.number == 9 {
		checked = append(checked, "test_quota.py")
	} else if tc.number == 11 {
		checked = append(checked, "first.md")
	} else if tc.number == 12 {
		checked = append(checked, "test_old.py")
	}
	vote := map[string]any{
		"checked": checked,
		"findings": []any{map[string]any{"path": "quota.py", "line": line, "severity": "medium", "category": "correctness",
			"title": pipelineTitle, "claim": "Exactly two items should meet the minimum quantity but now the comparison excludes them.",
			"fix": "Include equality at the minimum."}},
	}
	if tc.number == 9 || tc.change == "no-findings" {
		vote["findings"] = []any{}
	}
	answer, err := json.Marshal(vote)
	if err != nil {
		t.Fatal(err)
	}
	var events strings.Builder
	emit := func(event map[string]any) {
		event["model"] = harness.Model
		event["effort"] = harness.Effort
		if err := json.NewEncoder(&events).Encode(event); err != nil {
			t.Fatal(err)
		}
	}
	usage := map[string]int{"input_tokens": 7, "cache_read_tokens": 2, "output_tokens": 5}
	for i := range 9 {
		id := fmt.Sprintf("reader-%d", i)
		if i == 8 {
			id = "main"
		}
		text := string(answer)
		if i > 0 && i < 8 && strings.HasSuffix(tc.change, "minority") {
			text = `{"checked":["quota.py"],"findings":[]}`
		}
		if i == 0 && tc.change == "malformed" {
			text = `{"checked":["quota.py"],"findings":null}`
		}
		emit(map[string]any{"type": "text", "agent": id, "text": text})
		emit(map[string]any{"type": "response", "agent": id, "stop": "end_turn", "usage": usage})
	}
	emit(map[string]any{"type": "result", "agent": "main", "steps": 2, "plan": true, "cost_usd": 0, "list_usd": 0.1, "error": "", "stop": "end_turn", "usage": usage})
	script := `#!/bin/sh
set -eu
[ -z "${GH_TOKEN-}${GITHUB_APP_PRIVATE_KEY-}${GITHUB_WEBHOOK_SECRET-}${HEIMDALLM_API_KEY-}" ]
[ -z "${GIT_CONFIG_VALUE_0-}${GIT_CONFIG_COUNT-}" ]
[ "$SLEIPNIR_HOME" = "$HOME/state" ]
[ -f "$HOME/.sleipnir/chatgpt.json" ]
[ -d .git ]
[ "$(find . -mindepth 1 -print)" = './.git' ]
printf '%s\n' "$@" > ` + pipelineShell(filepath.Join(dir, "argv")) + `
cat > ` + pipelineShell(filepath.Join(dir, "prompt")) + `
cat <<'EVENTS'
` + events.String() + `EVENTS
`
	bin := filepath.Join(dir, "fake-sleipnir")
	pipelineWrite(t, bin, script, 0700)
	return bin
}

const pipelineReply = "Intentional: The earlier minimum included two items."

type pipelineAPI struct {
	t                                    *testing.T
	h                                    pipelineHistory
	tc                                   pipelineCase
	mu                                   sync.Mutex
	branches, prs                        int
	scopes                               []string
	checkHead, checkRef, finished        string
	attempts, confirmations, targetReads int
	reviews                              []github.Review
	walks                                []string
}

func (a *pipelineAPI) target() (string, string) {
	switch a.tc.change {
	case "target-ahead", "target-moved-again":
		return "stable", a.h.fork
	case "default-ahead":
		return "main", a.h.fork
	case "release":
		return "release", a.h.fork
	}
	return "main", a.h.main
}

func (a *pipelineAPI) head() string {
	if a.tc.number == 8 {
		return a.h.moved
	}
	if a.tc.number == 9 {
		return a.h.clean
	}
	if a.tc.number == 10 {
		return a.h.gap
	}
	if a.tc.number == 13 {
		return a.h.masked
	}
	if a.tc.number == 11 {
		return a.h.large
	}
	if a.tc.number == 12 {
		return a.h.lost
	}
	return a.h.head
}

func (a *pipelineAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	respond := func(v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			a.t.Error(err)
		}
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		a.t.Error(err)
		w.WriteHeader(400)
		return
	}
	if pipelinePrivate(string(b)) || strings.Contains(string(b), pipelineNote) || strings.Contains(string(b), pipelineReply) {
		a.t.Error("private context reached a GitHub request body")
	}
	auth := r.Header.Get("Authorization")
	if r.Method == "POST" && r.URL.Path == "/app/installations/9/access_tokens" {
		var in struct {
			Repositories []string          `json:"repositories"`
			Permissions  map[string]string `json:"permissions"`
		}
		if json.Unmarshal(b, &in) != nil || !slices.Equal(in.Repositories, []string{"board"}) ||
			in.Permissions["metadata"] != "read" || len(in.Permissions) != 2 || !strings.HasPrefix(auth, "Bearer ") || strings.Count(auth, ".") != 2 {
			a.t.Error("invalid installation exchange")
			w.WriteHeader(403)
			return
		}
		var grant string
		if in.Permissions["pull_requests"] == "read" {
			grant = "inbox"
		}
		for scope, need := range map[string]string{"pull_requests": "write", "contents": "read", "checks": "write"} {
			if in.Permissions[scope] == need {
				grant = scope
			}
		}
		if grant == "" {
			a.t.Error("unexpected GitHub permission")
			w.WriteHeader(403)
			return
		}
		a.scopes = append(a.scopes, grant)
		respond(map[string]any{"token": pipelineToken + grant, "expires_at": time.Now().Add(time.Hour), "permissions": in.Permissions,
			"repository_selection": "selected", "repositories": []any{map[string]any{"full_name": pipelineRepo}}})
		return
	}
	oldThread := strings.HasPrefix(a.tc.change, "old-thread-")
	answered := a.tc.change == "old-thread-answered"
	earlierHead, earlierLine, history := a.earlierReview()
	if r.Method == "POST" && r.URL.Path == "/graphql" {
		if auth != "Bearer "+pipelineToken+"inbox" || !strings.Contains(string(b), "ArgusReviewThreads") {
			a.t.Error("unexpected thread query or grant")
			w.WriteHeader(403)
			return
		}
		number := a.tc.number
		var query struct{ Variables struct{ Number int } }
		if history && json.Unmarshal(b, &query) == nil && query.Variables.Number == 4 {
			number, oldThread, answered = 4, true, true
		}
		nodes := []any{}
		if oldThread || len(a.reviews) > 0 {
			count := 1
			if answered {
				count++
			}
			nodes = append(nodes, map[string]any{
				"id": "thread", "isResolved": oldThread, "isOutdated": oldThread && number != 4,
				"comments": map[string]any{"totalCount": count, "nodes": []any{map[string]any{"fullDatabaseId": 101, "replyTo": nil}}},
			})
		}
		respond(map[string]any{"data": map[string]any{"repository": map[string]any{
			"id": "repo", "nameWithOwner": pipelineRepo, "pullRequest": map[string]any{
				"id": "pr", "number": number, "reviewThreads": map[string]any{
					"totalCount": len(nodes), "nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": false},
				},
			},
		}}})
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/repos/"+pipelineRepo) {
		a.t.Error("request outside the selected repository")
		w.WriteHeader(404)
		return
	}
	suffix := strings.TrimPrefix(r.URL.Path, "/repos/"+pipelineRepo)
	pr := fmt.Sprintf("/pulls/%d", a.tc.number)
	issue := fmt.Sprintf("/issues/%d/comments", a.tc.number)
	want := "pull_requests"
	switch {
	case strings.HasPrefix(suffix, "/check-runs"):
		want = "checks"
	case suffix == "/branches/main" || suffix == "/branches/stable" || a.tc.number == 0:
		want = "contents"
	case history && r.Method == "GET" && suffix == "/pulls/4":
		want = "inbox"
	case history && r.Method == "GET" && suffix == "/pulls/4/comments" && auth == "Bearer "+pipelineToken+"inbox":
		respond([]any{
			map[string]any{"id": 101, "user": map[string]string{"type": "Bot"}, "performed_via_github_app": map[string]int{"id": 3},
				"body": "Medium · **Behavior**\n\n**Boundary change**\n\nEarlier review", "path": "quota.py", "line": earlierLine, "side": "RIGHT",
				"original_line": earlierLine, "original_commit_id": earlierHead},
			map[string]any{"id": 102, "in_reply_to_id": 101, "user": map[string]any{"id": 13, "login": "maintainer", "type": "User"},
				"author_association": "MEMBER", "body": pipelineReply},
		})
		return
	case r.Method == "GET" && suffix == pr+"/comments" && auth == "Bearer "+pipelineToken+"inbox":
		if a.tc.change == "discussions-unavailable" {
			w.WriteHeader(403)
			return
		}
		comments := []any{}
		if oldThread || len(a.reviews) > 0 {
			comments = append(comments, map[string]any{"id": 101, "user": map[string]string{"type": "Bot"}, "performed_via_github_app": map[string]int{"id": 3}})
		}
		if answered {
			comments = append(comments, map[string]any{"id": 102, "in_reply_to_id": 101, "user": map[string]any{"id": 13, "login": "maintainer", "type": "User"}, "author_association": "MEMBER", "body": "Fixed: Added a regression test for quota checks."})
		}
		respond(comments)
		return
	case r.Method == "GET" && (suffix == "" || suffix == pr):
		want = "inbox"
	}
	if auth != "Bearer "+pipelineToken+want {
		a.t.Errorf("wrong credential scope for %s %s", r.Method, suffix)
		w.WriteHeader(403)
		return
	}
	switch r.Method + " " + suffix {
	case "GET ":
		name := "main"
		if a.tc.change == "late-rename" && a.branches >= 2 {
			name = "trunk"
		}
		respond(github.Repository{ID: 41, FullName: pipelineRepo, DefaultBranch: name, Private: a.tc.change != "public" && a.tc.change != "wrong-mode" && (a.tc.change != "late-public" || a.prs < 2)})
	case "GET /branches/stable":
		a.targetReads++
		sha := a.h.main
		if a.tc.change == "target-moved-again" && a.targetReads > 1 {
			sha = a.h.fork
		}
		respond(map[string]any{"name": "stable", "commit": map[string]string{"sha": sha}})
	case "GET /branches/main":
		a.branches++
		sha := a.h.main
		if a.tc.change == "default-moved" && a.branches > 1 || a.tc.change == "late-default" && a.branches > 2 {
			sha = a.h.fork
		}
		respond(map[string]any{"name": "main", "commit": map[string]string{"sha": sha}})
	case "GET /pulls/4":
		merged := true
		p := github.PullRequest{State: "closed", Number: 4, Merged: &merged, User: github.User{ID: 13, Type: "User", Login: "maintainer"}, AuthorAssociation: "MEMBER"}
		p.Base.Ref, p.Base.SHA, p.Head.SHA = "main", strings.Repeat("a", 40), earlierHead
		p.Base.Repo.ID, p.Base.Repo.FullName, p.Base.Repo.Private = 41, pipelineRepo, true
		p.Head.Repo = p.Base.Repo
		respond(p)
	case "GET " + pr:
		a.prs++
		p := github.PullRequest{State: "open", Number: a.tc.number, User: github.User{ID: 13, Type: "User", Login: "maintainer"}, AuthorAssociation: "MEMBER"}
		p.Base.Ref, p.Base.SHA = a.target()
		p.Base.Repo.ID, p.Base.Repo.FullName = 41, pipelineRepo
		p.Head.Ref, p.Head.SHA = "proposal", a.head()
		p.Head.Repo = p.Base.Repo
		if a.tc.change == "bot" {
			p.User = github.User{ID: 23, Login: "dependabot[bot]", Type: "Bot"}
		}
		if a.tc.change == "fork" || a.tc.change == "late-fork" && a.prs > 1 {
			p.Head.Repo.ID = 81
		}
		if a.tc.change == "wrong-ref" || (a.tc.change == "head-moved" && a.prs > 1) {
			p.Head.SHA = a.h.moved
		}
		if a.tc.change == "base-moved" && a.prs > 1 {
			p.Base.SHA = a.h.fork
		}
		respond(p)
	case "GET " + issue, "GET " + pr + "/comments", "GET " + pr + "/reviews":
		respond([]github.Comment{})
	case "POST " + issue, "PATCH /issues/comments/77":
		var item github.Comment
		if json.Unmarshal(b, &item) != nil || !strings.HasPrefix(item.Body, WalkthroughMarker) {
			a.t.Error("invalid walkthrough")
		}
		a.walks = append(a.walks, item.Body)
		respond(github.Comment{ID: 77})
	case "POST " + pr + "/reviews":
		var review github.Review
		if json.Unmarshal(b, &review) != nil {
			a.t.Error("malformed review")
		}
		a.reviews = append(a.reviews, review)
		respond(map[string]int{"id": 78})
	case "POST /check-runs":
		var start struct {
			Name, Status string
			Head         string `json:"head_sha"`
			Reference    string `json:"external_id"`
			Output       struct{ Title, Summary string }
		}
		if json.Unmarshal(b, &start) != nil || !strings.HasPrefix(start.Reference, "argus-") || start.Name != github.CheckName || start.Status != "in_progress" || a.checkHead != "" || start.Output.Title != "Preparing the review" {
			a.t.Error("invalid check start")
		}
		a.checkHead, a.checkRef = start.Head, start.Reference
		respond(map[string]any{"id": 79, "name": github.CheckName, "head_sha": a.checkHead, "app": map[string]int{"id": 3}})
	case "GET /check-runs/79":
		a.confirmations++
		if a.tc.change != "finish-retry" || a.attempts != 1 || a.confirmations != 1 {
			a.t.Error("unexpected check confirmation")
		}
		respond(map[string]any{"id": 79, "name": github.CheckName, "head_sha": a.checkHead, "app": map[string]int{"id": 3},
			"external_id": a.checkRef, "status": "in_progress", "conclusion": nil, "completed_at": nil})
	case "PATCH /check-runs/79":
		a.attempts++
		if a.tc.change == "finish-retry" && a.attempts == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var finish struct {
			Status, Conclusion string
			Output             struct{ Title, Summary string }
		}
		if json.Unmarshal(b, &finish) != nil || finish.Status != "completed" || a.finished != "" || a.checkHead == "" {
			a.t.Error("invalid check completion")
		}
		if a.tc.change == "finish-denied" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if a.tc.number == 10 && a.tc.status == "partial" {
			if !strings.Contains(finish.Output.Summary, "privacy filter withheld 1 file.") || strings.Contains(finish.Output.Summary, "omitted.ts") {
				a.t.Error("expected public gap counts without a path")
			}
		}
		if a.tc.number == 11 && a.tc.status == "partial" &&
			(!strings.Contains(finish.Output.Summary, "Time limit reached.") ||
				!strings.Contains(finish.Output.Summary, "verified 2 of 3 changed files.") ||
				strings.Contains(finish.Output.Summary, "last.md")) {
			a.t.Error("missing time limit and coverage or exposed skipped path")
		}
		if finish.Conclusion == "neutral" && (!strings.Contains(finish.Output.Summary, "does not block merging") || strings.Contains(finish.Output.Title, "passed")) {
			a.t.Error("neutral check did not explain the merge effect")
		}
		a.finished = finish.Conclusion
		respond(map[string]int{"id": 79})
	default:
		a.t.Errorf("unexpected GitHub request %s %s", r.Method, suffix)
		w.WriteHeader(404)
	}
}

func pipelinePrivate(s string) bool {
	for _, v := range []string{pipelineEnv, pipelineToken, pipelineBasic(), pipelineStale, pipelineOther, "synthetic-login", "BEGIN RSA PRIVATE KEY"} {
		if strings.Contains(s, v) {
			return true
		}
	}
	return false
}

func (a *pipelineAPI) earlierReview() (string, int, bool) {
	if a.tc.change == "shifted-context" {
		return a.h.earlier, 3, true
	}
	return a.h.fork, 2, a.tc.change == "merged-context"
}

func (a *pipelineAPI) run(t *testing.T, key []byte) {
	t.Helper()
	tc := a.tc
	dir := t.TempDir()
	a.h.localFetch(t, dir)
	cfg := Config{Gate: tc.gate, Team: 8, Depth: "standard", Budget: 4, Timeout: time.Minute, Bot: "argus",
		Sleipnir: tc.cli(t, dir), ChatGPTFile: filepath.Join(dir, "profile", "chatgpt.json"),
		Work: filepath.Join(dir, "work"), CacheDir: filepath.Join(dir, "cache")}
	for _, p := range []string{cfg.Work, filepath.Dir(cfg.ChatGPTFile)} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	pipelineWrite(t, cfg.ChatGPTFile, "synthetic-login", 0600)
	if tc.number == 8 || tc.number == 9 {
		cfg.Rules = []policy.Rule{{Name: "Cover quota boundary", When: "quota.py", Require: "test_*.py"}}
	}
	s, err := memory.Open(filepath.Join(dir, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	scope := memory.Scope{Installation: 9, RepositoryID: 41, Repo: pipelineRepo}
	for _, note := range []memory.Input{{Text: pipelineNote, Paths: []string{"quota.py"}}, {Text: pipelineStale, Paths: []string{"label.py"}}} {
		if _, err := s.Add(scope, note); err != nil {
			t.Fatal(err)
		}
	}
	other := memory.Scope{Installation: 9, RepositoryID: 42, Repo: "fixture/other"}
	if _, err := s.Add(other, memory.Input{Text: pipelineOther, Paths: []string{"quota.py"}}); err != nil {
		t.Fatal(err)
	}
	if sibling, err := s.ValidateFor(t.Context(), other, a.h.origin, a.h.fork, nil); err != nil || sibling.Included != 1 {
		t.Fatal("sibling context was not active for the isolation test")
	}
	if prior, err := s.ValidateFor(t.Context(), scope, a.h.origin, a.h.fork, nil); err != nil || prior.Active != 2 {
		t.Fatal("could not establish the two original project memories")
	}
	server := httptest.NewServer(a)
	defer server.Close()
	app, err := github.NewApp(3, key, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	app.HTTP = server.Client()
	var logs bytes.Buffer
	runner := Runner{Cfg: cfg, App: app, Memory: s, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	if tc.change == "follow-up" {
		runner.Cfg.ReportPrivate = true
		runner.Previous = &ReviewRevision{ID: "prior-run", Repo: pipelineRepo, Number: tc.number, BaseRef: "main", Base: a.h.fork, Head: a.h.head}
	}
	earlierHead, earlierLine, includeMerged := a.earlierReview()
	if includeMerged || tc.change == "current-context" {
		runner.Cfg.ReportPrivate, runner.Cfg.DiscussionContext = true, true
		runner.Cfg.MergedDiscussions = includeMerged
		runner.PriorReviews = func(branch string, restricted bool) []PriorReview {
			if !includeMerged || branch != "main" || restricted {
				t.Fatal("unexpected prior review lookup")
			}
			prior := Outcome{Base: strings.Repeat("a", 40), Head: earlierHead, BaseRef: branch}
			f := Finding{Category: "correctness", Title: "Boundary change", Anchor: &Cite{File: "quota.py", Line: earlierLine, Quote: "    return items >= 2"}}
			prior.recordSummaries(webhook.Job{Repo: pipelineRepo, Number: 4, Installation: 9, RepositoryID: 41}, []Finding{f}, 0)
			return []PriorReview{{Number: 4, Head: prior.Head, Base: prior.Base, BaseRef: branch,
				Anchors: []PriorAnchor{{Path: "quota.py", Line: earlierLine, Category: f.Category, Title: f.Title, Key: prior.Findings[0].AnchorKey}}}}
		}
	}
	runner.PolicyCurrent = func() bool { return tc.change != "late-policy" }
	var stages []string
	runner.Stage = func(stage string) { stages = append(stages, stage) }
	runner.Progress = func(snapshot Outcome) {
		if snapshot.Memory.Context != "" || len(snapshot.Findings) != 0 || snapshot.CheckDecision != nil || len(snapshot.Unconfirmed) != 0 {
			t.Error("progress included note text or unverified findings")
		}
		if tc.change == "revoke-note" && strings.HasPrefix(snapshot.Message, "Rechecking") {
			entries, err := s.List(scope)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Text == pipelineNote {
					if err := s.Revoke(scope, entry.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	job := webhook.Job{Repo: pipelineRepo, Installation: 9, RepositoryID: 41, Number: tc.number, Reason: "manual"}
	if job.Number != 0 {
		ref, base := a.target()
		job.Head = a.head()
		if tc.change == "wrong-ref" {
			job.Head = a.h.moved
		}
		job.Approval = &webhook.Approval{Base: base, BaseRef: ref, Head: job.Head}
	}
	var out Outcome
	if tc.number == 11 {
		job.Approval.Passes = 2
		policyCurrent := true
		runner.PolicyCurrent = func() bool { return policyCurrent }
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		work, stop := context.WithTimeout(parent, time.Minute)
		defer stop()
		work, end := context.WithCancelCause(work)
		defer end(nil)
		progress := runner.Progress
		runner.Progress = func(o Outcome) {
			progress(o)
			if strings.HasPrefix(o.Message, "Reviewing pass 2") {
				if tc.change == "cancel" {
					cancel()
				} else {
					end(context.DeadlineExceeded)
					policyCurrent = tc.change != "late-policy"
				}
			}
		}
		out = runner.run(parent, work, job)
	} else {
		out = runner.Run(t.Context(), job)
	}
	if tc.change == "follow-up" {
		u := out.SinceReview
		if u == nil || u.From != a.h.head || u.Files != 3 || u.Changed != 2 || u.Dropped != 0 ||
			!slices.Contains(u.Paths, "test_old.py") || !slices.Contains(u.Paths, "test_quota.py") ||
			len(u.Paths) != 2 || out.Coverage == nil || out.Coverage.Verified != 3 {
			t.Fatalf("expected both sides of the rename and full PR coverage, got %+v, %+v", u, out.Coverage)
		}
	} else if out.SinceReview != nil {
		t.Error("first review included changes from a different run")
	}
	if len(stages) < 2 || stages[0] != "github" || stages[1] != "checkout" || slices.Contains(stages, "fetch") {
		t.Fatalf("expected separate GitHub setup and Git checkout stages, got %v", stages)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if out.Memory.Context != "" || out.Status == "skipped" && len(out.Findings) != 0 {
		t.Error("history retained private memory or superseded summaries")
	}
	if out.Status != tc.status || out.GateConclusion != tc.conclusion || a.finished != tc.conclusion {
		t.Fatalf("status=%q check=%q delivered=%q reason=%q, want %q and %q", out.Status, out.GateConclusion, a.finished, out.Message, tc.status, tc.conclusion)
	}
	if files, err := os.ReadDir(cfg.Work); err != nil || len(files) != 0 {
		t.Error("checkout or isolated profile survived the job")
	}
	public, err := json.Marshal(out)
	if err != nil || pipelinePrivate(string(public)) || strings.Contains(string(public), pipelineNote) || pipelinePrivate(logs.String()) ||
		strings.Contains(string(public), pipelineReply) || strings.Contains(logs.String(), pipelineReply) {
		t.Error("private material leaked into job history or logs")
	}
	if fetches, err := os.ReadFile(filepath.Join(dir, "fetches")); err != nil || string(fetches) != "checked\n" {
		t.Fatal("expected exactly one locally rewritten checkout with a scoped read token")
	}
	body, err := os.ReadFile(filepath.Join(dir, "prompt"))
	targetRef, target := a.target()
	if targetRef == "stable" && a.targetReads != 2 {
		t.Fatalf("checked the target %d times, want before work and publication", a.targetReads)
	}
	usedCLI := tc.number != 0 && tc.change != "wrong-ref" && tc.change != "default-moved"
	if usedCLI {
		if err != nil {
			t.Fatal("fake reviewer never received the review input")
		}
		text := string(body)
		if tc.number == 12 {
			x := out.LostTests
			if x == nil || x.Files != 2 || x.Outside != 1 || x.Base != a.h.fork || len(x.Examples) != 2 ||
				x.Examples[0].Path != "badge.py" || !slices.Equal(x.Examples[0].Route, []string{"test_old.py", "badge.py"}) ||
				!strings.Contains(text, "Static test paths disappeared") || !strings.Contains(text, "VISIBLE = available(2)") ||
				out.Coverage == nil || out.Coverage.Verified != 2 || len(out.Findings) > 0 {
				t.Errorf("wanted a test link advisory and full credit for two edits, got %+v", x)
			}
		}
		if tc.number == 8 && (out.LostTests != nil || strings.Contains(text, "Static test paths disappeared")) {
			t.Error("renamed test still exercises its dependencies")
		}
		if tc.change == "follow-up" && (!strings.Contains(text, "since the previous review") || strings.Contains(text, a.h.head)) {
			t.Error("expected a hint without the previous revision in the reviewer input")
		}
		if tc.number == 7 && (!strings.Contains(text, "assert VISIBLE") || strings.Contains(string(public), "assert VISIBLE")) {
			t.Error("the indirect test belongs only in the reviewer input")
		}
		if strings.Contains(text, pipelineReply) != includeMerged {
			t.Error("wrong discussion context in reviewer input")
		}
		if includeMerged && (out.Sources == nil || out.Sources.PriorPRsChecked != 1 || out.Sources.MergedDecisions != 1 ||
			out.Sources.Decisions != 0 || (out.Sources.ShiftedDecisions == 1) != (tc.change == "shifted-context") ||
			strings.Contains(text, "retired header") || !strings.Contains(text, "\"mergedBaseLine\":2")) {
			t.Error("the earlier discussion was not bound to the edited base line", out.Sources)
		}
		line := "+2|    return items > 2"
		if tc.number == 9 {
			line = "+2|    return 2 <= items"
		}
		if pipelinePrivate(text) || !strings.Contains(text, a.h.fork) || !strings.Contains(text, a.head()) || !strings.Contains(text, line) ||
			tc.number != 13 && !strings.Contains(text, "badge.py") || strings.Contains(text, pipelineNote) != (targetRef == "main") {
			t.Error("unexpected fork, evidence, dependency or memory in reviewer input")
		}
		args, err := os.ReadFile(filepath.Join(dir, "argv"))
		want, errArgs := cfg.Harness().RunArgs("-")
		if err != nil || errArgs != nil || string(args) != strings.Join(want, "\n")+"\n" || pipelinePrivate(string(args)) {
			t.Error("Sleipnir arguments differed from the pinned harness or contained private context")
		}
		if out.Workers != 8 || out.InputTokens != 81 || out.OutputTokens != 45 || out.CostUSD != 0 {
			t.Error("incorrect aggregate usage from the eight workers and coordinator")
		}
	} else if !os.IsNotExist(err) || out.Workers != 0 {
		t.Error("unexpected reviewer invocation")
	}
	if tc.number == 0 || target != a.h.main {
		// Reopen the cache in a different checkout. Only the default-branch
		// refresh should have persisted an index for this project.
		again, e := codemap.Analyze(t.Context(), codemap.Request{Dir: a.h.origin, CacheDir: cfg.CacheDir,
			Installation: scope.Installation, RepositoryID: scope.RepositoryID, Repo: scope.Repo, Base: a.h.main})
		want := 5
		if target != a.h.main {
			want = 0
		}
		if e != nil || again.Reused != want {
			t.Error("incorrect default-branch index reuse after checkout cleanup")
		}
	}

	if tc.number == 0 {
		if !slices.Equal(a.scopes, []string{"contents"}) || a.prs != 0 || len(a.walks)+len(a.reviews) != 0 || a.checkHead != "" {
			t.Error("map job requested publishing permissions or wrote feedback")
		}
		if out.Map == nil || out.Map.Base != a.h.main || out.Map.Head != "" || out.Map.Files != 5 || out.Map.Changed != 0 || out.Head != a.h.main {
			t.Error("map did not represent the current default branch")
		}
	} else {
		if tc.gate == "off" {
			if a.checkHead != "" || slices.Contains(a.scopes, "checks") {
				t.Error("disabled gate requested check permissions")
			}
		} else if a.checkHead != out.Head || a.checkHead == "" {
			t.Error("check was not attached to the selected PR commit")
		}
		if len(a.walks) != 2 {
			t.Fatalf("wanted an initial walkthrough and final update, got %d", len(a.walks))
		}
		if tc.number == 12 && (!strings.Contains(a.walks[1], "2 files (1 outside the diff)") ||
			!strings.Contains(a.walks[1], "No confirmed findings") || strings.Contains(a.walks[1], "badge.py")) {
			t.Error("lost the advisory, hid the actual result or published an unrelated path")
		}
		if usedCLI {
			if out.Map == nil || out.Head != a.head() || out.Base != target || out.Map.Head != a.head() || out.Map.Base != target ||
				!slices.Contains(out.Map.ImpactedPaths, "badge.py") || slices.Contains(out.Map.ImpactedPaths, "ui.py") != (target == a.h.main) ||
				slices.Contains(out.Map.ChangedPaths, "label.py") || slices.Contains(out.Map.ChangedPaths, "ui.py") {
				t.Error("PR context included target-only edits or missed relevant callers")
			}
		}
	}
	if tc.change == "finish-denied" {
		if out.CheckProblem != "finish" || out.CheckDecision != nil || a.attempts != 1 || len(out.Findings) == 0 {
			t.Error("failed delivery hid the report or claimed a decision")
		}
	} else if out.CheckProblem != "" {
		t.Error("unexpected delivery problem")
	}
	if tc.change == "finish-retry" && (a.attempts != 2 || a.confirmations != 1) {
		t.Error("lost update was not reconciled exactly once")
	}
	if tc.number == 11 && tc.status == "partial" {
		c := out.Coverage
		if c == nil || c.Verified != 2 || c.Completed != 1 || c.Started != 2 || c.Stop != reviewTimeLimit ||
			len(c.Omissions) != 1 || c.Omissions[0].Path != "last.md" ||
			out.SummaryComplete || !strings.Contains(a.walks[1], "Time limit reached.") ||
			!strings.Contains(a.walks[1], "could not verify 1 file.") || strings.Contains(a.walks[1], "last.md") ||
			strings.Contains(out.Message, "stay local") || !strings.Contains(out.Message, "time limit") {
			t.Fatalf("incorrect publication after the second pass timed out: %+v", c)
		}
	}
	if tc.number == 13 {
		c := out.Coverage
		if c == nil || c.Paths != 1 || c.Verified != 0 || c.ReviewedInPart != 1 || c.Excluded != 1 ||
			!strings.Contains(string(body), "[hidden]") || strings.Contains(string(body), "synthetic-value") ||
			strings.Contains(string(public), "synthetic-value") || strings.Contains(a.walks[1], "synthetic-value") ||
			!strings.Contains(a.walks[1], "reviewed 1 file in part") || !strings.Contains(a.walks[1], "**Partial review**") {
			t.Error("lost the visible edits, overstated coverage or revealed hidden text")
		}
	}
	if tc.number == 10 && tc.status == "partial" {
		if out.SummaryComplete || out.Coverage == nil || out.Coverage.Verified != 1 || out.Coverage.Excluded != 1 ||
			!strings.Contains(a.walks[1], "privacy filter withheld 1 file.") || !strings.Contains(a.walks[1], "**Partial review**") ||
			strings.Contains(out.Message, "stay local") || strings.Contains(a.walks[1], "omitted.ts") || strings.Contains(a.walks[1], "synthetic-value") ||
			strings.Contains(string(body), "synthetic-value") {
			t.Error("partial walkthrough lost coverage, overstated the result or included private evidence")
		}
		if tc.publish && (!strings.Contains(a.walks[1], pipelineTitle) || len(a.reviews) != 1 || !strings.Contains(a.reviews[0].Body, "Partial review")) {
			t.Error("missing partial results or inline disclosure")
		}
		if !tc.publish && !strings.Contains(a.walks[1], "No confirmed findings in the verified changes") {
			t.Error("did not distinguish no findings from full verification")
		}
	}
	if tc.number == 0 || usedCLI {
		if out.Memory.Stale != 1 || out.Memory.Active != 1 || (out.Memory.Included == 1) != (targetRef == "main") {
			t.Fatal("the review did not revalidate notes against the current default branch")
		}
	}
	if tc.conclusion != "" && tc.conclusion != "cancelled" {
		want := github.CheckDiscussions
		switch {
		case out.Status == "failed":
			want = github.CheckInterrupted
		case tc.conclusion == "neutral":
			want = github.CheckIncomplete
		case tc.number == 8:
			want = github.CheckRules
		case tc.conclusion == "failure":
			want = github.CheckFinding
		case tc.conclusion == "success":
			want = github.CheckPassed
		case tc.change == "discussions-unavailable":
			want = github.CheckDiscussionAccess
		case tc.gate == "all-strict":
			want = github.CheckStrict
		}
		if out.CheckDecision == nil || out.CheckDecision.Mode != tc.gate || out.CheckDecision.Reason != want || want.Conclusion() != a.finished {
			t.Fatalf("lost the check decision, got %+v for %s / %s", out.CheckDecision, tc.gate, want)
		}
		gate := out.DiscussionGate
		if gate == nil || gate.Unavailable != (tc.change == "discussions-unavailable") {
			t.Fatal("unexpected discussion visibility")
		}
		if tc.publish && (gate.Total != 1 || gate.Open != 1 || gate.MissingReasons != 1) {
			t.Fatal("published thread didn't require a reply and resolution")
		}
		if strings.HasPrefix(tc.change, "old-thread-") && (gate.Total != 1 || gate.Open != 0 || (gate.MissingReasons == 0) != (tc.change == "old-thread-answered")) {
			t.Fatal("did not check the reason for an outdated thread")
		}
	} else if out.CheckDecision != nil {
		t.Fatal("saved a decision without a delivered check")
	}
	if strings.HasSuffix(tc.change, "minority") {
		if out.Unresolved != 1 || len(out.Unconfirmed) != 1 || out.Unconfirmed[0].Confirms != 1 ||
			out.Unconfirmed[0].Evidence == nil || *out.Unconfirmed[0].Evidence != (ConcernEvidence{Required: 2, Kind: "correctness"}) ||
			len(out.Findings) != 0 || strings.Contains(string(public), pipelineTitle) {
			t.Fatal("expected one local-only concern without its text")
		}
	}
	if tc.publish {
		if a.prs < 2 || len(a.reviews) != 1 || out.Posted != 1 || len(out.Findings) != 1 || out.Findings[0].Line != 2 {
			t.Fatalf("expected one confirmed review after a recheck, got %d reviews, %d posted, %d summaries", len(a.reviews), out.Posted, len(out.Findings))
		}
		if len(out.Teams) != 1 || out.Teams[0].Model != harness.Model || out.Teams[0].Usable != 8 || out.Teams[0].Responded != 8 ||
			out.Teams[0].Corroborated != 1 || out.Teams[0].Nominated != 1 || out.Teams[0].InputTokens != 81 || out.Findings[0].Confirms != 8 ||
			!slices.Equal(out.Findings[0].SupportingModels, []string{harness.Model}) {
			t.Error("wrong model attribution in job summary")
		}
		r := a.reviews[0]
		if r.Event != "COMMENT" || r.CommitID != a.head() || len(r.Comments) != 1 {
			t.Fatal("invalid review event or commit")
		}
		item := r.Comments[0]
		if item.Path != "quota.py" || item.Line != 2 || item.Side != "RIGHT" ||
			!strings.Contains(item.Body, "/blob/"+a.head()+"/quota.py#L2") || !strings.Contains(item.Body, pipelineTitle) {
			t.Error("review did not cite the verified changed line")
		}
		if tc.number == 8 {
			if len(out.PolicyFailures) != 1 || out.PolicyFailures[0].Path != "quota.py" || !strings.Contains(a.walks[1], "required project") {
				t.Error("rename counted as new coverage, or the required rule was omitted")
			}
		} else if len(out.PolicyFailures) != 0 {
			t.Error("policy applied to a project without rules")
		}
	} else {
		if len(a.reviews) > 0 || out.Posted != 0 || strings.Contains(strings.Join(a.walks, "\n"), pipelineTitle) {
			t.Error("published evidence from an incomplete or superseded review")
		}
	}
	if tc.number == 9 && (len(out.PolicyFailures) != 0 || len(out.Findings) != 0 || a.prs < 2 ||
		!strings.Contains(a.walks[1], "No confirmed findings")) {
		t.Error("clean PR with a changed test did not satisfy the project policy")
	}
}

func TestRunnerLocalPipeline(t *testing.T) {
	h := buildPipelineHistory(t, true)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})
	for _, tc := range []pipelineCase{
		{"default-map", "high", 0, "", "completed", "", false},
		{"verified", "high", 7, "", "completed", "action_required", true},
		{"same-pr-only", "high", 7, "current-context", "completed", "action_required", true},
		{"merged-pr-context", "high", 7, "merged-context", "completed", "action_required", true},
		{"shifted-merged-pr", "high", 7, "shifted-context", "completed", "action_required", true},
		{"closed-without-reply", "all", 9, "old-thread-unanswered", "completed", "action_required", false},
		{"closed-with-reply", "all", 9, "old-thread-answered", "completed", "success", false},
		{"thread-access-failed", "all", 9, "discussions-unavailable", "completed", "action_required", false},
		{"one-vote-advisory", "all", 7, "minority", "completed", "success", false},
		{"one-vote-thread-blocks", "all", 7, "old-thread-minority", "completed", "action_required", false},
		{"one-vote-strict-first", "all-strict", 7, "old-thread-minority", "completed", "action_required", false},
		{"stricter-project", "all", 7, "", "completed", "failure", true},
		{"policy-needs-new-tests", "high", 8, "", "completed", "failure", true},
		{"follow-up-rename", "high", 8, "follow-up", "completed", "failure", true},
		{"actual-test-change", "all", 9, "", "completed", "success", false},
		{"deleted-last-test", "all", 12, "no-findings", "completed", "success", false},
		{"redacted-with-finding", "all", 13, "", "partial", "failure", true},
		{"redacted-no-findings", "all", 13, "no-findings", "partial", "neutral", false},
		{"one-file-withheld", "all", 10, "no-findings", "partial", "neutral", false},
		{"partial-with-blocking-finding", "all", 10, "", "partial", "failure", true},
		{"deadline-after-finding", "all", 11, "", "partial", "failure", true},
		{"deadline-without-finding", "all", 11, "no-findings", "partial", "neutral", false},
		{"deadline-new-commit", "all", 11, "head-moved", "skipped", "cancelled", false},
		{"deadline-new-policy", "all", 11, "late-policy", "skipped", "cancelled", false},
		{"cancel-during-second-pass", "all", 11, "cancel", "canceled", "cancelled", false},
		{"partial-with-open-thread", "high", 10, "", "partial", "action_required", true},
		{"partial-superseded", "all", 10, "head-moved", "skipped", "cancelled", false},
		{"non-default-target", "off", 7, "release", "completed", "", true},
		{"target-advanced-after-fork", "all", 7, "target-ahead", "completed", "failure", true},
		{"default-advanced-after-fork", "all", 7, "default-ahead", "completed", "failure", true},
		{"target-advanced-during-review", "all", 7, "target-moved-again", "skipped", "cancelled", false},
		{"visibility-changed", "high", 7, "late-public", "skipped", "cancelled", false},
		{"provenance-changed", "high", 7, "late-fork", "skipped", "cancelled", false},
		{"superseded-head", "high", 7, "head-moved", "skipped", "cancelled", false},
		{"superseded-base", "high", 7, "base-moved", "skipped", "cancelled", false},
		{"default-changed-during-fetch", "all", 7, "default-moved", "skipped", "cancelled", false},
		{"policy-change-during-assessment", "all", 7, "late-policy", "skipped", "cancelled", false},
		{"note-revoked-during-assessment", "all", 7, "revoke-note", "skipped", "cancelled", false},
		{"default-changed-after-assessment", "all", 7, "late-default", "skipped", "cancelled", false},
		{"default-renamed-after-assessment", "all", 7, "late-rename", "skipped", "cancelled", false},
		{"unexpected-fetched-head", "all", 7, "wrong-ref", "failed", "neutral", false},
		{"unchanged-line", "high", 7, "invalid-anchor", "partial", "neutral", false},
		{"malformed-worker", "high", 7, "malformed", "failed", "neutral", false},
		{"partial-delivery-retry", "all", 10, "finish-retry", "partial", "failure", true},
		{"completion-denied", "high", 7, "finish-denied", "completed", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := pipelineAPI{t: t, h: h, tc: tc}
			api.run(t, key)
		})
	}
}
