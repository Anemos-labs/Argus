package review

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestRevisionApproval(t *testing.T) {
	repo := github.Repository{ID: 41, FullName: pipelineRepo, Private: true}
	pr := github.PullRequest{State: "open", Number: 7, User: github.User{ID: 42, Type: "User", Login: "dev"}, AuthorAssociation: "MEMBER"}
	pr.Base.Ref, pr.Base.SHA = "main", strings.Repeat("a", 40)
	pr.Base.Repo.ID, pr.Base.Repo.FullName = repo.ID, repo.FullName
	pr.Head.SHA, pr.Head.Repo = strings.Repeat("b", 40), pr.Base.Repo
	j := webhook.Job{Repo: repo.FullName, RepositoryID: repo.ID, Number: pr.Number, Reason: "synchronize", Head: pr.Head.SHA}
	for _, reason := range []string{"synchronize", "opened", "reopened", "ready_for_review", "command", "manual", "other"} {
		x := j
		x.Reason, x.CommentID = reason, 1
		if admitted(x, &pr, &repo, false) != (reason != "manual" && reason != "other") {
			t.Errorf("unexpected admission of %s", reason)
		}
		x.Head = strings.Repeat("d", 40)
		if admitted(x, &pr, &repo, true) {
			t.Errorf("changed revision accepted for %s", reason)
		}
	}
	for _, kind := range []string{"public", "fork", "bot", "unverified", "private"} {
		t.Run(kind, func(t *testing.T) {
			r, p, x := repo, pr, j
			restricted := kind != "private"
			switch kind {
			case "public":
				r.Private = false
			case "fork":
				p.Head.Repo.ID++
			case "bot":
				p.User = github.User{ID: 23, Login: "dependabot[bot]", Type: "Bot"}
			case "unverified":
				p.AuthorAssociation = ""
			}
			if admitted(x, &p, &r, true) == restricted {
				t.Fatal("automatic review ignored provenance")
			}
			x.Reason, x.CommentID, x.Head = "command", 42, ""
			if admitted(x, &p, &r, true) == restricted {
				t.Fatal("comment ignored provenance")
			}
			a := webhook.Approval{Head: p.Head.SHA, Base: p.Base.SHA, BaseRef: p.Base.Ref, Restricted: restricted}
			x.Approval = &a
			if admitted(x, &p, &r, true) {
				t.Fatal("event assumed an operator approval")
			}
			x.Reason, x.Head = "manual", p.Head.SHA
			if !admitted(x, &p, &r, true) || admitted(x, &p, &r, false) == restricted {
				t.Fatal("wrong worker mode")
			}
			for _, change := range []func(*webhook.Approval){
				func(a *webhook.Approval) { a.Head = p.Base.SHA },
				func(a *webhook.Approval) { a.Base = p.Head.SHA },
				func(a *webhook.Approval) { a.BaseRef = "release" },
				func(a *webhook.Approval) { a.Restricted = !a.Restricted },
			} {
				b := a
				change(&b)
				x.Approval = &b
				if admitted(x, &p, &r, true) {
					t.Fatal("stale or mismatched approval")
				}
			}
		})
	}
}

