package review

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
)

// Trigger and publication rules never grant direct repository access.
func TestAllLiveReviewsUseEmptyWorkspaces(t *testing.T) {
	t.Parallel()
	h, d, original := evidenceHistory(t)
	for _, tc := range []struct {
		name                                string
		fileOnly, manualOnly, models, panel bool
	}{
		{"private automatic", true, false, false, false},
		{"private panel", true, false, false, true},
		{"private batch", true, false, true, false},
		{"public batch", true, true, true, false},
		{"private fork", true, true, false, false},
		{"private gateway", false, false, false, false},
		{"public gateway blocked", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := original
			out.Restricted = tc.manualOnly
			defaults := Config{FileOnly: tc.fileOnly, Work: t.TempDir(), Panel: tc.panel}
			if tc.models {
				defaults.Models = []string{"heimdallm/example/a"}
			}
			cfg := defaults.forReview(&out)
			if !cfg.suppliedOnly() || cfg.nativeBatch() != tc.models ||
				tc.fileOnly && !cfg.Harness().EvidenceOnly || defaults.suppliedOnly() {
				t.Fatal("reviewer access changed with the approval policy or escaped its job")
			}
			input, err := prepareWorker(t.Context(), cfg, h.origin, "", h.fork, h.head, d, &out)
			if tc.manualOnly && !tc.fileOnly {
				if !errors.Is(err, ErrEvidenceMode) {
					t.Fatal("unauthorized runtime")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(input.parent)
			for _, dir := range []string{input.src, filepath.Join(input.src, ".git")} {
				entries, err := os.ReadDir(dir)
				if err != nil || dir == input.src && (len(entries) != 1 || entries[0].Name() != ".git") ||
					dir != input.src && len(entries) != 0 {
					t.Fatal("worker can see checkout content")
				}
			}
			if !strings.Contains(input.evidence, d.Context) || strings.Contains(input.evidence, "mutable text from") ||
				strings.Contains(input.evidence, original.Memory.Context) == tc.manualOnly ||
				out.Restricted != tc.manualOnly {
				t.Fatal("unexpected review text, memory policy or publication rules")
			}
		})
	}
}

// Exercise the real fetch, object comparison, map and evidence assembly with
// the local-only synthetic transport. No model or provider profile is used.
func TestRestrictedObjectsOnlyCheckout(t *testing.T) {
	h := newPipelineHistory(t)
	h.localFetch(t, t.TempDir())
	pr := github.PullRequest{State: "open", Number: 7}
	pr.Base.Ref, pr.Base.SHA = "main", h.main
	pr.Base.Repo.ID, pr.Base.Repo.FullName = 41, pipelineRepo
	pr.Head.SHA = h.head
	work := t.TempDir()
	parent, err := os.MkdirTemp(work, "job-")
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(parent, "src")
	revision, err := checkout(t.Context(), pipelineToken+"contents", pipelineRepo, "main", h.main, src, &pr)
	if err != nil || revision.mergeBase != h.fork || revision.target != h.main {
		t.Fatal("could not verify the expected common ancestor", err)
	}
	fork := revision.mergeBase
	checkSource := func(dir string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != ".git" || !entries[0].IsDir() {
			t.Fatal("the restricted path materialized working tree files")
		}
	}
	checkSource(src)
	head, err := git(t.Context(), src, "", "rev-parse", "--verify", "HEAD")
	if err != nil || head != h.head {
		t.Fatal("the selected HEAD is unavailable", err)
	}
	if shallow, err := git(t.Context(), src, "", "rev-parse", "--is-shallow-repository"); err != nil || shallow != "false" {
		t.Fatal("PR checkout lost history", err)
	}
	for _, ref := range []string{"HEAD", "refs/remotes/argus/pr", "refs/remotes/argus/base", "refs/remotes/argus/trusted"} {
		if _, err := os.Stat(filepath.Join(src, ".git", "logs", ref)); !os.IsNotExist(err) {
			t.Fatalf("unnecessary reflog for %s: %v", ref, err)
		}
	}
	d, err := changes.Read(t.Context(), src, fork, head)
	if err != nil || d.Partial || d.Truncated || !strings.Contains(d.Context, "+2|    return items > 2") {
		t.Fatal("the object comparison omitted the changed behavior", err)
	}
	mapping, err := codemap.Analyze(t.Context(), codemap.Request{
		Dir: src, CacheDir: t.TempDir(), Installation: 1, RepositoryID: 41, Repo: pipelineRepo,
		Base: h.main, Head: head, MergeBase: fork,
	})
	if err != nil {
		t.Fatal(err)
	}
	outcome := Outcome{Base: h.main, Map: &mapping}
	input, err := prepareWorker(t.Context(), evidenceConfig(work), src, parent, fork, head, d, &outcome)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(input.parent)
	if input.src == src || input.parent == parent || filepath.Dir(input.parent) != work {
		t.Fatal("the worker and verifier share a job")
	}
	checkSource(input.src)
	entries, err := os.ReadDir(filepath.Join(input.src, ".git"))
	if err != nil || len(entries) != 0 {
		t.Fatal("the worker received repository metadata")
	}
	if !strings.Contains(input.evidence, d.Context) || !strings.Contains(input.evidence, "VISIBLE = available(2)") ||
		strings.Contains(input.evidence, "STATUS = available(2)") {
		t.Fatal("the reviewer received missing or mismatched source evidence")
	}
	checkSource(src)
	if after, err := git(t.Context(), src, "", "rev-parse", "--verify", "HEAD"); err != nil || after != head {
		t.Fatal("the verifier lost its original revision")
	}
}

// The PR endpoint can retain the fork while the target branch advances.
// Only the actual common base may stand in for the live tip.
func TestCheckoutReportedFork(t *testing.T) {
	h := newPipelineHistory(t)
	h.localFetch(t, t.TempDir())
	for _, tc := range []struct {
		name, base, head, trust string
		ok                      bool
	}{
		{"reported-tip", h.main, h.head, h.main, true},
		{"reported-fork", h.fork, h.head, h.main, true},
		{"unrelated-base", h.moved, h.head, h.main, false},
		{"wrong-head", h.fork, h.moved, h.main, false},
		{"wrong-default", h.fork, h.head, h.fork, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := github.PullRequest{Number: 7, State: "open"}
			pr.Base.Ref, pr.Base.SHA, pr.Base.Repo.FullName = "main", tc.base, pipelineRepo
			pr.Head.SHA = tc.head
			result, err := checkout(t.Context(), pipelineToken+"contents", pipelineRepo, "main", tc.trust, filepath.Join(t.TempDir(), "tree"), &pr)
			if (err == nil) != tc.ok {
				t.Fatalf("approved base match=%t, checkout error=%v", tc.ok, err)
			}
			if tc.ok && (result.mergeBase != h.fork || result.target != h.main) {
				t.Fatal("review would use the wrong comparison")
			}
		})
	}
}

