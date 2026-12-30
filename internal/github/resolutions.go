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
		p := resolutionPage{remaining: remaining}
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

// No body or reply author survives decoding. Root attribution is needed
// only until OwnsComment verifies it against the authenticated App.
type resolutionComment struct {
	id, parent int64
	user       User
	via        *AppInfo
	replies    int
	reason     bool
}

type resolutionPage struct {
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
			row.reason = row.via == nil && resolutionAuthor(row.user, association) && resolutionReason(body)
			row.user, row.via = User{}, nil
		} else {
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

// This checks the format of a reason, not the correctness of the explanation.
func resolutionReason(body string) bool {
	body = strings.TrimLeft(body, "\r\n")
	if strings.HasPrefix(body, "    ") || strings.HasPrefix(body, "\t") {
		return false
	}
	prefix, text, ok := strings.Cut(strings.TrimSpace(body), ":")
	if !ok || len(prefix) > len("false positive") {
		return false
	}
	switch strings.ToLower(prefix) {
	case "fixed", "intentional", "false positive", "not applicable":
	default:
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
