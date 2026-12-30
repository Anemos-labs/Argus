package review

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
)

// The earlier PR was reviewed at line 2. A later commit inserts a
// header. This PR replaces line 4 of the fork at HEAD lines 5 and 6.
func shiftedHistory(t *testing.T) (dir, prior, base, head string) {
	t.Helper()
	const old = "function total(amount) {\nreturn floor(amount)\n}\n"
	_, dir, _, prior = changeHistory(t, map[string]string{"price.ts": old + "// removed legacy marker\n", "fees.ts": "export const fee = 3\n"})
	run := supplyGit(t, "git", dir)
	write := func(body string) {
		pipelineWrite(t, filepath.Join(dir, "price.ts"), body, 0600)
	}
	const header = "// display\n// money\n"
	write(header + old)
	run("commit", "-qam", "Add header")
	base = run("rev-parse", "HEAD")
	write("// current\n" + header + "function total(amount) {\nconst n = amount\nreturn round(n)\n}\n")
	pipelineWrite(t, filepath.Join(dir, "fees.ts"), "export const fee = 5\n", 0600)
	run("commit", "-qam", "Change rounding")
	head = run("rev-parse", "HEAD")
	write("not the reviewed revision\n")
	return
}

func TestShiftedReplyStaysOnMatchingReplacement(t *testing.T) {
	dir, prior, base, head := shiftedHistory(t)
	for _, restricted := range []bool{false, true} {
		job, old, repo, gh := oldDiscount(19, restricted)
		old.Head, gh.source.Head.SHA, gh.decision.OriginalCommit = prior, prior, prior
		out := Outcome{BaseRef: "main", Base: base, Head: head, Restricted: restricted}
		x := editIndex(job, &out, []PriorReview{old, old})
		d, err := changes.ReadReviewEdits(t.Context(), dir, base, head, x.replaced)
		if err != nil || !d.InventoryComplete || x.order[0].baseLine != 0 {
			t.Fatal("premature shifted match", err)
		}
		cfg := Config{FileOnly: true, DiscussionContext: true, MergedDiscussions: true}
		cfg.readDecisions = func(context.Context, string, int) ([]github.ReviewDecision, error) { return nil, nil }
		cfg.readMerged = func(ctx context.Context, paths map[string]bool) (mergedResult, error) {
			x.followShifts(ctx, dir, base, paths)
			return x.lookup(ctx, gh, repo, paths)
		}
		cfg = cfg.forReview(&out)
		cfg.live.scope(d, d.Pieces)
		if err := cfg.live.loadDecisions(t.Context(), cfg, job, d); err != nil {
			t.Fatal(err)
		}
		if x.order[0].baseLine != 4 || x.order[0].span != [2]int{5, 6} || !slices.Equal(gh.checks, []int{19}) || !slices.Equal(gh.reads, []int{19}) {
			t.Fatal("did not recheck the original discussion exactly once")
		}
		for range 2 {
			for _, part := range d.Pieces {
				text, err := cfg.buildEvidence(t.Context(), dir, base, head, part, &out)
				included := part.Files[0].Path == "price.ts"
				if err != nil || strings.Contains(text, gh.decision.Reply) != included || strings.Contains(text, `"mergedBaseLine":4`) != included ||
					strings.Contains(text, `"mergedBaseLine":2`) || strings.Contains(text, "removed legacy marker") || strings.Contains(text, prior) || strings.Contains(text, old.Anchors[0].Key) {
					t.Fatal("incorrect context", err)
				}
			}
		}
		other := changes.Diff{Files: []changes.File{{Path: "price.ts", Lines: [][2]int{{1, 1}}}}}
		if text, _ := cfg.live.decisionContext(other, decisionBytes); text != "" {
			t.Fatal("shifted reply escaped its hunk")
		}
		s := out.Sources
		if s == nil || s.ShiftedDecisions != 1 || s.MergedDecisions != 1 || s.Decisions != 0 || s.PriorPRsChecked != 1 || s.ShiftLimited {
			t.Fatalf("counts %+v", s)
		}
		data, err := json.Marshal(out)
		if err != nil || strings.Contains(string(data), gh.decision.Reply) || strings.Contains(string(data), prior) || strings.Contains(string(data), old.Anchors[0].Key) {
			t.Fatal("retained historical material")
		}
	}
}

type earlierSources map[int]*earlierGitHub

func (sources earlierSources) ReadPR(ctx context.Context, repo string, n int) (*github.PullRequest, error) {
	return sources[n].ReadPR(ctx, repo, n)
}
func (sources earlierSources) ReviewDecisions(ctx context.Context, repo string, n int) ([]github.ReviewDecision, error) {
	return sources[n].ReviewDecisions(ctx, repo, n)
}

