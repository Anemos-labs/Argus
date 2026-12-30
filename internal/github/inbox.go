package github

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	inboxPageSize = 25
	inboxPages    = 4
)

// PullSummary contains the GitHub fields for the admin inbox.
// Titles and refs are untrusted plain text. Never render them as HTML.
type PullSummary struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Draft     bool      `json:"draft"`
	Head      string    `json:"head"`
	Base      string    `json:"base"`
	BaseRef   string    `json:"baseRef"`
	UpdatedAt time.Time `json:"updatedAt"`

	// Read-only hints. Never serialize the underlying identity fields.
	trustedOrigin   bool
	privateBranches bool
}

// AutomaticOrigin describes only the origin at list time, independent of
// draft status. It cannot authorize a review, reserve work or prove that
// GitHub delivered an event.
func (p PullSummary) AutomaticOrigin(polling bool) bool {
	return p.trustedOrigin && (!polling || p.privateBranches)
}

// Inbox is ordered by most recent update. Partial means the bound was
// reached with more results possible, or rows moved during pagination.
type Inbox struct {
	Pulls   []PullSummary `json:"pulls"`
	Partial bool          `json:"partial"`
}

// InboxClientFor uses a distinct, repository-scoped read grant. It cannot
// clone content, read discussions or publish a review through this client.
func (a *App) InboxClientFor(ctx context.Context, installation int64, repo string) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return a.client(ctx, scope{installation, repo, inbox})
}

// OpenPullRequests takes the repository ID from an existing project. Resolve
// it before listing, so even a successful empty list has a verified identity.
func (c *Client) OpenPullRequests(ctx context.Context, repo string, repositoryID int64) (Inbox, error) {
	return c.openPullRequests(ctx, repo, repositoryID, nil)
}

