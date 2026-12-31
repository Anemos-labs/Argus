package review

import (
	"fmt"
	"strings"
)

// LocationChanges compares the locations of two complete reviews. These
// counts never identify an issue, resolve a thread or change a verdict.
type LocationChanges struct {
	New, Same, Moved, PriorOnly int
}

// WithLocationChanges attaches a temporary comparison to a publication
// copy. Saved reports derive it again when previewed and before posting.
func (out Outcome) WithLocationChanges(c *LocationChanges) Outcome {
	out.locations = nil
	if c != nil && out.Restricted && out.Status == "completed" && out.SummaryComplete &&
		out.UnsavedFindings == 0 && out.Unresolved == 0 && out.UnresolvedHigh == 0 && out.SinceReview != nil {
		v := *c
		out.locations = &v
	}
	return out
}

func (c *LocationChanges) markdown(n int) string {
	if c == nil {
		return ""
	}
	for _, count := range []int{c.New, c.Same, c.Moved, c.PriorOnly} {
		if count < 0 || count > MaxFindingSummaries {
			return ""
		}
	}
	if n < 0 || n > MaxFindingSummaries || n != c.New+c.Same+c.Moved || c.PriorOnly+c.Same+c.Moved > MaxFindingSummaries ||
		n+c.PriorOnly == 0 {
		return ""
	}
	var parts []string
	if c.New > 0 {
		parts = append(parts, fmt.Sprintf("%d new", c.New))
	}
	if c.Same > 0 {
		parts = append(parts, fmt.Sprintf("%d flagged again", c.Same))
	}
	if c.Moved > 0 {
		parts = append(parts, fmt.Sprintf("%d possible %s", c.Moved, plural(c.Moved, "move", "moves")))
	}
	if c.PriorOnly > 0 {
		parts = append(parts, fmt.Sprintf("%d no longer flagged", c.PriorOnly))
	}
	msg := "**Finding locations** · " + strings.Join(parts, " · ")
	if c.PriorOnly > 0 {
		msg += "  \nA missing finding alone doesn’t prove a fix."
	}
	return msg + "\n\n"
}

func (u *ReviewUpdate) validFor(head string) bool {
	return u != nil && objectID.MatchString(u.From) && u.From != head &&
		strings.Trim(u.From, "0") != "" && len(u.From) == len(head) && u.Changed >= 0 && u.Changed <= u.Files && u.Dropped >= 0
}
