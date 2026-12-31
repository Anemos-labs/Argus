package review

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/briefing"
	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/webhook"
)

func TestMissingGitObjectOnlySkipsAffectedReviewPaths(t *testing.T) {
	t.Parallel()
	for _, side := range []string{"base", "head"} {
		t.Run(side, func(t *testing.T) {
			dir := t.TempDir()
			git := supplyGit(t, "git", dir)
			git("init", "-q", "--template=")
			add := func(name, body string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			add("broken.ts", "export const x=1")
			add("ok.ts", "export const y=1")
			git("add", ".")
			git("commit", "-m", "base")
			base := git("rev-parse", "HEAD")
			add("broken.ts", "export const x=2")
			add("ok.ts", "export const y=2")
			git("commit", "-am", "head")
			head := git("rev-parse", "HEAD")
			rev := head
			if side == "base" {
				rev = base
			}
			id := git("rev-parse", rev+":broken.ts")
			file := filepath.Join(dir, ".git", "objects", id[:2], id[2:])
			if err := os.Rename(file, file+".held"); err != nil {
				t.Fatal(err)
			}

			ctx := t.Context()
			req := codemap.Request{Dir: dir, CacheDir: t.TempDir(), Installation: 1, RepositoryID: 2, Repo: "o/r", Base: base, Head: head}
			m, err := codemap.Analyze(ctx, req)
			if err != nil || !m.Partial || m.Skipped != 1 || m.HeadParsed < 1 {
				t.Fatalf("map %+v, error %v", m, err)
			}
			if side == "base" {
				scan := req
				scan.Head = ""
				if _, err := codemap.Analyze(ctx, scan); err == nil {
					t.Fatal("saved or reused a base with a missing object")
				}
			} else {
				lib, err := briefing.OpenLibrary(ctx, dir, head, nil, nil)
				if err != nil || lib.Len() != 1 || !lib.Limited() || lib.Missing() != 1 {
					t.Fatal("missing related source", err)
				}
			}
			if _, err := changes.Read(ctx, dir, base, head); err == nil {
				t.Fatal("standalone read accepted a missing object")
			}
			d, err := changes.ReadReview(ctx, dir, base, head)
			if err != nil || !d.CanPlanReview() || d.InventoryComplete || len(d.Pieces) != 1 || d.Pieces[0].Files[0].Path != "ok.ts" {
				t.Fatal("expected to keep only the readable assignment", err)
			}
			c := ReviewCoverage{Paths: 2}
			c.recordInputs(d)
			if c.Excluded != 1 || c.Missing != 1 || !slices.Equal(c.Omissions, []ReviewOmission{{Path: "broken.ts", Reason: "missing"}}) ||
				!strings.Contains(c.inputNotice(), "Git could not return the contents of 1 file.") {
				t.Fatal(c)
			}
			if err := os.Rename(file+".held", file); err != nil {
				t.Fatal(err)
			}
			if m, err = codemap.Analyze(ctx, req); err != nil || m.Partial || m.Skipped != 0 {
				t.Fatal("missing object persisted after a retry", err)
			}
		})
	}
}

func TestReviewAroundFileLimits(t *testing.T) {
	t.Parallel()
	// The PR and the target branch both descend from fork. The removed
	// file only belongs to fork, and an over-limit caller remains at HEAD.
	dir, fork, head, tip := replayHistoryWithTarget(t,
		replaySnapshot{"old.ts": strings.Repeat("x", 2<<20+1), "value.ts": "export const sum=1\n"},
		replaySnapshot{"value.ts": "export const sum=2\n", "caller.ts": "import {sum} from './value'; void sum\n// uniqueLargeCaller\n" + strings.Repeat("\n", 400001), "asset.bin": "a\x00b"},
		replaySnapshot{"value.ts": "export const sum=1\n", "later.ts": "export const other=1\n"})
	d, err := changes.ReadReview(t.Context(), dir, fork, head)
	if err != nil || d.InventoryComplete || len(d.Pieces) != 1 || !d.CanPlanReview() {
		t.Fatal(err)
	}
	cfg := evidenceConfig(t.TempDir())
	cfg.Rules = []policy.Rule{{Name: "Need test", When: "old.ts", Require: "caller.ts"}}
	rn := Runner{Cfg: cfg}
	out := Outcome{Base: tip, Head: head, Status: "partial", Restricted: true}
	if !rn.checkRequirements(t.Context(), dir, fork, &out, d) || len(out.PolicyFailures) != 1 {
		t.Fatal("an unread trigger was ignored or an unread companion satisfied it")
	}
	calls := 0
	report, err := rn.reviewPasses(t.Context(), dir, t.TempDir(), fork, webhook.Job{Number: 3}, d, &out, func(string) {},
		func(ctx context.Context, c Config, src, _, base, revision, _ string, part *Outcome, input *changes.Diff) (*Report, harness.Stats, error) {
			calls++
			if len(input.Files) != 1 || input.Files[0].Path != "value.ts" || !input.InventoryComplete || input.Partial || input.Truncated {
				t.Fatal("review received an incomplete assignment")
			}
			for _, p := range []string{"old.ts", "caller.ts", "asset.bin"} {
				if !c.live.excluded[p] {
					t.Fatal("omitted file still eligible for optional context", p)
				}
			}
			packet, err := c.buildEvidence(ctx, src, base, revision, *input, part)
			if err != nil || !strings.Contains(packet, "export const sum=2") || strings.Contains(packet, "uniqueLargeCaller") {
				t.Fatal("unexpected worker input", err)
			}
			return &Report{Base: base, Commit: revision, Phase: "done", Counts: Counts{Files: 1, Shards: 1, Mapped: 1, Hunted: 1}}, harness.Stats{Workers: 2}, nil
		})
	c := out.Coverage
	if err != nil || calls != 1 || report == nil || complete(report) || report.Phase != "partial" || c.Verified != 1 || c.Paths != 4 ||
		c.Excluded != 2 || c.OverLimit != 2 || c.Binary != 1 || c.Completed != 1 || c.Stop != "" {
		t.Fatal("lost verified path", err, c)
	}
	if !slices.Equal(c.Omissions, []ReviewOmission{{Path: "asset.bin", Reason: "binary"}, {Path: "caller.ts", Reason: "lines"}, {Path: "old.ts", Reason: "size", Source: fork}}) {
		t.Fatal(c.Omissions)
	}
	if result, _ := gateResult("all", out); result != "failure" {
		t.Fatal("lost an independent policy result")
	}
	out.PolicyFailures = nil
	for _, mode := range []string{"summary", "findings"} {
		body, _, _, err := GitHubReportBody("example/repo", 3, out, mode)
		if err != nil || !strings.Contains(body, "1 of 4 changed paths verified") || !strings.Contains(body, "2 files exceeded a review limit.") ||
			strings.Contains(body, "old.ts") || strings.Contains(body, "caller.ts") {
			t.Fatal("incorrect report", mode, err)
		}
	}
	if result, text := gateResult("all", out); result != "neutral" || strings.Contains(text, "2 files") {
		t.Fatal("restricted check", result, text)
	}
	out.Restricted = false
	if result, text := gateResult("all", out); result != "neutral" || !strings.Contains(text, "2 files exceeded") || strings.Contains(text, "old.ts") {
		t.Fatal(result, text)
	}
}

func TestNoReadablePathStillExplainsTheGap(t *testing.T) {
	dir, base, head := replayHistory(t, replaySnapshot{"gone.ts": strings.Repeat("x", 2<<20+1)}, replaySnapshot{})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	rn := Runner{Cfg: evidenceConfig(t.TempDir())}
	out := Outcome{Head: head, Base: base, Status: "partial", Restricted: true}
	if err != nil || !rn.checkRequirements(t.Context(), dir, base, &out, d) {
		t.Fatal("no inventory", err)
	}
	report, err := rn.reviewPasses(t.Context(), dir, "", base, webhook.Job{Number: 5}, d, &out, nil, nil)
	if err != nil || report != nil || out.Coverage.Started != 0 || out.Coverage.OverLimit != 1 || !strings.Contains(out.Coverage.description(), "1 file exceeded") {
		t.Fatal(err, out.Coverage)
	}
}

func TestMandatoryWideRowCanBorrowExcerptSpace(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("abc ", 6750)
	dir, base, head := replayHistory(t, replaySnapshot{
		"anchor.go": "removed()\n" + long + "\n",
		"update.go": "old()\n",
		"source.go": "call()\n",
	}, replaySnapshot{
		"anchor.go": long + "\n",
		"update.go": long + "\nnew()\n",
		"source.go": "call()\n",
		"third.go":  "changed()\n",
		"twice.go":  long + "\n" + long + "\n",
		"over.go":   strings.Repeat("x", changes.MaxExpandedBytes) + "\n",
		"hidden.go": "const " + "token" + " = sample;\n" + long + "\n",
	})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	out := Outcome{Base: base, Head: head}
	cfg := Config{FileOnly: true, Models: []string{"heimdallm/example/a"}}.forReview(&out)
	passes, c := planPasses(d, batchPathBytes)
	if c.OverLimit != 2 || c.Excluded != 3 || c.ContextTrimmed != 2 || len(passes) != 3 {
		t.Fatalf("unexpected coverage %+v", c)
	}
	cfg.live.scope(d, passes)
	seen := map[string]bool{}
	for _, p := range passes {
		if len(p.Files) != 1 {
			t.Fatal("combined extended allowance")
		}
		f := p.Files[0]
		if f.Path == "third.go" && !p.WideChange() {
			continue
		}
		text, ok := p.Quote(f.Path, 1)
		if !ok || text != long || len(p.Context) <= maxEvidenceDiff || len(p.Context) > changes.MaxExpandedBytes ||
			!p.WideChange() || !p.OmitExcerpts || !strings.Contains(p.Context, long) || p.Truncated {
			t.Fatal("line was altered", f.Path)
		}
		if _, ok := findingQuote(p, f.Path, 1); ok {
			t.Fatal("expanded finding quote")
		}
		if f.Path == "update.go" && (!strings.Contains(p.Context, "-1|old()") || !strings.Contains(p.Context, "+2|new()")) {
			t.Fatal("lost other rows")
		}
		if f.Path == "anchor.go" && (!strings.Contains(p.Context, "-1|removed()") || !strings.Contains(p.Context, " 1|"+long)) {
			t.Fatal("lost deletion")
		}
		evidence, err := cfg.prepareEvidence(t.Context(), dir, base, head, p, &out, &searchRoom{})
		if err != nil || len(evidence) > maxEvidenceSource || !strings.Contains(evidence, p.Context) || cfg.live.library.Contains(f.Path) {
			t.Fatal("lost evidence or scope", err)
		}
		seen[f.Path] = true
		p.Context += " "
		if _, err := cfg.prepareEvidence(t.Context(), dir, base, head, p, &out, nil); err != ErrEvidenceDiff {
			t.Fatal("accepted altered evidence")
		}
	}
	if !seen["anchor.go"] || !seen["update.go"] {
		t.Fatal(seen)
	}
}

func TestLongRowOnlySkipsFilesThatRequireIt(t *testing.T) {
	const width = changes.MaxExpandedBytes + 1
	large := strings.Repeat("x", width)
	dir, base, head := replayHistory(t, replaySnapshot{
		"optional.go": large + "\nold()\n",
		"anchor.go":   "removed()\n" + large + "\n",
	}, replaySnapshot{
		"optional.go": large + "\ncurrent()\n",
		"anchor.go":   large + "\n",
		"changed.go":  large + "\n",
	})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || !d.InventoryComplete || !d.Truncated {
		t.Fatal("expected a clipped preview", err)
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 1 || c.Excluded != 2 || c.ContextTrimmed != 1 || c.OverLimit != 2 || len(c.Omissions) != 2 {
		t.Fatal("incorrect gap attribution", c)
	}
	for _, o := range c.Omissions {
		if o.Reason != "wide" || o.Path == "optional.go" {
			t.Fatal(o)
		}
	}
	p := passes[0]
	v, ok := p.Quote("optional.go", 2)
	if !p.OmitExcerpts || p.Truncated || !ok || v != "current()" || !strings.Contains(p.Context, "+2|current()") ||
		!strings.Contains(p.Context, "-2|old()") || strings.Contains(p.Context, "xxxxx") {
		t.Fatal("lost or shortened mandatory evidence")
	}
}

func TestDesktopFilesExplainOnlyMatchingBinaryGaps(t *testing.T) {
	d := changes.Diff{InventoryComplete: true, BinaryFiles: 2, Files: []changes.File{
		{Path: "code.go"}, {Path: "assets/.DS_Store", Omission: "binary"}, {Path: "Thumbs.db", Omission: "binary"},
	}}
	_, c := planPasses(d, batchPathBytes)
	c.Verified = 1
	if c.DesktopFiles != 2 || c.Binary != 2 || !c.desktopOnly() || len(c.Omissions) != 2 ||
		c.Omissions[0].Cause != "finder" || c.Omissions[1].Cause != "thumbnails" {
		t.Fatal("desktop file was counted as reviewed or missing", c)
	}
	out := savedReportExample()
	out.Coverage = &c
	body, _, _, err := GitHubReportBody("o/r", 3, out, "summary")
	if err != nil || !strings.Contains(body, "2 binary files that look like desktop metadata") ||
		strings.Contains(body, ".DS_Store") || strings.Contains(body, "assets") || strings.Contains(body, "unverified") ||
		!strings.Contains(body, "whether these files belong") || out.coverageNotice() != "Partial review." {
		t.Fatal("unexpected report or restricted check", err)
	}
	out.Restricted = false
	if !strings.Contains(out.coverageNotice(), "desktop metadata") || strings.Contains(out.coverageNotice(), "could not verify") {
		t.Fatal("misleading check")
	}
	for _, v := range []ReviewCoverage{
		{Paths: 3, Verified: 1, Binary: 2, DesktopFiles: 1},
		{Paths: 3, Verified: 1, Binary: 1, DesktopFiles: 1, Excluded: 1},
		{Paths: 3, Verified: 1, Binary: 2, DesktopFiles: 2, Stop: reviewTimeLimit},
	} {
		if v.desktopOnly() {
			t.Fatal("misstated gaps", v)
		}
	}
	out.Restricted = true
	c.DesktopFiles++
	if _, _, _, err = GitHubReportBody("o/r", 3, out, "summary"); err == nil {
		t.Fatal("invalid binary counts accepted")
	}
	d.Files[1].Omission = "missing"
	d.Files[2].Path = "a/not.Thumbs.db"
	d.BinaryFiles = 1
	_, c = planPasses(d, batchPathBytes)
	if c.DesktopFiles != 0 || c.Missing != 1 || c.Binary != 1 || len(c.Omissions) != 2 || c.Omissions[0].Cause != "" || c.Omissions[1].Cause != "" {
		t.Fatal("filename influenced the review", c)
	}
}

func TestBinaryPreviewsNeedVisualReview(t *testing.T) {
	t.Parallel()
	d := changes.Diff{InventoryComplete: true, BinaryFiles: 2, Files: []changes.File{
		{Path: "code.go"}, {Path: "artwork/card.JPG", Omission: "binary"}, {Path: "artwork/pages.Pdf", Omission: "binary"},
	}}
	_, c := planPasses(d, batchPathBytes)
	c.Verified = 1
	if c.PreviewFiles != 2 || c.Binary != 2 || !c.previewOnly() || c.localGaps() || len(c.Omissions) != 2 ||
		c.Omissions[0].Cause != "image" || c.Omissions[1].Cause != "pdf" {
		t.Fatal("incorrect credit for a skipped file", c)
	}
	out := savedReportExample()
	out.Coverage = &c
	body, _, _, err := GitHubReportBody("o/r", 3, out, "summary")
	if err != nil || !strings.Contains(body, "2 binary files. Their names suggest images or PDFs") ||
		!strings.Contains(body, "previews in Files changed") || strings.Contains(body, "artwork") ||
		strings.Contains(body, "unverified") || out.coverageNotice() != "Partial review." {
		t.Fatal("incorrect statement about visual review", err)
	}
	out.Restricted = false
	if !strings.Contains(out.coverageNotice(), "skipped 2 binary files") || strings.Contains(out.coverageNotice(), "could not verify") {
		t.Fatal("misleading check")
	}
	for _, v := range []ReviewCoverage{
		{Paths: 3, Verified: 1, Binary: 2, PreviewFiles: 1, DesktopFiles: 1},
		{Paths: 3, Verified: 1, Binary: 1, PreviewFiles: 1, Excluded: 1},
		{Paths: 3, Verified: 1, Binary: 2, PreviewFiles: 2, Stop: reviewTimeLimit},
		{Paths: 3, Verified: 1, Binary: 1, PreviewFiles: 1, Rejected: 1},
	} {
		if v.knownBinaries() || !v.localGaps() {
			t.Fatal("hid a mixed or incomplete review", v)
		}
	}
	out.Restricted = true
	c.DesktopFiles = 1
	if _, _, _, err := GitHubReportBody("o/r", 3, out, "summary"); err == nil {
		t.Fatal("overlapping categories accepted")
	}
	d.Files[1].Omission = "missing"
	d.BinaryFiles = 1
	d.Files[2].Path = "name.pdf.data"
	_, c = planPasses(d, batchPathBytes)
	if c.PreviewFiles != 0 || c.Missing != 1 || c.Binary != 1 {
		t.Fatal("used a name in place of the skip reason", c)
	}
}