// No checkout, publication, check, clone token or model call is needed to
// refuse a command, webhook or manual request for an ineligible revision.
func TestRefusedBeforeWriteOrCheckout(t *testing.T) {
	h := newPipelineHistory(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	for _, kind := range []string{"public", "bot", "fork", "missing-confirmation", "wrong-head", "wrong-mode"} {
		t.Run(kind, func(t *testing.T) {
			a := &pipelineAPI{t: t, h: h, tc: pipelineCase{number: 7, change: kind}}
			server := httptest.NewServer(a)
			defer server.Close()
			app, err := github.NewApp(3, keyPEM, server.URL)
			if err != nil {
				t.Fatal(err)
			}
			app.HTTP = server.Client()
			work := t.TempDir()
			r := Runner{App: app, Cfg: Config{Work: work, Gate: "all", Timeout: 10 * time.Second}}
			j := webhook.Job{Installation: 9, RepositoryID: 41, Repo: pipelineRepo, Number: 7, Head: h.head, Reason: "opened"}
			switch kind {
			case "missing-confirmation":
				j.Reason = "manual"
			case "bot":
				j.Reason, j.CommentID, j.Head = "command", 42, ""
			case "wrong-head":
				j.Head = h.clean
			case "wrong-mode":
				j.Reason = "manual"
				j.Approval = &webhook.Approval{Base: h.main, BaseRef: "main", Head: h.head, Restricted: true}
			}
			out := r.Run(t.Context(), j)
			a.mu.Lock()
			defer a.mu.Unlock()
			files, err := os.ReadDir(work)
			if err != nil || len(files) != 0 || !slices.Equal(a.scopes, []string{"inbox"}) || a.prs != 1 ||
				a.branches != 0 || len(a.walks)+len(a.reviews) != 0 || a.checkHead != "" || out.Workers != 0 ||
				out.Status != "skipped" || out.Restricted != (kind != "missing-confirmation" && kind != "wrong-head") {
				t.Fatalf("rejected lifecycle %s scopes %v", out.Status, a.scopes)
			}
		})
	}
}

func TestSupplyChainRequiresIndependentConfirmation(t *testing.T) {
	h := newPipelineHistory(t)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), h.git, append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = h.origin
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALLOW_PROTOCOL=file", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		b, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	pipelineWrite(t, filepath.Join(h.origin, "package.json"), "{\"dependencies\":{\"example\":\"1.2.3\"}}\n", 0600)
	run("add", "package.json")
	run("commit", "-qm", "Prepare package input")
	prior := run("rev-parse", "HEAD")
	run("mv", "package.json", "moved.txt")
	run("commit", "-qm", "Move package input")
	after := run("rev-parse", "HEAD")

	for _, pair := range [][2]string{{h.main, prior}, {prior, after}} {
		base, head := pair[0], pair[1]
		r := Runner{}
		out := Outcome{Head: head, Base: base, BaseRef: "main", Status: "completed"}
		j := webhook.Job{Reason: "synchronize", Head: head}
		if !r.requirements(t.Context(), h.origin, base, j, &out) || !out.supplyPending() || len(out.SupplyChain) != 1 || out.SupplyChain[0].Path != "package.json" {
			t.Fatal("missing built-in supply rule for add or rename")
		}
		if out.Dependencies == nil || out.Dependencies.Partial || out.Dependencies.Total != 1 || len(out.Dependencies.Changes) != 1 {
			t.Fatal("missing version change evidence")
		}
		change := out.Dependencies.Changes[0]
		if change.Package != "example" || (head == prior && (change.After != "1.2.3" || change.Before != "")) ||
			(head == after && (change.Before != "1.2.3" || change.After != "")) {
			t.Fatal("version evidence did not match the exact commits")
		}
		check := func(want string) {
			t.Helper()
			if got, text := gateResult("high", out); got != want || strings.Contains(text, "package.json") || strings.Contains(text, "independent-run") {
				t.Fatalf("unexpected result %s or private details", got)
			}
		}
		check("action_required")
		j.Approval = &webhook.Approval{Head: head, Base: base, BaseRef: "main", SupplyRun: "independent-run"}
		if !r.requirements(t.Context(), h.origin, base, j, &out) {
			t.Fatal("unreadable change")
		}
		check("action_required")
		j.Reason = "manual"
		j.Approval.BaseRef = "release"
		if !r.requirements(t.Context(), h.origin, base, j, &out) {
			t.Fatal("unreadable change")
		}
		check("action_required")
		j.Approval.BaseRef = "main"
		if !r.requirements(t.Context(), h.origin, base, j, &out) || out.SupplyReviewed != "independent-run" {
			t.Fatal("missing attestation")
		}
		check("success")
		out.PolicyFailures = []policy.Failure{{Name: "Other requirement"}}
		check("failure")
		out.PolicyFailures = nil
		out.Restricted = true
		out.Findings = []Summary{{Severity: "high", Title: "Private"}}
		check("failure")
		out.Status = "partial"
		check("action_required")
	}
}
