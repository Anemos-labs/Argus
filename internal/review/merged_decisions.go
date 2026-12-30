package review

import (
	"context"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

// PriorReview is the local part of a match. Neither the earlier review nor
// its private anchor keys may enter the provider request or a new receipt.
type PriorReview struct {
	Number              int           `json:"-"`
	Head, Base, BaseRef string        `json:"-"`
	Restricted          bool          `json:"-"`
	Anchors             []PriorAnchor `json:"-"`
}

type PriorAnchor struct {
	Path, Title, Category, Key string `json:"-"`
	Line                       int    `json:"-"`
}

type replacement struct {
	review   *PriorReview
	anchor   *PriorAnchor
	span     [2]int
	baseLine int // in the new PR's merge base, separate from the earlier thread
}

type editHistory struct {
	job          webhook.Job
	order        []*replacement
	at           map[changes.Position][]*replacement
	edits        map[string]map[int][2]int
	locations    int
	shiftLimited bool
}

// Preserve catalog order independently of the order of files in the diff.
// Compare the earlier reviewed HEAD to the line the new PR replaces in
// its merge base. Never match on a similar title or a line number alone.
func editIndex(job webhook.Job, out *Outcome, prior []PriorReview) *editHistory {
	index := &editHistory{
		job:   webhook.Job{Installation: job.Installation, RepositoryID: job.RepositoryID, Repo: job.Repo},
		at:    make(map[changes.Position][]*replacement),
		edits: make(map[string]map[int][2]int),
	}
	for i := range prior {
		r := &prior[i]
		if r.Number < 1 || r.Number == job.Number || r.Restricted != out.Restricted ||
			r.BaseRef == "" || r.BaseRef != out.BaseRef || !commitRE.MatchString(r.Head) ||
			(len(r.Head) != 40 && len(r.Head) != 64) || len(r.Base) != len(r.Head) || !commitRE.MatchString(r.Base) {
			continue
		}
		for j := range r.Anchors {
			a := &r.Anchors[j]
			if a.Line < 1 || a.Key == "" || a.Title == "" || a.Category == "" || !validCitePath(a.Path) {
				continue
			}
			pos := changes.Position{Path: a.Path, Line: a.Line}
			index.edits[a.Path] = nil
			edit := &replacement{review: r, anchor: a}
			index.at[pos] = append(index.at[pos], edit)
			index.order = append(index.order, edit)
		}
	}
	return index
}

func (x *editHistory) replaced(pos changes.Position, line string, span [2]int) {
	edits, tracked := x.edits[pos.Path]
	if !tracked || !usableFindingLine(line) {
		return
	}
	// Keep coordinates only. Exact matches do not need the optional
	// line tracking budget or access to any earlier Git object.
	if x.locations < shiftLocationLimit {
		if edits == nil {
			edits = make(map[int][2]int)
			x.edits[pos.Path] = edits
		}
		edits[pos.Line] = span
		x.locations++
	} else {
		x.shiftLimited = true
	}
	for _, e := range x.at[pos] {
		if x.matches(e, line) {
			e.span = span
			e.baseLine = pos.Line
		}
	}
}

func (x *editHistory) matches(e *replacement, line string) bool {
	j := x.job
	j.Number = e.review.Number
	prior := Outcome{Restricted: e.review.Restricted, Base: e.review.Base, BaseRef: e.review.BaseRef}
	f := Finding{Category: e.anchor.Category, Anchor: &Cite{File: e.anchor.Path, Line: e.anchor.Line, Quote: line}}
	return summaryAnchor(j, &prior, f) == e.anchor.Key
}

const priorPullLimit = 3

type mergedReply struct {
	decision github.ReviewDecision
	span     [2]int
}
type mergedResult struct {
	checked      int
	limited      bool
	shiftLimited bool
	replies      []mergedReply
}

type historicalReader interface {
	ReadPR(context.Context, string, int) (*github.PullRequest, error)
	ReviewDecisions(context.Context, string, int) ([]github.ReviewDecision, error)
}

// Use the existing installation-scoped read grant. Bound metadata and
// discussion reads by distinct PRs, even when many prior reports match.
func (x *editHistory) lookup(ctx context.Context, client historicalReader, repo *github.Repository, allowed map[string]bool) (mergedResult, error) {
	result := mergedResult{shiftLimited: x.shiftLimited}
	var numbers []int
	grouped := map[int][]*replacement{}
	// Never displace a direct match from the three-PR read allowance.
	for _, shifted := range []bool{false, true} {
		for _, e := range x.order {
			if e.span[0] == 0 || !allowed[e.anchor.Path] || (e.baseLine != e.anchor.Line) != shifted {
				continue
			}
			n := e.review.Number
			if grouped[n] == nil {
				if len(numbers) == priorPullLimit {
					result.limited = true
					continue
				}
				numbers = append(numbers, n)
			}
			grouped[n] = append(grouped[n], e)
		}
	}
	// A repeated match on the same replaced line adds no evidence. If two
	// eligible discussions disagree, withhold both instead of choosing one.
	seen := map[changes.Position]int{}
	for _, number := range numbers {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.checked++
		pr, err := client.ReadPR(ctx, x.job.Repo, number)
		if err != nil {
			return result, err
		}
		if pr == nil || pr.Number != number || pr.State != "closed" || pr.Merged == nil || !*pr.Merged ||
			pr.Base.Repo.ID != x.job.RepositoryID || !strings.EqualFold(pr.Base.Repo.FullName, x.job.Repo) ||
			pr.Base.Repo.Private != repo.Private {
			continue
		}
		// Require the exact reviewed commit at merge. The earlier thread can
		// no longer supply context after a push moved its original coordinate.
		wanted := map[changes.Position]*replacement{}
		for _, e := range grouped[number] {
			if e.review.BaseRef != pr.Base.Ref || !strings.EqualFold(pr.Head.SHA, e.review.Head) ||
				pr.NeedsApproval(repo) != e.review.Restricted {
				continue
			}
			pos := changes.Position{Path: e.anchor.Path, Line: e.anchor.Line}
			previous, seen := wanted[pos]
			if !seen {
				wanted[pos] = e
			} else if previous != nil && *previous.anchor != *e.anchor {
				wanted[pos] = nil
			}
		}
		for pos, e := range wanted {
			if e == nil {
				delete(wanted, pos)
			}
		}
		if len(wanted) == 0 {
			continue
		}
		rows, err := client.ReviewDecisions(ctx, x.job.Repo, number)
		if err != nil {
			return result, err
		}
		for _, row := range rows {
			pos := changes.Position{Path: row.Path, Line: row.Line}
			e := wanted[pos]
			if e == nil || row.Outdated || row.OriginalLine != pos.Line || row.Title != e.anchor.Title ||
				!strings.EqualFold(row.OriginalCommit, e.review.Head) {
				continue
			}
			// Original coordinates authenticate the thread. Compare replies
			// at today's base coordinate so conflicting explanations from
			// before and after an insertion cannot both reach the reviewer.
			pos.Line = e.baseLine
			row.Line = e.baseLine
			if i, ok := seen[pos]; ok {
				previous := &result.replies[i].decision
				if previous.Title != row.Title || previous.Reply != row.Reply {
					previous.Root = 0
				}
				continue
			}
			seen[pos] = len(result.replies)
			result.replies = append(result.replies, mergedReply{row, e.span})
		}
	}
	result.replies = slices.DeleteFunc(result.replies, func(r mergedReply) bool { return r.decision.Root <= 0 })
	return result, nil
}
