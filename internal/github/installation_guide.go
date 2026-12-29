package github

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// InstallationGuide contains only enough verified identity to build links.
// Visibility is a hint. GitHub decides who may install an App.
type InstallationGuide struct {
	Slug       string `json:"slug"`
	Owner      string `json:"owner,omitempty"`
	OwnerType  string `json:"ownerType,omitempty"`
	Visibility string `json:"visibility"`
}

var accountName = regexp.MustCompile("^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$")

func (a *App) InstallationGuide(ctx context.Context) (InstallationGuide, error) {
	info, err := a.Info(ctx)
	if err != nil {
		return InstallationGuide{}, err
	}
	guide := InstallationGuide{Slug: info.Slug}
	if o := info.Owner; o != nil && (o.Type == "Organization" || o.Type == "User") &&
		len(o.Login) <= 39 && accountName.MatchString(o.Login) && !strings.EqualFold(o.Login, "localhost") {
		guide.Owner, guide.OwnerType = o.Login, o.Type
	}
	guide.Visibility = a.publicListing(ctx, info.Slug)
	return guide, ctx.Err()
}

// GitHub's authenticated App metadata doesn't specify visibility. Look up
// that exact slug anonymously, without a cookie jar, redirects or retries.
// Public rate limits must not pause authenticated reviews.
func (a *App) publicListing(ctx context.Context, slug string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.API+"/apps/"+slug, nil)
	if err != nil {
		return "unknown"
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "anemos-argus")
	client := *a.HTTP
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return "unknown"
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "private"
	}
	if res.StatusCode != http.StatusOK {
		return "unknown"
	}
	const limit = 128 << 10
	var listing struct {
		ID   int64
		Slug string
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, &listing) != nil ||
		listing.ID != a.ID || listing.Slug != slug {
		return "unknown"
	}
	return "public"
}
