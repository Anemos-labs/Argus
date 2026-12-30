package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

type earlierGitHub struct {
	source        *github.PullRequest
	decision      github.ReviewDecision
	replies       map[int]string
	checks, reads []int
}

func (c *earlierGitHub) ReadPR(ctx context.Context, repo string, number int) (*github.PullRequest, error) {
	c.checks = append(c.checks, number)
	p := *c.source
	p.Number = number
	return &p, nil
}
func (c *earlierGitHub) ReviewDecisions(ctx context.Context, repo string, number int) ([]github.ReviewDecision, error) {
	c.reads = append(c.reads, number)
	row := c.decision
	row.Root = int64(number + 100)
	if reply := c.replies[number]; reply != "" {
		row.Reply = reply
	}
	return []github.ReviewDecision{row}, nil
}

// Use a full earlier report and the normal summary writer so a change in
// the private anchor format also exercises reuse.
func oldDiscount(number int, restricted bool) (webhook.Job, PriorReview, *github.Repository, *earlierGitHub) {
	j, earlier, f := summaryExample()
	j.Number = number
	earlier.Restricted = restricted
	f.Title = "Totals lose precision"
	f.Anchor = &Cite{File: "price.ts", Line: 2, Quote: "return floor(amount)"}
	earlier.recordSummaries(j, []Finding{f}, 0)
	a := earlier.Findings[0]
	old := PriorReview{Number: number, Head: earlier.Head, Base: earlier.Base, BaseRef: earlier.BaseRef, Restricted: restricted,
		Anchors: []PriorAnchor{{Path: a.Path, Line: a.Line, Title: a.Title, Category: a.Category, Key: a.AnchorKey}}}
	repo := &github.Repository{ID: j.RepositoryID, FullName: j.Repo, Private: !restricted, DefaultBranch: "main"}
	merged := true
	pr := &github.PullRequest{State: "closed", Merged: &merged, AuthorAssociation: "MEMBER", User: github.User{ID: 55, Login: "alex", Type: "User"}}
	pr.Head.SHA, pr.Base.Ref = earlier.Head, earlier.BaseRef
	for _, ref := range []*github.Ref{&pr.Head, &pr.Base} {
		ref.Repo.ID, ref.Repo.FullName, ref.Repo.Private = repo.ID, repo.FullName, repo.Private
	}
	gh := &earlierGitHub{source: pr, decision: github.ReviewDecision{
		Path: a.Path, Line: a.Line, Title: a.Title, Reply: "Intentional: Round every order toward the buyer.",
		OriginalLine: a.Line, OriginalCommit: earlier.Head,
	}}
	j.Number = 99
	return j, old, repo, gh
}

