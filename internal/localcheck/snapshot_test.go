package localcheck

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

type repo struct {
	git
	t *testing.T
}

func newRepo(t *testing.T) repo {
	r := repo{git{dir: t.TempDir()}, t}
	r.cmd("init", "-q", "--template=", "-b", "main")
	return r
}

func (r repo) cmd(cmd ...string) string {
	r.t.Helper()
	out, err := r.run(r.t.Context(), nil, metaLimit, cmd...)
	if err != nil {
		r.t.Fatal(cmd, err)
	}
	return strings.TrimSuffix(string(out), "\n")
}

func (r repo) write(path, body string) {
	r.t.Helper()
	name := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0600); err != nil {
		r.t.Fatal(err)
	}
}
func (r repo) save() {
	r.t.Helper()
	r.cmd("add", "--all")
	r.cmd("commit", "-qm", "Example change")
}
func (r repo) compare(scope Scope, ref string) (snapshot, changes.Diff) {
	r.t.Helper()
	s, err := capture(r.t.Context(), Request{Dir: r.dir, Scope: scope, Ref: ref}, r.t.TempDir())
	if err != nil {
		r.t.Fatalf("scope %s: %v", scope, err)
	}
	d, err := changes.ReadReview(r.t.Context(), s.private.dir, s.base, s.target)
	if err != nil {
		r.t.Fatal(err)
	}
	return s, d
}
func requirePaths(t *testing.T, d changes.Diff, want ...string) {
	t.Helper()
	var got []string
	for _, f := range d.Files {
		got = append(got, f.Path)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatal("paths", got, "expected", want)
	}
}

func TestCaptureSeparatesIndexAndWorktree(t *testing.T) {
	r := newRepo(t)
	r.write("src/count.ts", "export const count = 1;\n")
	r.write("gone.go", "package old\n")
	r.save()
	r.write("src/count.ts", "export const count = 2;\n")
	r.write("-a [draft].go", "package draft\n")
	r.cmd("add", "--", "src/count.ts", "-a [draft].go")
	r.cmd("rm", "-q", "gone.go")
	r.write("gone.go", "This is now untracked.\n")
	r.write("src/count.ts", "export const count = 3;\n")
	r.write("new.ts", "export const price = 6;\n")
	r.cmd("add", "-N", "new.ts")
	r.write("untracked.txt", "This must not participate.\n")
	index := filepath.Join(r.dir, ".git", "index")
	old, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	head := r.cmd("rev-parse", "HEAD")
	objects := r.cmd("count-objects", "-v")
	staged, first := r.compare(Staged, "")
	requirePaths(t, first, "-a [draft].go", "src/count.ts", "gone.go")
	if !strings.Contains(first.Context, "count = 2") || strings.Contains(first.Context, "count = 3") {
		t.Fatal("staged content")
	}
	pending, next := r.compare(Unstaged, "")
	requirePaths(t, next, "src/count.ts", "new.ts")
	if !strings.Contains(next.Context, "count = 2") || !strings.Contains(next.Context, "count = 3") || strings.Contains(next.Context, "count = 1") {
		t.Fatal("unstaged content")
	}
	all, both := r.compare(Tracked, "")
	requirePaths(t, both, "-a [draft].go", "src/count.ts", "new.ts", "gone.go")
	if !strings.Contains(both.Context, "count = 1") || !strings.Contains(both.Context, "count = 3") || strings.Contains(both.Context, "now untracked") {
		t.Fatal("combined content")
	}
	if staged.after != pending.before || pending.after != all.after || staged.before != all.before {
		t.Fatal("tree mismatch")
	}
	after, err := os.ReadFile(index)
	if err != nil || !bytes.Equal(old, after) || head != r.cmd("rev-parse", "HEAD") || objects != r.cmd("count-objects", "-v") {
		t.Fatal("modified the checkout, index or original object store")
	}
}

