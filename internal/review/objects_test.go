package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
)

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
	fork, err := checkout(t.Context(), pipelineToken+"contents", pipelineRepo, "main", h.main, src, &pr, true)
	if err != nil || fork != h.fork {
		t.Fatal("could not verify the expected common ancestor", err)
	}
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
