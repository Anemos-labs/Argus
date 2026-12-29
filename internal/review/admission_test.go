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

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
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

func supplyGit(t *testing.T, git, dir string) func(...string) string {
	t.Helper()
	return func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = dir
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALLOW_PROTOCOL=", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		b, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
}

func TestSupplyChainRequiresIndependentConfirmation(t *testing.T) {
	h := newPipelineHistory(t)
	run := supplyGit(t, h.git, h.origin)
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
		if !r.requirements(t.Context(), h.origin, base, j, &out) || out.SupplyReviewed != "" || len(out.SupplyChecks) != 0 {
			t.Fatal("a run ID alone was accepted")
		}
		check("action_required")
		j.Approval.SupplyChecks = policy.SupplyChecklist(out.SupplyChain)
		j.Approval.BaseRef = "release"
		if !r.requirements(t.Context(), h.origin, base, j, &out) {
			t.Fatal("unreadable change")
		}
		check("action_required")
		j.Approval.BaseRef = "main"
		if !r.requirements(t.Context(), h.origin, base, j, &out) || out.SupplyReviewed != "independent-run" ||
			!slices.Equal(out.SupplyChecks, j.Approval.SupplyChecks) {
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

func TestGitlinkAdmissionRequiresCurrentManualVerification(t *testing.T) {
	const name = "runtime/engine.go"
	dir := t.TempDir()
	run := supplyGit(t, "git", dir)
	run("init", "-q", "--template=")
	// Only synthetic index metadata is available. The external commits
	// themselves do not exist in this repository.
	tree := func() string {
		return run("commit-tree", run("write-tree", "--missing-ok"), "-m", "Synthetic tree")
	}
	empty := tree()
	run("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("a", 40)+","+name)
	first := tree()
	run("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("b", 40)+","+name)
	current := tree()
	mapping, err := codemap.Analyze(t.Context(), codemap.Request{
		Dir: dir, CacheDir: t.TempDir(), Installation: 1, RepositoryID: 2,
		Repo: "fixture/gitlink", Base: first, Head: current,
	})
	if err != nil || mapping.Files != 0 || mapping.Parsed != 0 || mapping.HeadParsed != 0 ||
		len(mapping.Links) > 0 || !mapping.Partial || mapping.Skipped == 0 {
		t.Fatalf("external contents counted as mapped: %v %+v", err, mapping)
	}
	diff, err := changes.Read(t.Context(), dir, first, current)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := (Config{}).buildEvidence(t.Context(), dir, first, current, diff, &Outcome{Base: first, Map: &mapping})
	if err != nil || !strings.Contains(evidence, "External contents were not inspected") {
		t.Fatalf("restricted prompt omitted pointer-only scope: %v", err)
	}
	const checked = `{"checked":["runtime/engine.go"],"findings":[]}`
	answers := map[string]string{"main": checked, "a": checked, "b": checked}
	r := Runner{}
	for _, restricted := range []bool{false, true} {
		rep, err := assemble(Config{Team: 2, Depth: "standard", Restricted: restricted}, first, current, diff, answers)
		if err != nil || !complete(rep) || rep.Counts.Lines != 0 {
			t.Fatalf("metadata-only coverage: %v", err)
		}
		for _, revs := range [][2]string{{empty, first}, {first, current}, {current, empty}} {
			base, head := revs[0], revs[1]
			out := Outcome{Head: head, Base: base, BaseRef: "main", Status: "completed", Restricted: restricted}
			a := &webhook.Approval{Head: head, Base: base, BaseRef: "main", Restricted: restricted}
			job := webhook.Job{Reason: "manual", Head: head, Approval: a}
			check := func(want string) {
				t.Helper()
				if !r.requirements(t.Context(), dir, base, job, &out) || len(out.SupplyChain) != 1 ||
					out.SupplyChain[0].Path != name || !strings.Contains(out.SupplyChain[0].Reason, "were not inspected") ||
					out.Dependencies != nil || out.supplyPending() != (want == "action_required") {
					t.Fatal("missing independent verification for custom gitlink path")
				}
				for _, mode := range []string{"all", "high"} {
					if got, msg := gateResult(mode, out); got != want || strings.Contains(msg, name) {
						t.Fatalf("unexpected %s gate: %s", mode, got)
					}
				}
			}
			check("action_required")
			a.SupplyRun = "verified-run"
			check("action_required")
			a.SupplyChecks = policy.SupplyChecklist(out.SupplyChain)
			a.BaseRef = "release"
			check("action_required")
			a.BaseRef = "main"
			check("success")
			job.Reason = "synchronize"
			check("action_required")
		}
	}
	// A pointer beside an unsupported type is still a manual check, but
	// the incomplete review can never consume an operator attestation.
	blob := run("hash-object", "-w", "--stdin")
	run("update-index", "--add", "--cacheinfo", "120000,"+blob+","+name)
	head := tree()
	out := Outcome{Head: head, Base: current, BaseRef: "main", Status: "partial"}
	job := webhook.Job{Reason: "manual", Head: head, Approval: &webhook.Approval{
		Head: head, Base: current, BaseRef: "main", SupplyRun: "verified-run",
		SupplyChecks: policy.SupplyChecklist(policy.SupplyChainWithGitlinks(nil, []string{name})),
	}}
	if r.requirements(t.Context(), dir, current, job, &out) || !out.supplyPending() || out.SupplyReviewed != "" || len(out.SupplyChecks) != 0 {
		t.Fatal("manual verification hid incomplete source coverage")
	}
	if got, _ := gateResult("high", out); got != "action_required" {
		t.Fatal("partial gitlink transition passed the gate")
	}
	run("update-index", "--force-remove", "--", name)
	run("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("c", 40)+",hidden\nname")
	out = Outcome{Head: tree(), Base: empty, BaseRef: "main", Status: "partial"}
	job = webhook.Job{Reason: "manual", Head: out.Head, Approval: &webhook.Approval{
		Head: out.Head, Base: empty, BaseRef: "main", SupplyRun: "verified-run",
		SupplyChecks: policy.SupplyChecklist(policy.SupplyChainWithGitlinks(nil, []string{""})),
	}}
	if r.requirements(t.Context(), dir, empty, job, &out) || !out.supplyPending() || len(out.SupplyChain) != 1 ||
		out.SupplyChain[0].Path != "" || !strings.Contains(out.SupplyChain[0].Reason, "were not inspected") {
		t.Fatal("unsafe path leaked or omitted gitlink skipped mandatory verification")
	}
}