func TestCaptureFirstCommitAndMergeBase(t *testing.T) {
	r := newRepo(t)
	r.write("file.txt", "Initial\n")
	r.cmd("add", "file.txt")
	for _, scope := range []Scope{Staged, Tracked} {
		first, d := r.compare(scope, "")
		if first.head != "" {
			t.Fatal("invented HEAD")
		}
		requirePaths(t, d, "file.txt")
	}
	r.save()
	fork := r.cmd("rev-parse", "HEAD")
	r.cmd("switch", "-qc", "topic")
	r.write("topic.ts", "export const example = true;\n")
	r.save()
	r.cmd("switch", "-q", "main")
	r.write("upstream.ts", "export const other = 1;\n")
	r.save()
	r.cmd("switch", "-q", "topic")
	r.write("file.txt", "Staged only\n")
	r.cmd("add", "file.txt")
	r.write("topic.ts", "Unstaged only\n")
	s, d := r.compare(Base, "main")
	if s.base != fork || strings.Contains(d.Context, "Unstaged") {
		t.Fatal("incorrect fork")
	}
	requirePaths(t, d, "topic.ts")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.private.run(ctx, nil, 12, "version")
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTrackedFiltersAndSparseEntriesKeepStagedObjects(t *testing.T) {
	r := newRepo(t)
	r.write(".gitattributes", "*.asset filter=artwork\n")
	r.write("sample.asset", "A small pointer\n")
	r.write("skipped.go", "package example\n")
	r.write("other.go", "package example\n")
	r.save()
	r.cmd("update-index", "--skip-worktree", "skipped.go")
	r.cmd("config", "filter.artwork.required", "true")
	r.cmd("config", "filter.artwork.clean", "false")
	if err := os.Remove(filepath.Join(r.dir, "skipped.go")); err != nil {
		t.Fatal(err)
	}
	r.write("sample.asset", "Full working bytes\n")
	p := r.report(Tracked)
	if p.Filtered != 1 || !p.Gaps || p.Review != nil || len(p.Changes) > 0 {
		t.Fatal("did not distinguish custom filters", p)
	}
	r.write("other.go", "package example\nvar Count = 2\n")
	p = r.report(Unstaged)
	if p.Filtered != 1 || !p.Gaps || len(p.Changes) != 1 || p.Changes[0].Path != "other.go" {
		t.Fatal("misreported tracked changes", p)
	}
	p = r.report(Staged)
	if p.Filtered != 0 || p.Gaps || p.Review != nil {
		t.Fatal("filtered workspace influenced staged scope")
	}
}

func TestSelectedCommitsIgnoreCheckout(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			r := repo{git{dir: t.TempDir()}, t}
			r.cmd("init", "-q", "--template=", "--object-format="+format, "-b", "main")
			r.write("amount.ts", "export const amount = 1\n")
			r.write("cart.ts", "import {amount} from './amount'\nexport const total = amount\n")
			r.write("cart.test.ts", "import './cart'\n")
			r.save()
			common := r.cmd("rev-parse", "HEAD")
			r.cmd("switch", "-c", "topic")
			r.write("amount.ts", "export const amount = 2\n")
			r.save()
			tip := r.cmd("rev-parse", "HEAD")
			r.cmd("switch", "main")
			r.cmd("rm", "cart.test.ts")
			r.write("base-only.ts", "export const n = 0\n")
			r.save()
			base := r.cmd("rev-parse", "HEAD")
			r.write("staged.ts", "export const n = 3\n")
			r.cmd("add", "staged.ts")
			r.write("amount.ts", "export const amount = 9\n")
			r.write("local.ts", "export const local = true\n")
			read := func() string {
				return r.cmd("symbolic-ref", "HEAD") + r.cmd("rev-parse", "HEAD") +
					r.cmd("ls-files", "--stage") + r.cmd("diff", "--binary") + r.cmd("status", "--porcelain")
			}
			before := read()
			for _, scope := range []Scope{Base, Scan} {
				for _, only := range []bool{false, true} {
					v, err := Run(t.Context(), Request{Dir: r.dir, Scope: scope, Ref: base, Head: strings.ToUpper(tip), TestsOnly: only})
					if err != nil || v.Head != tip || v.BaseCommit != base || v.MergeBase != common || v.Gaps ||
						v.BeforeTree != r.cmd("rev-parse", common+"^{tree}") || v.AfterTree != r.cmd("rev-parse", tip+"^{tree}") {
						t.Fatalf("wrong comparison in %s: %v", scope, err)
					}
					if scope == Base && (len(v.Changes) != 1 || v.Changes[0].Path != "amount.ts" || v.Changes[0].TestDistance != 2) {
						t.Fatal("missed the selected test chain or included unrelated edits")
					}
					if scope == Scan && (v.Comparison == nil || v.Map == nil || v.Map.Tests != 1) {
						t.Fatal("branch scan used files from the checkout")
					}
				}
			}
			if v, err := Run(t.Context(), Request{Dir: r.dir, Scope: Scan, Head: tip}); err != nil || v.Head != tip ||
				v.BaseCommit != "" || v.MergeBase != "" || v.Comparison != nil || v.Map.Tests != 1 {
				t.Fatal("standalone scan did not use the selected commit", err)
			}
			if read() != before {
				t.Fatal("a read-only check changed the branch, index or working files")
			}
		})
	}
}

