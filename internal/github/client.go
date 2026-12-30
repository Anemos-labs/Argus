package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Client is bound to a single repository for the lifetime of a review. It
// obtains a fresh token when a long review outlives its original credential.
type Client struct {
	app   *App
	scope scope

	mu          sync.Mutex
	botLogin    string
	loginExpiry time.Time
}

var errScope = errors.New("GitHub request outside client scope")

func (c *Client) allows(need access) bool {
	return c.scope.access == need || (c.scope.access == publish && (need == fetch || need == reaction))
}

// FetchToken returns a separate read-only credential for the git fetch.
// Pass it to git via the process environment for that command only.
func (c *Client) FetchToken(ctx context.Context) (string, error) {
	if !c.allows(fetch) {
		return "", errScope
	}
	return c.app.credential(ctx, scope{c.scope.installation, c.scope.repo, fetch})
}

func (c *Client) do(ctx context.Context, need access, method, path string, in, out any) error {
	if !c.allows(need) {
		return errScope
	}
	s := c.scope
	s.access = need
	for attempt := 0; ; attempt++ {
		t, err := c.app.credential(ctx, s)
		if err != nil {
			return err
		}
		err = c.app.do(ctx, authorization{installation: c.scope.installation, value: t}, method, path, in, out)
		var status *Error
		if !errors.As(err, &status) || status.Status != http.StatusUnauthorized {
			return err
		}
		// GitHub explicitly rejected this token. Evict only the failed
		// version in case another worker already replaced it.
		c.app.mu.Lock()
		if c.app.tokens[s].value == t {
			delete(c.app.tokens, s)
		}
		c.app.mu.Unlock()
		if attempt != 0 {
			return err
		}
	}
}

func (c *Client) request(ctx context.Context, repo string, need access, method, suffix string, in, out any) error {
	if !ValidRepo(repo) || !strings.EqualFold(c.scope.repo, repo) {
		return errScope
	}
	return c.do(ctx, need, method, "/repos/"+repo+suffix, in, out)
}

// PullRequest is the part of a pull request the reviewer reads.
type PullRequest struct {
	Number            int    `json:"number"`
	Title             string `json:"title"`
	Body              string `json:"body"`
	State             string `json:"state"`
	Merged            *bool  `json:"merged,omitempty"`
	Draft             bool   `json:"draft"`
	Head              Ref    `json:"head"`
	Base              Ref    `json:"base"`
	User              User   `json:"user"`
	AuthorAssociation string `json:"author_association"`
	URL               string `json:"html_url"`
	// Optional counts on GET /pulls/{number}. A missing field and a
	// measured zero mean different things in a revision preview.
	ChangedFiles *int `json:"changed_files,omitempty"`
	Additions    *int `json:"additions,omitempty"`
	Deletions    *int `json:"deletions,omitempty"`
	Commits      *int `json:"commits,omitempty"`
}

// Ref is one side of a pull request.
type Ref struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
		CloneURL string `json:"clone_url"`
		Private  bool   `json:"private"`
	} `json:"repo"`
}

// User is an account.
type User struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

var errInput = errors.New("invalid GitHub request parameters")

// PR reads a pull request, checking its identity before its data can reach git.
func (c *Client) PR(ctx context.Context, repo string, number int) (*PullRequest, error) {
	return c.pullRequest(ctx, repo, number, publish)
}

// ReadPR uses the repository's InboxClientFor grant for admission decisions.
func (c *Client) ReadPR(ctx context.Context, repo string, number int) (*PullRequest, error) {
	return c.pullRequest(ctx, repo, number, inbox)
}

func (c *Client) pullRequest(ctx context.Context, repo string, number int, need access) (*PullRequest, error) {
	if number < 1 {
		return nil, errInput
	}
	var pr PullRequest
	if err := c.request(ctx, repo, need, http.MethodGet, fmt.Sprintf("/pulls/%d", number), nil, &pr); err != nil {
		return nil, err
	}
	if pr.Number != number || !ValidRepo(pr.Base.Repo.FullName) || !strings.EqualFold(pr.Base.Repo.FullName, repo) ||
		(pr.State != "open" && pr.State != "closed") || !validBranch(pr.Base.Ref) ||
		!validSHA(pr.Base.SHA) || !validSHA(pr.Head.SHA) {
		return nil, errResponse
	}
	return &pr, nil
}

// NeedsApproval checks provenance using freshly resolved repository metadata.
// The caller checks the project identity, PR state and revision separately.
func (pr *PullRequest) NeedsApproval(repo *Repository) bool {
	if pr == nil || repo == nil || !repo.Private || repo.Archived || repo.Disabled ||
		repo.ID <= 0 || !ValidRepo(repo.FullName) {
		return true
	}
	for _, ref := range [...]Ref{pr.Base, pr.Head} {
		if ref.Repo.ID != repo.ID || !ValidRepo(ref.Repo.FullName) || !strings.EqualFold(ref.Repo.FullName, repo.FullName) {
			return true
		}
	}
	// A login must be a plain account name. App logins ending in [bot]
	// cannot qualify even if the payload also says the account is a User.
	if pr.User.Type != "User" || pr.User.ID <= 0 || !ownerPattern.MatchString(pr.User.Login) ||
		strings.EqualFold(pr.User.Login, "ghost") {
		return true
	}
	switch pr.AuthorAssociation {
	case "MEMBER", "OWNER", "COLLABORATOR":
		return false
	default:
		return true
	}
}

