package github

import (
	"context"
	"regexp"
	"strings"
	"unicode"
)

// ReviewDecision is ephemeral input for one authorized review. Reuse across
// PRs requires an independently verified merge and the original anchor.
// Callers must still screen the text and bind the path to admitted evidence.
// No raw discussion, author, identifier or explanation belongs in a run.
type ReviewDecision struct {
	OriginalCommit string `json:"-"`
	OriginalLine   int    `json:"-"`
	Root           int64  `json:"-"`
	Path           string `json:"-"`
	Line           int    `json:"-"`
	Outdated       bool   `json:"-"`
	Title          string `json:"-"`
	Reply          string `json:"-"`
}

// ReviewDecisions uses exactly the same App ownership, author association,
// reason and pagination checks as ReviewChecklist. An incomplete snapshot
// cannot supply even an apparently valid subset of the decisions.
func (c *Client) ReviewDecisions(ctx context.Context, repo string, number int) ([]ReviewDecision, error) {
	var result []ReviewDecision
	if _, err := c.reviewChecklist(ctx, repo, number, &result, nil); err != nil {
		return nil, err
	}
	return result, nil
}

// The gate accepts links, paragraphs or code alongside a reason. The optional
// context path is narrower. Omit the entire reply instead of removing a
// qualification or truncating it into a different claim.
func decisionReply(body string) string {
	s := strings.TrimSpace(body)
	if len(s) > 1024 || strings.ContainsAny(s, "<>[]{}@\\`\r\n") || strings.Contains(s, "://") ||
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	return s
}

var discussionStart = regexp.MustCompile(`^<!-- argus:discussion:v1:([a-f0-9]{64}) -->$`)

// GitHub's REST listing contains raw Markdown. Keep that heading separate
// from the narrower text a model may receive. Matching it against the
// publisher's output avoids unescaping arbitrary markup or a second entity.
func publishedHeading(body string) (title, key string) {
	header, rest, ok := strings.Cut(body, "\n")
	if !ok {
		return "", ""
	}
	if match := discussionStart.FindStringSubmatch(header); match != nil {
		key = match[1]
		rest, _, _ = strings.Cut(rest, "\n")
		if !strings.HasPrefix(rest, "**") {
			return "", ""
		}
		_, rest, ok = strings.Cut(rest, " · ")
	} else if strings.Contains(header, " · **") && strings.HasSuffix(header, "**") && strings.HasPrefix(rest, "\n**") {
		rest, _, _ = strings.Cut(strings.TrimPrefix(rest, "\n**"), "\n")
	} else {
		return "", ""
	}
	title, closed := strings.CutSuffix(rest, "**")
	if !ok || !closed || len(title) > 480 || strings.IndexFunc(title, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return "", ""
	}
	return title, key
}

// Only this subset of the heading can travel with a decision. Never
// include the old diff, claim, fix, discussion key or evidence.
func decisionTitle(title string) string {
	if len(title) > 240 || strings.ContainsAny(title, "*[]<>\\`@") {
		return ""
	}
	return title
}
