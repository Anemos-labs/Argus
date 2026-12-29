package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	slugPattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
)

// ValidRepo checks an API owner/name before interpolating it into a URL.
func ValidRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && ownerPattern.MatchString(owner) && repoPattern.MatchString(name) && name != "." && name != ".."
}

func validSHA(s string) bool {
	return (len(s) == 40 || len(s) == 64) && commitID.MatchString(s) && strings.Trim(s, "0") != ""
}

// validBranch accepts hierarchical branch names while excluding refspec
// syntax, dot segments, flags and control characters.
func validBranch(s string) bool {
	if len(s) == 0 || len(s) > 1024 || s == "HEAD" || s == "@" || strings.HasPrefix(s, "-") || strings.HasSuffix(s, ".") ||
		strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.ContainsAny(s, "~^:?*[\\") {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == 127 {
			return false
		}
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func query(page int) string { return fmt.Sprintf("?per_page=100&page=%d", page) }

// pages never silently returns a truncated listing. Callers rely on a
// complete inventory to reconcile projects and deduplicate findings.
func pages[T any](ctx context.Context, get func(context.Context, int) ([]T, error)) ([]T, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	all := []T{}
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, err := get(ctx, page)
		if err != nil {
			return nil, err
		}
		if len(items) > 100 || len(all)+len(items) > 10000 {
			return nil, errSize
		}
		all = append(all, items...)
		if len(items) < 100 {
			return all, nil
		}
	}
}

// AppInfo is the public identity GitHub resolves from the app's own JWT.
type AppInfo struct {
	Owner       *User             `json:"owner,omitempty"`
	ID          int64             `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	HTMLURL     string            `json:"html_url"`
	Permissions map[string]string `json:"permissions,omitempty"`
	Events      []string          `json:"events,omitempty"`
}

// MissingPermissions reports app-level requirements for a basic PR review.
// Individual installations may still need their owner's approval. Check runs
// and reactions use separate optional grants.
func (info AppInfo) MissingPermissions() []string {
	missing := []string{}
	if p := info.Permissions["contents"]; p != "read" && p != "write" {
		missing = append(missing, "contents:read")
	}
	if info.Permissions["pull_requests"] != "write" {
		missing = append(missing, "pull_requests:write")
	}
	return missing
}

// MissingEvents reports unsubscribed events used for PRs and bot commands.
func (info AppInfo) MissingEvents() []string {
	missing := []string{}
	for _, event := range []string{"pull_request", "issue_comment"} {
		if !slices.Contains(info.Events, event) {
			missing = append(missing, event)
		}
	}
	return missing
}

// Info verifies the configured credentials without reading repository content.
func (a *App) Info(ctx context.Context) (*AppInfo, error) {
	var info AppInfo
	if err := a.signed(ctx, http.MethodGet, "/app", nil, &info); err != nil {
		return nil, err
	}
	if info.ID != a.ID || !slugPattern.MatchString(info.Slug) {
		return nil, errResponse
	}
	// Construct the public link from validated identity, never an arbitrary
	// outbound URL supplied by a proxy.
	u, _ := url.Parse(a.API)
	host := u.Host
	if host == "api.github.com" {
		host = "github.com"
	}
	info.HTMLURL = "https://" + host + "/apps/" + info.Slug
	return &info, nil
}

// Repository is the subset needed to configure a project and pin its base.
type Repository struct {
	ID            int64  `json:"id"`
	Installation  int64  `json:"-"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	Disabled      bool   `json:"disabled"`
}

func (r Repository) valid() bool {
	return r.ID > 0 && ValidRepo(r.FullName) && validBranch(r.DefaultBranch)
}

// Repository checks that GitHub resolved the requested owner/name.
func (c *Client) Repository(ctx context.Context, repo string) (*Repository, error) {
	var r Repository
	if err := c.request(ctx, repo, c.scope.access, http.MethodGet, "", nil, &r); err != nil {
		return nil, err
	}
	if !r.valid() || !strings.EqualFold(repo, r.FullName) {
		return nil, errResponse
	}
	r.Installation = c.scope.installation
	return &r, nil
}

// BranchSHA resolves a branch, without accepting a tag of the same name.
func (c *Client) BranchSHA(ctx context.Context, repo, branch string) (string, error) {
	if !validBranch(branch) {
		return "", errInput
	}
	var b struct {
		Name   string `json:"name"`
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	if err := c.request(ctx, repo, fetch, http.MethodGet, "/branches/"+url.PathEscape(branch), nil, &b); err != nil {
		return "", err
	}
	if b.Name != branch || !validSHA(b.Commit.SHA) {
		return "", errResponse
	}
	return b.Commit.SHA, nil
}

type installation struct {
	ID          int64      `json:"id"`
	Account     User       `json:"account"`
	SuspendedAt *time.Time `json:"suspended_at"`
	TargetType  string     `json:"target_type"`
}

// Discover lists repositories available to this app, across all active user
// and organization installations. A partial or inconsistent listing is an
// error so the caller can retain the last known-good inventory on failure.
func (a *App) Discover(ctx context.Context) ([]Repository, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	installs, err := pages(ctx, func(ctx context.Context, page int) ([]installation, error) {
		var items []installation
		err := a.signed(ctx, http.MethodGet, "/app/installations"+query(page), nil, &items)
		return items, err
	})
	if err != nil {
		return nil, fmt.Errorf("list GitHub installations: %w", err)
	}
	all := []Repository{}
	seen := make(map[int64]bool)
	repoIDs := make(map[int64]bool)
	names := make(map[string]bool)
	for _, inst := range installs {
		if inst.SuspendedAt != nil || inst.TargetType == "Enterprise" {
			continue
		}
		if inst.ID <= 0 || !ownerPattern.MatchString(inst.Account.Login) {
			return nil, errResponse
		}
		if len(seen) >= 1000 || seen[inst.ID] {
			return nil, errors.New("GitHub installation listing incomplete")
		}
		seen[inst.ID] = true
		c, err := a.client(ctx, scope{installation: inst.ID, access: discover})
		if err != nil {
			return nil, err
		}
		repos, err := c.inventory(ctx, inst.Account.Login)
		if err != nil {
			return nil, fmt.Errorf("list GitHub repositories: %w", err)
		}
		if len(all)+len(repos) > 50000 {
			return nil, errSize
		}
		for _, repo := range repos {
			name := strings.ToLower(repo.FullName)
			if repoIDs[repo.ID] || names[name] {
				return nil, errors.New("GitHub repository inventory changed during discovery")
			}
			repoIDs[repo.ID], names[name] = true, true
		}
		all = append(all, repos...)
	}
	slices.SortFunc(all, func(a, b Repository) int { return strings.Compare(a.FullName, b.FullName) })
	return all, nil
}

func (c *Client) inventory(ctx context.Context, owner string) ([]Repository, error) {
	total := -1
	repos, err := pages(ctx, func(ctx context.Context, page int) ([]Repository, error) {
		var out struct {
			Total        *int         `json:"total_count"`
			Repositories []Repository `json:"repositories"`
		}
		if err := c.do(ctx, discover, http.MethodGet, "/installation/repositories"+query(page), nil, &out); err != nil {
			return nil, err
		}
		if out.Repositories == nil || out.Total == nil || *out.Total < 0 || *out.Total > 10000 || (page > 1 && total != *out.Total) {
			return nil, errResponse
		}
		total = *out.Total
		for i := range out.Repositories {
			r := &out.Repositories[i]
			account, _, _ := strings.Cut(r.FullName, "/")
			if !r.valid() || !strings.EqualFold(account, owner) {
				return nil, errResponse
			}
			r.Installation = c.scope.installation
		}
		return out.Repositories, nil
	})
	if err != nil {
		return nil, err
	}
	if len(repos) != total {
		return nil, errors.New("GitHub repository listing incomplete")
	}
	return repos, nil
}