func TestMergedDiscussionsMatchTheEditedBaseAndOnlyTheAssignedEvidence(t *testing.T) {
	_, dir, _, base := changeHistory(t, map[string]string{
		"price.ts": "function total(amount) {\nreturn floor(amount)\n}\n",
		"fees.ts":  "export const fee = 3\n",
	})
	g := supplyGit(t, "git", dir)
	pipelineWrite(t, filepath.Join(dir, "price.ts"), "// payment\nfunction total(amount) {\nconst n = amount\nreturn round(n)\n}\n", 0600)
	pipelineWrite(t, filepath.Join(dir, "fees.ts"), "export const fee = 5\n", 0600)
	g("commit", "-qam", "Revise rounding")
	head := g("rev-parse", "HEAD")
	for _, restricted := range []bool{false, true} {
		t.Run(fmt.Sprint("restricted-", restricted), func(t *testing.T) {
			j, old, repo, gh := oldDiscount(18, restricted)
			out := Outcome{BaseRef: "main", Base: base, Head: head, Restricted: restricted}
			x := editIndex(j, &out, []PriorReview{old, old})
			diff, err := changes.ReadReviewEdits(t.Context(), dir, base, head, x.replaced)
			if err != nil || !diff.InventoryComplete || x.order[0].span != [2]int{3, 4} {
				t.Fatal("lost the base line or HEAD range", err)
			}
			cfg := Config{FileOnly: true, DiscussionContext: true, MergedDiscussions: true}
			var currentDeadline int64
			cfg.readDecisions = func(ctx context.Context, repo string, num int) ([]github.ReviewDecision, error) {
				deadline, _ := ctx.Deadline()
				currentDeadline = deadline.UnixNano()
				return []github.ReviewDecision{{Root: 100, Path: "price.ts", Line: 1, Reply: "Fixed: Tax is calculated separately."}}, nil
			}
			cfg.readMerged = func(ctx context.Context, paths map[string]bool) (mergedResult, error) {
				deadline, ok := ctx.Deadline()
				if !ok || deadline.UnixNano() != currentDeadline {
					t.Fatal("extra lookup deadline")
				}
				return x.lookup(ctx, gh, repo, paths)
			}
			cfg = cfg.forReview(&out)
			r := cfg.live
			r.scope(diff, diff.Pieces)
			for range 2 {
				if err := r.loadDecisions(t.Context(), cfg, j, diff); err != nil {
					t.Fatal(err)
				}
				for _, piece := range diff.Pieces {
					text, err := cfg.buildEvidence(t.Context(), dir, base, head, piece, &out)
					price := piece.Files[0].Path == "price.ts"
					if err != nil || !strings.Contains(text, piece.Context) || strings.Contains(text, old.Anchors[0].Key) ||
						strings.Contains(text, gh.decision.Reply) != price || strings.Contains(text, "Tax is calculated separately") != price ||
						strings.Contains(text, "\"mergedBaseLine\":2") != price || strings.Contains(text, old.Head) {
						t.Fatal("unexpected context in", piece.Files[0].Path, err)
					}
				}
			}
			if !slices.Equal(gh.checks, []int{18}) || !slices.Equal(gh.reads, gh.checks) {
				t.Fatal("repeated reads", gh.checks, gh.reads)
			}
			if s := out.Sources; s == nil || !s.MergedEnabled || s.PriorPRsChecked != 1 || s.MergedDecisions != 1 || s.Decisions != 1 || s.MergedUnavailable {
				t.Fatal("incorrect or double counted sources", s)
			}
			other := changes.Diff{Files: []changes.File{{Path: "price.ts", Lines: [][2]int{{1, 1}}}}}
			text, _ := r.decisionContext(other, decisionBytes)
			if strings.Contains(text, gh.decision.Reply) || !strings.Contains(text, "Tax is calculated separately") || !strings.HasPrefix(text, decisionGuide) {
				t.Fatal("crossed assignments")
			}
			// Exactly enough room for the current reply. An older match in
			// this batch cannot displace it or change how it is described.
			if tight, ids := r.decisionContext(diff, len(text)); tight != text || !slices.Equal(ids, []int64{100}) {
				t.Fatal("displaced current decision under budget pressure")
			}
			payload, _ := json.Marshal(out)
			for _, s := range []string{old.Anchors[0].Key, old.Head, gh.decision.Title, gh.decision.Reply, "Tax is calculated separately"} {
				if strings.Contains(string(payload), s) {
					t.Fatal("retained historical evidence")
				}
			}
		})
	}
}

func TestMergedDiscussionFailuresNeverFallBackToAnotherPR(t *testing.T) {
	d, _, _, head := changeHistory(t, map[string]string{"price.ts": "export const total = 4\n"})
	for _, failure := range []error{errors.New("transport failed"), errDiscussionRevision, context.DeadlineExceeded} {
		j, _, _, gh := oldDiscount(12, true)
		cfg := Config{DiscussionContext: true, MergedDiscussions: true}
		out := Outcome{Head: head, Restricted: true}
		cfg.readDecisions = func(context.Context, string, int) ([]github.ReviewDecision, error) {
			return []github.ReviewDecision{{Root: 1, Path: "price.ts", Reply: "Fixed: The API validates this type."}}, nil
		}
		cfg.readMerged = func(context.Context, map[string]bool) (mergedResult, error) {
			gh.decision.Root = 2
			return mergedResult{checked: 1, replies: []mergedReply{{gh.decision, [2]int{1, 1}}}}, failure
		}
		r := cfg.forReview(&out).live
		r.scope(d, d.Pieces)
		err := r.loadDecisions(t.Context(), cfg, j, d)
		if failure == errDiscussionRevision {
			if !errors.Is(err, errDiscussionRevision) {
				t.Fatal("stale revision accepted", err)
			}
		} else if err != nil || !r.counts.MergedUnavailable || len(r.decisions) != 1 || r.decisions[0].root != 1 || r.counts.DiscussionUnavailable {
			t.Fatal("kept a partial response or lost current-PR context", err)
		}
	}
}