func (c *Client) openPullRequests(ctx context.Context, repo string, repositoryID int64, watch *watchState) (Inbox, error) {
	if !c.allows(inbox) {
		return Inbox{}, errScope
	}
	if repositoryID <= 0 {
		return Inbox{}, errInput
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resolve := c.Repository
	if watch != nil {
		resolve = c.watchRepository
	}
	meta, err := resolve(ctx, repo)
	if err != nil {
		return Inbox{}, err
	}
	if meta.ID != repositoryID || meta.Archived || meta.Disabled {
		return Inbox{}, errResponse
	}
	result := Inbox{Pulls: []PullSummary{}}
	seen := make(map[int]int)
	var oldest time.Time
	for page := 1; page <= inboxPages; page++ {
		suffix := fmt.Sprintf("/pulls?state=open&sort=updated&direction=desc&per_page=%d&page=%d", inboxPageSize, page)
		p := inboxPage{repo: meta, watch: watch}
		if err := c.request(ctx, repo, inbox, http.MethodGet, suffix, nil, &p); err != nil {
			return Inbox{}, err
		}
		result.Pulls = slices.Grow(result.Pulls, len(p.pulls))
		boundary := oldest
		for _, pr := range p.pulls {
			// A later page cannot normally contain a newer PR than an
			// earlier page sorted by updated_at descending.
			if !boundary.IsZero() && pr.UpdatedAt.After(boundary) {
				result.Partial = true
			}
			if oldest.IsZero() || pr.UpdatedAt.Before(oldest) {
				oldest = pr.UpdatedAt
			}
			if i, duplicate := seen[pr.Number]; duplicate {
				// An update between requests can move another row over a
				// page boundary. Preserve just the freshest copy.
				result.Partial = true
				if !pr.UpdatedAt.Before(result.Pulls[i].UpdatedAt) {
					result.Pulls[i] = pr
				}
				continue
			}
			seen[pr.Number] = len(result.Pulls)
			result.Pulls = append(result.Pulls, pr)
		}
		if !p.more {
			break
		}
		if page == inboxPages {
			result.Partial = true
		}
	}
	slices.SortFunc(result.Pulls, func(a, b PullSummary) int {
		if order := b.UpdatedAt.Compare(a.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(b.Number, a.Number)
	})
	return result, nil
}

type inboxPage struct {
	repo  *Repository
	watch *watchState
	pulls []PullSummary
	more  bool
}

// Use relations only. Each authenticated request is assembled locally,
// independent of the destination URLs in the header.
var (
	nextPage = regexp.MustCompile(`(?i);\s*rel\s*=\s*(?:"next"|next)\s*([,;]|$)`)
	prevPage = regexp.MustCompile(`(?i);\s*rel\s*=\s*(?:"prev"|prev)\s*([,;]|$)`)
)

func (p *inboxPage) pagination(links []string) error {
	previous := false
	for _, link := range links {
		if nextPage.MatchString(link) {
			if len(p.pulls) == 0 {
				return errResponse
			}
			p.more = true
			return nil
		}
		previous = previous || prevPage.MatchString(link)
	}
	if len(links) > 0 && !previous {
		return errResponse
	}
	// Some intermediaries strip Link entirely. A full page then warrants
	// one more bounded request, or a partial flag at the cap.
	p.more = !previous && len(p.pulls) == inboxPageSize
	return nil
}

// Bound allocation by page size even for a response full of tiny objects.
// The decoder skips descriptions and other fields outside the inbox contract.
func (p *inboxPage) decodePage(data []byte, status int, links []string) error {
	if status != http.StatusOK || p.repo == nil || !utf8.Valid(data) {
		return errResponse
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if first, err := d.Token(); err != nil || first != json.Delim('[') {
		return errResponse
	}
	p.pulls, p.more = nil, false
	if d.More() {
		p.pulls = make([]PullSummary, 0, inboxPageSize)
	}
	for d.More() {
		if len(p.pulls) >= inboxPageSize {
			return errSize
		}
		pr, err := p.readPull(d)
		if err != nil {
			return err
		}
		p.pulls = append(p.pulls, pr)
	}
	// More also returns false at EOF. Require an actual closing bracket and
	// permit only JSON whitespace after the array.
	if last, err := d.Token(); err != nil || last != json.Delim(']') || len(bytes.Trim(data[d.InputOffset():], " \t\r\n")) != 0 {
		return errResponse
	}
	return p.pagination(links)
}

// Decode identity once, using the same strict fields for the interactive
// hint and the background watcher. Only the picker ever reads the title.
// A draft can become eligible without another commit.
func (p *inboxPage) readPull(d *json.Decoder) (PullSummary, error) {
	repo, w := p.repo, p.watch
	var title string
	var pr PullRequest
	var base, head watchRepo
	var draft *bool
	var updated time.Time
	fields := watchFields{
		"number": &pr.Number, "state": &pr.State, "updated_at": &updated, "draft": &draft,
		"author_association": &pr.AuthorAssociation,
		"user":               &watchFields{"id": &pr.User.ID, "type": &pr.User.Type, "login": &pr.User.Login},
		"head":               &watchFields{"sha": &pr.Head.SHA, "repo": head.fields()},
		"base":               &watchFields{"sha": &pr.Base.SHA, "ref": &pr.Base.Ref, "repo": base.fields()},
	}
	if w == nil {
		fields["title"] = &title
	}
	if err := fields.read(d); err != nil {
		return PullSummary{}, err
	}
	updated = updated.UTC()
	if pr.State != "open" || pr.Number < 1 || pr.Number > 2147483647 ||
		updated.Year() < 1970 || updated.Year() > 9999 ||
		!validSHA(pr.Head.SHA) || !validSHA(pr.Base.SHA) || len(pr.Head.SHA) != len(pr.Base.SHA) ||
		!validBranch(pr.Base.Ref) || strings.IndexFunc(pr.Base.Ref, inboxSeparator) >= 0 ||
		base.ID != repo.ID || !ValidRepo(base.FullName) || !strings.EqualFold(base.FullName, repo.FullName) {
		return PullSummary{}, errResponse
	}
	pr.Head.Repo.ID, pr.Head.Repo.FullName, pr.Head.Repo.Private = head.ID, head.FullName, head.Private
	pr.Base.Repo.ID, pr.Base.Repo.FullName, pr.Base.Repo.Private = base.ID, base.FullName, base.Private
	row := PullSummary{Number: pr.Number, Head: strings.ToLower(pr.Head.SHA), UpdatedAt: updated,
		trustedOrigin: !pr.NeedsApproval(repo), privateBranches: base.privateOrigin() && head.privateOrigin()}
	if w == nil {
		if draft == nil || base.Archived || base.Disabled {
			return PullSummary{}, errResponse
		}
		row.Title = displayPullTitle(title)
		if row.Title == "" {
			return PullSummary{}, errResponse
		}
		row.Draft, row.Base, row.BaseRef = *draft, strings.ToLower(pr.Base.SHA), pr.Base.Ref
		return row, nil
	}
	_, repeated := w.eligible[pr.Number]
	w.eligible[pr.Number] = !repeated && draft != nil && !*draft && row.AutomaticOrigin(true)
	if !w.previous.IsZero() && updated.After(w.previous) {
		w.moved = true
	}
	w.previous = updated
	return row, nil
}

// Use the same plain, single-line label in the open picker and review lists.
func displayPullTitle(title string) string {
	if len(title) > 1024 {
		return ""
	}
	return strings.Join(strings.FieldsFunc(title, inboxSeparator), " ")
}

func inboxSeparator(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
}
