package review

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/github"
)

// A deduplication fingerprint can survive a move or a change in wording.
// A link from a current finding needs a stronger match. Accept only the
// same inline root at this revision with the exact published explanation.
type walkthroughThreads struct {
	repo, head string
	number     int
	wanted     map[threadTarget]string
	ids        map[string]int64
}

type threadTarget struct {
	path string
	line int
	body [32]byte
}

func targetAt(path string, line int, body string) threadTarget {
	normalized := strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n")
	return threadTarget{path, line, sha256.Sum256([]byte(normalized))}
}

func (rep *Report) threadIndex(repo string, number int, bot string, items []Finding) walkthroughThreads {
	index := walkthroughThreads{repo: repo, head: rep.Commit, number: number, wanted: make(map[threadTarget]string)}
	if !objectID.MatchString(rep.Commit) || !github.ValidRepo(repo) || number < 1 {
		return index
	}
	for _, f := range items[:min(len(items), maxWalkthroughFindings)] {
		if f.Anchor == nil {
			continue
		}
		if _, end := rep.position(*f.Anchor); end > 0 {
			index.wanted[targetAt(f.Anchor.File, end, Comment(repo, rep.Commit, bot, f))] = Fingerprint(f)
		}
	}
	return index
}

// Call only after GitHub has confirmed authorship by the installed App.
func (x *walkthroughThreads) observe(c github.Comment) {
	if c.ID < 1 || c.InReplyTo != 0 || c.Side != "RIGHT" || c.OriginalCommitID != x.head || c.OriginalLine <= 0 || c.Line != c.OriginalLine {
		return
	}
	key, ok := x.wanted[targetAt(c.Path, c.Line, c.Body)]
	if !ok {
		return
	}
	if x.ids == nil {
		x.ids = make(map[string]int64)
	}
	if prior, seen := x.ids[key]; seen && prior != c.ID {
		x.ids[key] = 0 // ambiguous, including on subsequent pages
		return
	}
	x.ids[key] = c.ID
}

func (x walkthroughThreads) link(repo string, number int, head string, f Finding) string {
	if len(x.ids) == 0 || x.repo != repo || x.number != number || x.head != head {
		return ""
	}
	if id := x.ids[Fingerprint(f)]; id > 0 {
		return fmt.Sprintf(" · [Discuss](https://github.com/%s/pull/%d#discussion_r%d)", repo, number, id)
	}
	return ""
}

// Missing links must never retry a write or prevent the final summary.
func (x *walkthroughThreads) refresh(ctx context.Context, gh *github.Client, posted []github.ReviewComment) {
	for _, p := range posted {
		if _, ok := x.wanted[targetAt(p.Path, p.Line, p.Body)]; !ok {
			continue
		}
		const limit = 2 * time.Second
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 2*limit {
			return
		}
		read, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		comments, err := gh.ReviewComments(read, x.repo, x.number)
		if err != nil {
			return
		}
		updated := *x
		updated.ids = nil
		for _, c := range comments {
			if c.InReplyTo != 0 || c.OriginalCommitID != x.head || !findingRE.MatchString(c.Body) {
				continue
			}
			own, err := gh.OwnsComment(read, c)
			if err != nil {
				return
			}
			if own {
				updated.observe(c)
			}
		}
		x.ids = updated.ids
		return
	}
}
