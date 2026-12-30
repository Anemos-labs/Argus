// Package publishproof replays generated changes through the public review
// and queue APIs. All HTTP requests terminate in a recording RoundTripper.
package publishproof

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

const (
	repository = "synthetic/palettes"
	path       = "palette.py"
	title      = "Minimum palette length is excluded"
	claim      = "A three-color palette qualified before but the new comparison excludes the minimum."
	marker     = "synthetic-worker-input-only"
)

type history struct {
	base, head, supply string
	key                []byte
}

func write(t *testing.T, name, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func generate(t *testing.T) history {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = repo
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALLOW_PROTOCOL=file",
			"GIT_AUTHOR_NAME=Fixture", "GIT_COMMITTER_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
			"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z"}
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("synthetic git %s failed: %v", args[0], err)
		}
		return strings.TrimSpace(string(b))
	}
	commit := func(name, text string) string {
		write(t, filepath.Join(repo, name), text, 0600)
		run("add", "--", name)
		run("commit", "-qm", "Change "+name)
		return run("rev-parse", "HEAD")
	}
	run("init", "-q", "--template=", "--initial-branch=main")
	h := history{base: commit(path, "def valid(colors):\n    return colors >= 3\n")}
	run("checkout", "-q", "--detach", h.base)
	h.head = commit(path, "def valid(colors):\n    return colors > 3\n")
	h.supply = commit("package.json", "{\"dependencies\":{\"synthetic-paint\":\"1.0.0\"}}\n")
	run("update-ref", "refs/pull/7/head", h.head)
	run("update-ref", "refs/pull/8/head", h.supply)

	// Accept one exact synthetic fetch destination. File-only transport is
	// also enforced by Git, even if production fetch arguments change.
	bin := t.TempDir()
	shim := `#!/bin/sh
set -eu
export GIT_ALLOW_PROTOCOL=file
fetch=0
local=0
for arg in "$@"; do
    shift
    case "$arg" in
        fetch) fetch=1 ;;
        https://github.com/synthetic/palettes.git) local=1; arg=` + quoted("file://"+repo) + ` ;;
        *://*) exit 44 ;;
    esac
    set -- "$@" "$arg"
done
test "$fetch" = "$local"
exec ` + quoted(git) + ` "$@"
`
	write(t, filepath.Join(bin, "git"), shim, 0700)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("DOCKER_HOST", "")

	// NewApp signs synthetic requests with this ephemeral key. No existing
	// configuration, account, model, repository or credential is used.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	h.key = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return h
}

// The fixture only emits ordinary stream events. The real assembler decides
// whether the finding has a quorum, a valid changed line and full coverage.
type ballots struct {
	severity string
	split    bool
	partial  bool
}

func (b ballots) script(t *testing.T, supply bool) string {
	t.Helper()
	var out strings.Builder
	out.WriteString(`#!/bin/sh
set -eu
test "$1" = run
test "$2" = --json
test -d .git
test "$(find . -mindepth 1 -print)" = './.git'
test "$SLEIPNIR_HOME" = "$HOME/state"
grep -F '+2|    return colors > 3' >/dev/null || exit 46
cat <<'SYNTHETIC'
`)
	emit := func(e map[string]any) {
		if err := json.NewEncoder(&out).Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	checked := []string{path}
	if supply && !b.partial {
		checked = append(checked, "package.json")
	}
	usage := map[string]int{"input_tokens": 17, "output_tokens": 8}
	for i := range 9 {
		agent := fmt.Sprintf("reader-%d", i)
		if i == 8 {
			agent = "main"
		}
		findings := []any{}
		if b.severity != "" && (!b.split || i == 0 || agent == "main") {
			findings = append(findings, map[string]any{"path": path, "line": 2, "severity": b.severity,
				"category": "correctness", "claim": claim, "title": title, "fix": "Restore the inclusive comparison."})
		}
		answer, err := json.Marshal(map[string]any{"checked": checked, "findings": findings})
		if err != nil {
			t.Fatal(err)
		}
		emit(map[string]any{"type": "thinking", "agent": agent, "text": marker})
		emit(map[string]any{"type": "text", "agent": agent, "text": string(answer)})
		emit(map[string]any{"type": "response", "agent": agent, "usage": usage, "stop": "end_turn"})
	}
	emit(map[string]any{"type": "result", "steps": 2, "usage": usage, "stop": "end_turn", "error": "", "plan": true, "list_usd": 0.1, "cost_usd": 0})
	return out.String() + "SYNTHETIC\n"
}

type trial struct {
	api    *recorder
	runner *review.Runner
	job    webhook.Job
}

func (h history) trial(t *testing.T, supply bool, answers ballots) trial {
	t.Helper()
	repo := github.Repository{ID: 11, FullName: repository, Private: true, DefaultBranch: "main"}
	pr := github.PullRequest{Number: 7, State: "open", AuthorAssociation: "MEMBER", User: github.User{ID: 31, Login: "painter", Type: "User"}}
	pr.Base.Ref, pr.Base.SHA = "main", h.base
	pr.Base.Repo.FullName, pr.Base.Repo.ID, pr.Base.Repo.Private = repository, repo.ID, true
	pr.Head.Ref, pr.Head.SHA, pr.Head.Repo = "palette", h.head, pr.Base.Repo
	if supply {
		pr.Number, pr.Head.SHA = 8, h.supply
	}
	api := &recorder{t: t, repo: repo, pr: pr, base: h.base, head: pr.Head.SHA}
	app, err := github.NewApp(17, h.key, "https://fixture.invalid")
	if err != nil {
		t.Fatal(err)
	}
	app.HTTP = &http.Client{Transport: api}
	login := t.TempDir()
	if os.Chmod(login, 0700) != nil {
		t.Fatal("cannot prepare synthetic home")
	}
	cfg := review.Config{Work: t.TempDir(), CacheDir: t.TempDir(), Gate: "high", Team: 8, Depth: "standard",
		Timeout: 20 * time.Second, Bot: "argus", Budget: 1, Sleipnir: filepath.Join(t.TempDir(), "fake-review"), ChatGPTFile: filepath.Join(login, "chatgpt.json")}
	write(t, cfg.ChatGPTFile, "synthetic", 0600)
	write(t, cfg.Sleipnir, answers.script(t, supply), 0700)
	t.Cleanup(func() {
		if files, err := os.ReadDir(cfg.Work); err != nil || len(files) != 0 {
			t.Error("review left a workspace or session behind")
		}
	})
	runner := &review.Runner{App: app, Cfg: cfg, Progress: func(out review.Outcome) {
		if len(out.Findings) != 0 || out.Memory.Context != "" || out.SupplyReviewed != "" || len(out.SupplyChecks) != 0 {
			t.Error("findings, memory or verification reached progress before completion")
		}
	}}
	job := webhook.Job{Installation: 9, RepositoryID: repo.ID, Repo: repository, Number: pr.Number, Head: pr.Head.SHA, Reason: "opened"}
	return trial{api, runner, job}
}

func (f *trial) approve(restricted bool, prior string) {
	f.job.Reason = "manual"
	f.job.Approval = &webhook.Approval{Base: f.api.base, BaseRef: "main", Head: f.api.head, Restricted: restricted, SupplyRun: prior}
	if prior != "" {
		f.job.Approval.SupplyChecks = policy.SupplyChecklist(policy.SupplyChain([]string{"package.json"}))
	}
}
