package github

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// MaintenanceHead resolves the exact default branch of an active, private
// non-fork project. It reads fresh repository and branch metadata using a
// repository-scoped ReadOnlyClientFor grant and returns only the commit ID.
func (c *Client) MaintenanceHead(ctx context.Context, repo string, repositoryID int64, branch string) (string, error) {
	// Publishing clients may ordinarily acquire a separate fetch token.
	// Maintenance must start with the narrower grant.
	if c == nil || c.scope.access != fetch {
		return "", errScope
	}
	if repositoryID <= 0 || !validBranch(branch) || strings.IndexFunc(branch, inboxSeparator) >= 0 ||
		strings.ContainsRune(branch, utf8.RuneError) {
		return "", errInput
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var origin watchRepo
	if err := c.request(ctx, repo, fetch, http.MethodGet, "", nil, &origin); err != nil {
		return "", err
	}
	if !origin.matchesPrivate(repo) || origin.ID != repositoryID || origin.DefaultBranch != branch {
		return "", errResponse
	}

	var name, sha string
	fields := watchFields{"name": &name, "commit": &watchFields{"sha": &sha}}
	if err := c.request(ctx, repo, fetch, http.MethodGet, "/branches/"+url.PathEscape(branch), nil, fields); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if name != branch || len(sha) != 40 || !validSHA(sha) || strings.ToLower(sha) != sha {
		return "", errResponse
	}
	return sha, nil
}
