package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DiscussionStatus describes all inline discussions started by this App,
// including outdated threads. Open and MissingReasons can overlap.
type DiscussionStatus struct {
	Total          int `json:"total"`
	Open           int `json:"open"`
	MissingReasons int `json:"missingReasons"`
}

// ReviewResolutions reconciles the read-only REST listing with GitHub's
// thread metadata. A partial snapshot cannot establish a clean review.
func (c *Client) ReviewResolutions(ctx context.Context, repo string, number int) (DiscussionStatus, error) {
	checklist, err := c.ReviewChecklist(ctx, repo, number)
	return checklist.DiscussionStatus, err
}

// DiscussionChecklist is a transient view. Only DiscussionStatus belongs in
// a saved check. Neither view contains comment bodies or author identities.
type DiscussionChecklist struct {
	DiscussionStatus
	Pending []DiscussionTask `json:"pending"`
}

// DiscussionTask identifies an App root needing a reply, resolution or both.
// String encoding preserves the exact GitHub ID in the browser.
type DiscussionTask struct {
	Root          int64 `json:"root,string"`
	Open          bool  `json:"open"`
	MissingReason bool  `json:"missingReason"`
	Outdated      bool  `json:"outdated"`
}

// ReviewChecklist uses the same reconciliation for the saved check and the
// operator's read-only preview. No partial list escapes on error.
func (c *Client) ReviewChecklist(ctx context.Context, repo string, number int) (DiscussionChecklist, error) {
	return c.reviewChecklist(ctx, repo, number, nil, nil)
}