// Comment is the common subset of issue comments, inline comments and review bodies.
type Comment struct {
	// Inline roots have an original coordinate and, when GitHub can
	// still locate the line in the current diff, a current coordinate.
	InReplyTo        int64    `json:"in_reply_to_id,omitempty"`
	Path             string   `json:"path,omitempty"`
	OriginalLine     int      `json:"original_line,omitempty"`
	Line             int      `json:"line,omitempty"`
	OriginalCommitID string   `json:"original_commit_id,omitempty"`
	Side             string   `json:"side,omitempty"`
	ID               int64    `json:"id"`
	Body             string   `json:"body"`
	User             User     `json:"user"`
	Via              *AppInfo `json:"performed_via_github_app"`
}

// OwnsComment verifies the author before using a marker to edit or suppress a
// review. Where the endpoint omits the app ID, use the authenticated app's
// canonical bot login. The configured command alias is not an identity.
func (c *Client) OwnsComment(ctx context.Context, comment Comment) (bool, error) {
	if comment.User.Type != "Bot" {
		return false, nil
	}
	if comment.Via != nil {
		return comment.Via.ID == c.app.ID, nil
	}
	if !strings.HasSuffix(comment.User.Login, "[bot]") {
		return false, nil
	}
	c.mu.Lock()
	login := c.botLogin
	valid := c.app.now().Before(c.loginExpiry)
	c.mu.Unlock()
	if !valid {
		info, err := c.app.Info(ctx)
		if err != nil {
			return false, err
		}
		login = info.Slug + "[bot]"
		c.mu.Lock()
		c.botLogin, c.loginExpiry = login, c.app.now().Add(time.Minute)
		c.mu.Unlock()
	}
	return comment.User.Login == login, nil
}

func (c *Client) comments(ctx context.Context, repo string, number int, suffix string) ([]Comment, error) {
	if number < 1 {
		return nil, errInput
	}
	remaining := 16 << 20
	return pages(ctx, func(ctx context.Context, page int) ([]Comment, error) {
		var cs []Comment
		if err := c.request(ctx, repo, publish, http.MethodGet, suffix+query(page), nil, &cs); err != nil {
			return nil, err
		}
		for _, item := range cs {
			if item.ID < 1 {
				return nil, errResponse
			}
			remaining -= len(item.Body)
			if remaining < 0 {
				return nil, errSize
			}
		}
		return cs, nil
	})
}

// Comments lists a pull request's issue comments.
func (c *Client) Comments(ctx context.Context, repo string, number int) ([]Comment, error) {
	return c.comments(ctx, repo, number, fmt.Sprintf("/issues/%d/comments", number))
}

// ReviewComments lists a pull request's inline review comments.
func (c *Client) ReviewComments(ctx context.Context, repo string, number int) ([]Comment, error) {
	return c.comments(ctx, repo, number, fmt.Sprintf("/pulls/%d/comments", number))
}

// ReviewBodies lists review-level comments, including findings that GitHub
// could not anchor inline on an earlier push.
func (c *Client) ReviewBodies(ctx context.Context, repo string, number int) ([]Comment, error) {
	return c.comments(ctx, repo, number, fmt.Sprintf("/pulls/%d/reviews", number))
}

// Comment posts an issue comment.
func (c *Client) Comment(ctx context.Context, repo string, number int, body string) (*Comment, error) {
	if number < 1 || body == "" {
		return nil, errInput
	}
	var out Comment
	if err := c.request(ctx, repo, publish, http.MethodPost, fmt.Sprintf("/issues/%d/comments", number), map[string]string{"body": body}, &out); err != nil {
		return nil, err
	}
	if out.ID < 1 {
		return nil, errResponse
	}
	return &out, nil
}

// EditComment replaces an issue comment's body.
func (c *Client) EditComment(ctx context.Context, repo string, id int64, body string) error {
	if id < 1 || body == "" {
		return errInput
	}
	return c.request(ctx, repo, publish, http.MethodPatch, fmt.Sprintf("/issues/comments/%d", id), map[string]string{"body": body}, nil)
}

// ReviewComment is one inline comment of a review, on a line of the pull request's head (side RIGHT).
type ReviewComment struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line,omitempty"`
	Side      string `json:"side"`
	StartSide string `json:"start_side,omitempty"`
	Body      string `json:"body"`
}

// Review is a pull request review to post.
type Review struct {
	CommitID string          `json:"commit_id"`
	Body     string          `json:"body"`
	Event    string          `json:"event"` // COMMENT: the reviewer never approves or blocks
	Comments []ReviewComment `json:"comments,omitempty"`
}

var commitID = regexp.MustCompile(`^[a-fA-F0-9]{7,64}$`)

// PostReview posts a review with its inline comments.
func (c *Client) PostReview(ctx context.Context, repo string, number int, r Review) error {
	if number < 1 || r.Event != "COMMENT" || !commitID.MatchString(r.CommitID) || (r.Body == "" && len(r.Comments) == 0) {
		return errInput
	}
	return c.request(ctx, repo, publish, http.MethodPost, fmt.Sprintf("/pulls/%d/reviews", number), r, nil)
}

// React adds a reaction to an issue comment (eyes: seen, rocket: done).
func (c *Client) React(ctx context.Context, repo string, commentID int64, content string) error {
	if commentID < 1 || (content != "eyes" && content != "rocket") {
		return errInput
	}
	return c.request(ctx, repo, reaction, http.MethodPost, fmt.Sprintf("/issues/comments/%d/reactions", commentID), map[string]string{"content": content}, nil)
}