func TestCheckoutRejectsAmbiguousFork(t *testing.T) {
	h := newPipelineHistory(t)
	local := func(args ...string) string {
		t.Helper()
		value, err := git(t.Context(), h.origin, "", args...)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	merge := func(left, right string) string {
		return local("-c", "user.name=Test", "-c", "user.email=test@example.invalid",
			"commit-tree", left+"^{tree}", "-p", left, "-p", right, "-m", "Combine the two branches")
	}
	// Independent merges of the same two parents have two best common
	// ancestors. Neither parent alone can verify the PR comparison.
	left, right := merge(h.main, h.head), merge(h.head, h.main)
	local("update-ref", "refs/heads/criss-cross", left)
	local("update-ref", "refs/pull/12/head", right)
	bases := strings.Fields(local("merge-base", "--all", left, right))
	if len(bases) != 2 {
		t.Fatal("expected two best common ancestors")
	}
	h.localFetch(t, t.TempDir())
	for _, base := range append(bases, h.fork) {
		pr := github.PullRequest{Number: 12, State: "open"}
		pr.Base.Ref, pr.Base.SHA, pr.Base.Repo.FullName = "criss-cross", base, pipelineRepo
		pr.Head.SHA = right
		_, err := checkout(t.Context(), pipelineToken+"contents", pipelineRepo, "main", h.main, filepath.Join(t.TempDir(), "tree"), &pr)
		if !errors.Is(err, errTargetMismatch) {
			t.Fatal("accepted a non-unique or older base", err)
		}
	}
}