func (c *Client) reviewChecklist(ctx context.Context, repo string, number int, decisions *[]ReviewDecision, anchors *[]ResolvedAnchor) (DiscussionChecklist, error) {
	if !c.allows(inbox) || !ValidRepo(repo) || !strings.EqualFold(c.scope.repo, repo) {
		return DiscussionChecklist{}, errScope
	}
	if number < 1 || number > math.MaxInt32 {
		return DiscussionChecklist{}, errInput
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("/pulls/%d/comments", number)
	remaining, more := 16<<20, false
	comments, err := pages(ctx, func(ctx context.Context, page int) ([]resolutionComment, error) {
		p := resolutionPage{remaining: remaining, collect: decisions != nil || anchors != nil}
		if err := c.request(ctx, repo, inbox, http.MethodGet, suffix+query(page), nil, &p); err != nil {
			return nil, err
		}
		if more && len(p.rows) == 0 {
			return nil, errResponse
		}
		remaining, more = p.remaining, p.more
		return p.rows, ctx.Err()
	})
	if err != nil {
		return DiscussionChecklist{}, err
	}

	// Replies can precede their root in a listing. A reply to another
	// reply, duplicate ID or absent root cannot establish thread identity.
	index := make(map[int64]int, len(comments))
	for i, row := range comments {
		if _, exists := index[row.id]; exists {
			return DiscussionChecklist{}, errResponse
		}
		index[row.id] = i
	}
	for _, row := range comments {
		if row.parent == 0 {
			continue
		}
		i, exists := index[row.parent]
		if !exists || comments[i].parent != 0 {
			return DiscussionChecklist{}, errResponse
		}
		comments[i].replies++
		if decisions != nil && row.decision {
			// Competing decisions can disagree or amend each other. Never
			// choose a winner based on REST response order.
			if comments[i].decision {
				comments[i].explanation = ""
			} else {
				comments[i].explanation = row.explanation
			}
			comments[i].decision = true
		}
		comments[i].reason = comments[i].reason || row.reason
	}

	states, err := c.ReviewThreadStates(ctx, repo, number)
	if err != nil {
		return DiscussionChecklist{}, err
	}
	status := DiscussionChecklist{Pending: []DiscussionTask{}}
	for _, root := range comments {
		if root.parent != 0 {
			continue
		}
		state, ok := states[root.id]
		if !ok || state.Replies != root.replies {
			return DiscussionChecklist{}, errResponse
		}
		delete(states, root.id)
		owned, err := c.OwnsComment(ctx, Comment{ID: root.id, User: root.user, Via: root.via})
		if err != nil {
			return DiscussionChecklist{}, err
		}
		if !owned {
			continue
		}
		status.Total++
		if anchors != nil && state.Resolved && !state.Outdated && root.reason && root.line > 0 && root.side == "RIGHT" && root.title != "" {
			*anchors = append(*anchors, ResolvedAnchor{
				Path: root.path, Title: root.title, Commit: root.originalCommit, Line: root.line,
				OriginalLine: root.originalLine, DiscussionKey: root.key,
			})
		}
		if decisions != nil && state.Resolved && root.explanation != "" && root.path != "" {
			line := root.line
			if state.Outdated || root.side != "RIGHT" || line < 1 {
				line = 0
			}
			*decisions = append(*decisions, ReviewDecision{Root: root.id, Path: root.path, Line: line,
				OriginalCommit: root.originalCommit, OriginalLine: root.originalLine,
				Outdated: state.Outdated, Title: decisionTitle(root.title), Reply: root.explanation})
		}
		if !state.Resolved {
			status.Open++
		}
		if !root.reason {
			status.MissingReasons++
		}
		if !state.Resolved || !root.reason {
			status.Pending = append(status.Pending, DiscussionTask{
				Root: root.id, Open: !state.Resolved, MissingReason: !root.reason, Outdated: state.Outdated,
			})
		}
	}
	if len(states) > 0 {
		return DiscussionChecklist{}, errResponse
	}
	if err := ctx.Err(); err != nil {
		return DiscussionChecklist{}, err
	}
	return status, nil
}

// No reply author survives decoding. Only the opt-in context read collects
// short candidate explanations. Ordinary gate checks retain booleans.
type resolutionComment struct {
	decision                            bool
	id, parent                          int64
	user                                User
	via                                 *AppInfo
	replies                             int
	reason                              bool
	path, side, title, key, explanation string
	originalCommit                      string
	originalLine                        int
	line                                int
}

type resolutionPage struct {
	collect   bool
	rows      []resolutionComment
	remaining int
	more      bool
}

func (p *resolutionPage) decodePage(data []byte, status int, links []string) error {
	if status != http.StatusOK || !utf8.Valid(data) {
		return errResponse
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('[') {
		return errResponse
	}
	for d.More() {
		if len(p.rows) >= 100 {
			return errSize
		}
		var row resolutionComment
		var parent *int64
		var via json.RawMessage
		var association, body string
		fields := watchFields{
			"id": &row.id, "in_reply_to_id": &parent, "body": &body,
			"user":               &watchFields{"type": &row.user.Type, "login": &row.user.Login, "id": &row.user.ID},
			"author_association": &association, "performed_via_github_app": &via,
		}
		if p.collect {
			fields["path"], fields["line"], fields["side"] = &row.path, &row.line, &row.side
			fields["original_commit_id"], fields["original_line"] = &row.originalCommit, &row.originalLine
		}
		if fields.read(d) != nil || row.id < 1 || parent != nil && *parent < 1 {
			return errResponse
		}
		p.remaining -= len(body)
		if p.remaining < 0 {
			return errSize
		}
		if via != nil && !bytes.Equal(via, []byte("null")) {
			row.via = &AppInfo{}
			app := watchFields{"id": &row.via.ID}
			if app.decodePage(via, http.StatusOK, nil) != nil || row.via.ID < 1 {
				return errResponse
			}
		}
		if parent != nil {
			row.parent = *parent
			if row.via == nil && resolutionAuthor(row.user, association) {
				row.reason = resolutionReason(body)
				if p.collect {
					_, row.decision = resolutionText(body)
					if row.reason {
						row.explanation = decisionReply(body)
					}
				}
			}
			row.user, row.via = User{}, nil
		} else {
			if p.collect {
				row.title, row.key = publishedHeading(body)
			}
			switch row.user.Type {
			case "Bot", "User", "Organization", "Mannequin":
			default:
				return errResponse
			}
			if row.user.Login == "" && (row.user.Type != "Bot" || row.via == nil) {
				return errResponse
			}
		}
		p.rows = append(p.rows, row)
	}
	if last, err := d.Token(); err != nil || last != json.Delim(']') || len(bytes.Trim(data[d.InputOffset():], " \t\r\n")) != 0 {
		return errResponse
	}
	for _, link := range links {
		if nextPage.MatchString(link) {
			p.more = true
		} else if !prevPage.MatchString(link) {
			return errResponse
		}
	}
	// pages follows every full page with a locally constructed URL. A
	// short page advertised as nonterminal would silently truncate it.
	if p.more && len(p.rows) < 100 {
		return errResponse
	}
	return nil
}

func resolutionAuthor(user User, association string) bool {
	return user.Type == "User" && user.ID > 0 && ownerPattern.MatchString(user.Login) &&
		!strings.EqualFold(user.Login, "ghost") &&
		(association == "OWNER" || association == "MEMBER" || association == "COLLABORATOR")
}

// Inline identifiers can accompany a reason, but the code itself is not
// evidence of a human explanation. Leave unmatched delimiters for rejection.
var resolutionInlineCode = regexp.MustCompile("``[^`\\r\\n]+``|`[^`\\r\\n]+`")

func resolutionText(body string) (string, bool) {
	body = strings.TrimLeft(body, "\r\n")
	if strings.HasPrefix(body, "    ") || strings.HasPrefix(body, "\t") {
		return "", false
	}
	prefix, text, ok := strings.Cut(strings.TrimSpace(body), ":")
	if !ok || len(prefix) > len("false positive") {
		return "", false
	}
	switch strings.ToLower(prefix) {
	case "fixed", "intentional", "false positive", "not applicable":
		return text, true
	default:
		return "", false
	}
}

// This checks the format of a reason, not the correctness of the explanation.
func resolutionReason(body string) bool {
	text, ok := resolutionText(body)
	if !ok {
		return false
	}
	words := make(map[string]bool, 3)
	for line := range strings.Lines(text) {
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") ||
			strings.Contains(line, "```") || strings.HasPrefix(strings.TrimSpace(line), "~~~") {
			break
		}
		if strings.Contains(line, "`") {
			line = resolutionInlineCode.ReplaceAllString(line, " ")
		}
		for token := range strings.FieldsSeq(line) {
			if strings.HasPrefix(token, ">") || strings.HasPrefix(token, "<") ||
				strings.ContainsAny(token, "`\"“”‘«»") || strings.HasPrefix(token, "'") {
				return false
			}
			if strings.Contains(token, "://") || strings.HasPrefix(token, "@") {
				continue
			}
			word := strings.ToLower(strings.TrimFunc(token, func(r rune) bool { return !unicode.IsLetter(r) }))
			if utf8.RuneCountInString(word) < 2 {
				continue
			}
			switch word {
			case "ack", "acknowledged", "agree", "agreed", "thanks", "thank", "you", "thx", "ok", "okay",
				"yes", "no", "yep", "done", "lgtm", "resolved", "fixed", "noted", "addressed", "handled",
				"this", "that", "it", "will", "do", "later", "please", "todo", "tbd", "placeholder",
				"me", "my", "your", "for", "the", "to", "is", "as", "all", "good", "looks", "great", "catch":
				continue
			}
			words[word] = true
			if len(words) >= 3 {
				return true
			}
		}
	}
	return false
}

// ResolvedAnchor is transient. It contains only the coordinates and
// heading of an App-owned thread with a verified maintainer explanation.
type ResolvedAnchor struct {
	Path, Title, Commit string `json:"-"`
	Line, OriginalLine  int    `json:"-"`
	DiscussionKey       string `json:"-"`
}

func (c *Client) ResolvedFindings(ctx context.Context, repo string, number int) (DiscussionStatus, []ResolvedAnchor, error) {
	var roots []ResolvedAnchor
	list, err := c.reviewChecklist(ctx, repo, number, nil, &roots)
	if err != nil {
		return DiscussionStatus{}, nil, err
	}
	return list.DiscussionStatus, roots, nil
}