func TestEarlierPRRequiresAnExactAnchorAndCurrentResolvedThread(t *testing.T) {
	for _, tc := range []struct {
		name          string
		checks, reads int
		edit          func(*webhook.Job, *PriorReview, *earlierGitHub)
	}{
		{"same PR", 0, 0, func(j *webhook.Job, p *PriorReview, _ *earlierGitHub) { p.Number = j.Number }},
		{"another installation", 0, 0, func(j *webhook.Job, _ *PriorReview, _ *earlierGitHub) { j.Installation++ }},
		{"other repository", 0, 0, func(j *webhook.Job, _ *PriorReview, _ *earlierGitHub) { j.RepositoryID++ }},
		{"another base branch", 0, 0, func(_ *webhook.Job, p *PriorReview, _ *earlierGitHub) { p.BaseRef = "next" }},
		{"other policy", 0, 0, func(_ *webhook.Job, p *PriorReview, _ *earlierGitHub) { p.Restricted = true }},
		{"same path other line", 0, 0, func(_ *webhook.Job, p *PriorReview, _ *earlierGitHub) { p.Anchors[0].Line++ }},
		{"same line different code", 0, 0, func(_ *webhook.Job, p *PriorReview, _ *earlierGitHub) { p.Anchors[0].Key = strings.Repeat("f", 32) }},
		{"still open", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.State = "open" }},
		{"closed without merging", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { *c.source.Merged = false }},
		{"unknown merge status", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.Merged = nil }},
		{"different repository", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.Base.Repo.ID++ }},
		{"target changed", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.Base.Ref = "next" }},
		{"visibility changed", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.Base.Repo.Private = false }},
		{"different head", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.Head.SHA = strings.Repeat("e", 40) }},
		{"different origin", 1, 0, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.source.Head.Repo.ID++ }},
		{"outdated", 1, 1, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.decision.Outdated = true }},
		{"moved reply", 1, 1, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.decision.OriginalLine++ }},
		{"moved thread", 1, 1, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.decision.Line++ }},
		{"other file", 1, 1, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.decision.Path = "fee.ts" }},
		{"other finding", 1, 1, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.decision.Title = "Different title" }},
		{"missing original", 1, 1, func(_ *webhook.Job, _ *PriorReview, c *earlierGitHub) { c.decision.OriginalCommit = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j, prior, repo, client := oldDiscount(3, false)
			tc.edit(&j, &prior, client)
			index := editIndex(j, &Outcome{BaseRef: "main"}, []PriorReview{prior})
			index.replaced(changes.Position{Path: "price.ts", Line: 2}, "return floor(amount)", [2]int{1, 2})
			result, err := index.lookup(t.Context(), client, repo, map[string]bool{"price.ts": true})
			if err != nil || result.checked != tc.checks || len(client.reads) != tc.reads || len(result.replies) > 0 {
				t.Fatal("unexpected reads or reuse", result.checked, len(client.reads), len(result.replies), err)
			}
		})
	}
}

func TestOlderLookupIsBoundedBeforeNetworkAccess(t *testing.T) {
	j, _, repo, client := oldDiscount(5, false)
	var previous []PriorReview
	for _, n := range []int{6, 6, 5, 3, 2, 1} {
		_, p, _, _ := oldDiscount(n, false)
		previous = append(previous, p)
	}
	index := editIndex(j, &Outcome{BaseRef: "main"}, previous)
	pos := changes.Position{Path: "price.ts", Line: 2}
	index.replaced(pos, "return floor( amount )", [2]int{1, 2})
	allowed := map[string]bool{"price.ts": true}
	result, err := index.lookup(t.Context(), client, repo, allowed)
	if err != nil || result.checked != 0 {
		t.Fatal("approximated a changed source line")
	}
	index.replaced(pos, "return floor(amount)", [2]int{1, 2})
	result, err = index.lookup(t.Context(), client, repo, map[string]bool{"other.ts": true})
	if err != nil || len(client.checks) > 0 {
		t.Fatal("read a PR for a withheld path")
	}
	result, err = index.lookup(t.Context(), client, repo, allowed)
	if err != nil || !result.limited || result.checked != priorPullLimit || !slices.Equal(client.checks, []int{6, 5, 3}) ||
		!slices.Equal(client.checks, client.reads) || len(result.replies) != 1 || result.replies[0].decision.Root != 106 {
		t.Fatal("lookup order or cap changed", err, client.checks, client.reads)
	}
	client.replies = map[int]string{5: "Fixed: Use rounding for all orders."}
	result, err = index.lookup(t.Context(), client, repo, allowed)
	if err != nil || len(result.replies) != 0 {
		t.Fatal("conflict on a replaced line was ignored")
	}
}

func TestAmbiguousMatchedFindingSkipsTheDiscussionRead(t *testing.T) {
	j, prior, repo, client := oldDiscount(2, false)
	conflict := prior.Anchors[0]
	conflict.Title = "Round in both directions"
	prior.Anchors = append(prior.Anchors, conflict)
	index := editIndex(j, &Outcome{BaseRef: "main"}, []PriorReview{prior})
	index.replaced(changes.Position{Path: "price.ts", Line: 2}, "return floor(amount)", [2]int{1, 2})
	result, err := index.lookup(t.Context(), client, repo, map[string]bool{"price.ts": true})
	if err != nil || result.checked != 1 || len(client.reads) != 0 || len(result.replies) != 0 {
		t.Fatal("ambiguous match caused a remote thread read")
	}
}