func TestShiftedAndDirectRepliesMustAgreeOnCurrentBaseLine(t *testing.T) {
	dir, prior, base, head := shiftedHistory(t)
	for _, agree := range []bool{false, true} {
		job, old, repo, first := oldDiscount(17, false)
		old.Head, first.source.Head.SHA, first.decision.OriginalCommit = prior, prior, prior
		_, direct, _, second := oldDiscount(18, false)
		direct.Head, second.source.Head.SHA, second.decision.OriginalCommit = base, base, base
		direct.Anchors[0].Line, second.decision.Line, second.decision.OriginalLine = 4, 4, 4
		if !agree {
			first.decision.Reply = "Intentional: Always round away from the buyer."
		}
		x := editIndex(job, &Outcome{BaseRef: "main"}, []PriorReview{old, direct})
		d, err := changes.ReadReviewEdits(t.Context(), dir, base, head, x.replaced)
		if err != nil || !d.InventoryComplete {
			t.Fatal(err)
		}
		allowed := map[string]bool{"price.ts": true}
		x.followShifts(t.Context(), dir, base, allowed)
		result, err := x.lookup(t.Context(), earlierSources{17: first, 18: second}, repo, allowed)
		if err != nil || result.checked != 2 || len(first.reads) != 1 || len(second.reads) != 1 || len(result.replies) > 1 || (len(result.replies) == 1) != agree {
			t.Fatal("wrong conflict outcome", err)
		}
		if agree && result.replies[0].decision.Root != 118 {
			t.Fatal("lost original direct match")
		}
	}
}

func TestShiftedRepliesRecheckIdentityBeforeEveryRead(t *testing.T) {
	dir, prior, base, head := shiftedHistory(t)
	for _, tc := range []struct {
		name          string
		checks, reads int
	}{
		{"wrong anchor", 0, 0}, {"filtered", 0, 0}, {"missing commit", 0, 0},
		{"wrong merged revision", 1, 0}, {"thread moved", 1, 1}, {"outdated", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job, old, repo, gh := oldDiscount(17, false)
			old.Head, gh.source.Head.SHA, gh.decision.OriginalCommit = prior, prior, prior
			allowed := map[string]bool{"price.ts": true}
			switch tc.name {
			case "wrong anchor":
				old.Anchors[0].Key = strings.Repeat("d", 32)
			case "filtered":
				delete(allowed, "price.ts")
			case "missing commit":
				old.Head = strings.Repeat("e", 40)
			case "wrong merged revision":
				gh.source.Head.SHA = base
			case "thread moved":
				gh.decision.Line = 4
			case "outdated":
				gh.decision.Outdated = true
			}
			x := editIndex(job, &Outcome{BaseRef: "main"}, []PriorReview{old})
			d, err := changes.ReadReviewEdits(t.Context(), dir, base, head, x.replaced)
			if err != nil || !d.InventoryComplete {
				t.Fatal(err)
			}
			x.followShifts(t.Context(), dir, base, allowed)
			result, err := x.lookup(t.Context(), gh, repo, allowed)
			if err != nil || result.checked != tc.checks || len(gh.reads) != tc.reads || len(result.replies) != 0 || result.shiftLimited != (tc.name == "missing commit") {
				t.Fatal("prior checks", result.checked, "discussion reads", len(gh.reads), "limited", result.shiftLimited, err)
			}
		})
	}
}

func TestShiftTrackingCannotDisplaceDirectDiscussions(t *testing.T) {
	dir, prior, base, head := shiftedHistory(t)
	job, old, repo, first := oldDiscount(17, false)
	old.Head, first.source.Head.SHA, first.decision.OriginalCommit = prior, prior, prior
	var reviews []PriorReview
	for range shiftAnchorLimit + 1 {
		reviews = append(reviews, old)
	}
	sources := earlierSources{17: first}
	for _, n := range []int{20, 19, 18} {
		_, direct, _, gh := oldDiscount(n, false)
		direct.Head, gh.source.Head.SHA, gh.decision.OriginalCommit = base, base, base
		direct.Anchors[0].Line, gh.decision.OriginalLine, gh.decision.Line = 4, 4, 4
		sources[n] = gh
		reviews = append(reviews, direct)
	}
	x := editIndex(job, &Outcome{BaseRef: "main"}, reviews)
	d, err := changes.ReadReviewEdits(t.Context(), dir, base, head, x.replaced)
	if err != nil || !d.InventoryComplete {
		t.Fatal(err)
	}
	allowed := map[string]bool{"price.ts": true}
	x.followShifts(t.Context(), dir, base, allowed)
	result, err := x.lookup(t.Context(), sources, repo, allowed)
	if err != nil || !result.limited || !result.shiftLimited || result.checked != priorPullLimit || len(result.replies) != 1 ||
		result.replies[0].decision.Root != 120 || len(first.checks) > 0 || len(first.reads) > 0 || x.order[shiftAnchorLimit].baseLine != 0 {
		t.Fatal("an optional shifted match displaced a direct reply or exceeded a limit", err)
	}
}

func TestShiftLocationLimitStillPermitsExactMatches(t *testing.T) {
	job, old, _, _ := oldDiscount(3, false)
	x := editIndex(job, &Outcome{BaseRef: "main"}, []PriorReview{old})
	for n := range shiftLocationLimit {
		x.replaced(changes.Position{Path: "price.ts", Line: 3 + n}, "irrelevant", [2]int{2, 3})
	}
	x.replaced(changes.Position{Path: "price.ts", Line: 2}, "return floor(amount)", [2]int{1, 1})
	if x.order[0].baseLine != 2 || x.order[0].span != [2]int{1, 1} || len(x.edits["price.ts"]) != shiftLocationLimit || !x.shiftLimited {
		t.Fatal("line tracking budget changed direct match eligibility")
	}
}