func TestSelectedHeadRequiresExactCommit(t *testing.T) {
	r := newRepo(t)
	r.write("app.py", "price = 4\n")
	r.save()
	sha := r.cmd("rev-parse", "HEAD")
	r.cmd("tag", "-a", "alias", "-m", "sample")
	tag := r.cmd("rev-parse", "alias")
	for _, s := range []string{"HEAD", "main", sha[:8], sha + "^", sha + "\n", "--help", strings.Repeat("0", 40),
		strings.Repeat("a", 40), strings.Repeat("g", 40), r.cmd("rev-parse", "HEAD^{tree}"), tag} {
		for _, scope := range []Scope{Base, Scan} {
			_, err := Run(t.Context(), Request{Dir: r.dir, Scope: scope, Ref: "main", Head: s})
			if !errors.Is(err, errHead) {
				t.Fatalf("invalid head selected a revision in %s: %v", scope, err)
			}
		}
	}
	for _, scope := range []Scope{Tracked, Staged, Unstaged, FollowUp} {
		if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: scope, Head: sha}); !errors.Is(err, errHead) {
			t.Fatal("overrode another change scope", err)
		}
	}
	if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: Base, Head: sha, Ref: tag}); !errors.Is(err, errRef) {
		t.Fatal("silently peeled a tag supplied as a base commit")
	}
}

func TestCommitComparisonExplainsMissingHistory(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write("app.py", "subtotal = 1\n")
	r.save()
	base := r.cmd("rev-parse", "HEAD")
	r.write("app.py", "subtotal = 2\n")
	r.save()
	head := r.cmd("rev-parse", "HEAD")
	// Keep both commits locally but stop parent walks at the tip.
	r.write(".git/shallow", head+"\n")
	for _, scope := range []Scope{Base, Scan} {
		req := Request{Dir: r.dir, Scope: scope, Ref: base, Head: head}
		if _, err := Run(t.Context(), req); !errors.Is(err, errShallow) {
			t.Fatal(scope, err)
		}
		req.Ref = "missing"
		if _, err := Run(t.Context(), req); !errors.Is(err, errRef) {
			t.Fatal(scope, err)
		}
	}
	if err := os.Remove(filepath.Join(r.dir, ".git/shallow")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: Base, Ref: base, Head: head}); err != nil {
		t.Fatal(err)
	}
	r.cmd("checkout", "--orphan", "separate")
	r.write("app.py", "subtotal = 3\n")
	r.save()
	if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: Base, Ref: base}); !errors.Is(err, errHistory) {
		t.Fatal(err)
	}
}

func TestLinkedWorktreeAndNonDefaultObjectFormat(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			r := repo{git{dir: t.TempDir()}, t}
			r.cmd("init", "-q", "--template=", "--object-format="+format, "-b", "main")
			r.write("src/a.py", "a = 2\n")
			r.save()
			linked := filepath.Join(t.TempDir(), "topic worktree")
			r.cmd("worktree", "add", "-q", "--detach", linked, "HEAD")
			w := repo{git{dir: linked}, t}
			w.write("src/a.py", "a = 4\n")
			w.cmd("add", "src/a.py")
			nested := repo{git{dir: filepath.Join(linked, "src")}, t}
			for _, scope := range []Scope{Tracked, Staged} {
				state := nested.report(scope)
				if state.Gaps || len(state.Changes) != 1 || state.Changes[0].Path != "src/a.py" || (len(state.Head) == 64) != (format == "sha256") {
					t.Fatal("lost worktree change", state)
				}
			}
			if state := r.report(Tracked); state.Review != nil || state.Gaps {
				t.Fatal("a linked worktree changed the primary")
			}
		})
	}
}

func TestCaptureUnmergedIndexIsIneligible(t *testing.T) {
	r := newRepo(t)
	r.write("change.py", "a = 3\n")
	r.save()
	r.cmd("switch", "-qc", "other")
	r.write("change.py", "a = 4\n")
	r.save()
	r.cmd("switch", "-q", "main")
	r.write("change.py", "a = 5\n")
	r.save()
	if _, err := r.run(t.Context(), nil, 4096, "merge", "other"); err == nil {
		t.Fatal("expected a merge conflict")
	}
	for _, scope := range []Scope{Staged, Unstaged, Tracked} {
		if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: scope}); !errors.Is(err, errIndex) {
			t.Errorf("conflicted %s tree accepted or misdiagnosed: %v", scope, err)
		}
	}
	if p := r.report(Scan); p.Map == nil || len(p.Files) != 1 {
		t.Fatal("index conflict prevented HEAD-only scan")
	}
}

func TestSymlinkHasAReasonAndNoTargetContent(t *testing.T) {
	r := newRepo(t)
	r.write("value.ts", "export const value = 1;\n")
	r.save()
	if err := os.Symlink("missing", filepath.Join(r.dir, "symlink.ts")); err != nil {
		t.Skip("symlinks unavailable")
	}
	r.cmd("add", "symlink.ts")
	for _, scope := range []Scope{Tracked, Staged} {
		result := r.report(scope)
		p := result.Review
		if !result.Gaps || p == nil || p.InventoryComplete || p.ParallelPasses > 0 || p.StandardPasses > 0 || len(p.Omissions) != 1 ||
			p.Omissions[0].Path != "symlink.ts" || p.Omissions[0].Reason != "unsupported" {
			t.Fatal("no omission reason", scope, p)
		}
	}
}
