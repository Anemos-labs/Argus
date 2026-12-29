package github

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxWatchPulls is the largest complete snapshot the inbox grant can list.
const MaxWatchPulls = inboxPageSize * inboxPages

// WatchPull retains only the revision and a conservative eligibility hint.
// Recheck identity and admission against the live PR before starting work.
type WatchPull struct {
	Number   int    `json:"number"`
	Head     string `json:"head"`
	Eligible bool   `json:"eligible"`
}

// WatchList is ordered by descending PR number. A partial scan cannot
// establish a baseline or establish that a previously seen PR closed.
type WatchList struct {
	Pulls   []WatchPull `json:"pulls"`
	Partial bool        `json:"partial"`
}

// WatchPullRequests uses the same bounded, read-only grant and pagination
// as OpenPullRequests. It retains draft and untrusted revisions so a caller
// can distinguish a change of eligibility from a change of head revision.
func (c *Client) WatchPullRequests(ctx context.Context, repo string, repositoryID int64) (WatchList, error) {
	w := watchState{eligible: make(map[int]bool)}
	list, err := c.openPullRequests(ctx, repo, repositoryID, &w)
	if err != nil {
		return WatchList{}, err
	}
	out := WatchList{Pulls: make([]WatchPull, len(list.Pulls)), Partial: list.Partial || w.moved}
	for i, item := range list.Pulls {
		out.Pulls[i] = WatchPull{Number: item.Number, Head: item.Head, Eligible: w.eligible[item.Number]}
	}
	slices.SortFunc(out.Pulls, func(a, b WatchPull) int { return cmp.Compare(b.Number, a.Number) })
	return out, nil
}

type watchState struct {
	eligible map[int]bool
	previous time.Time
	moved    bool
}

// Keep the extra visibility checks local to unattended reads. A missing
// fork flag is ambiguous. An optional visibility must agree with private.
type watchRepo struct {
	Repository
	fork       *bool
	visibility json.RawMessage
}

func (r *watchRepo) fields() *watchFields {
	return &watchFields{
		"id": &r.ID, "full_name": &r.FullName, "default_branch": &r.DefaultBranch,
		"private": &r.Private, "visibility": &r.visibility, "fork": &r.fork,
		"archived": (*watchBlocked)(&r.Archived), "disabled": (*watchBlocked)(&r.Disabled),
	}
}

// Compact repository objects may omit these flags. When supplied, null or
// an unexpected type must not be interpreted as an explicit false.
type watchBlocked bool

func (b *watchBlocked) UnmarshalJSON(raw []byte) error {
	*b = watchBlocked(!bytes.Equal(raw, []byte("false")))
	return nil
}

func (r *watchRepo) privateOrigin() bool {
	var visibility string
	return r.Private && r.fork != nil && !*r.fork && !r.Archived && !r.Disabled &&
		(r.visibility == nil || json.Unmarshal(r.visibility, &visibility) == nil && visibility == "private")
}

func (r *watchRepo) matchesPrivate(repo string) bool {
	return r.valid() && strings.EqualFold(repo, r.FullName) && r.privateOrigin()
}

func (c *Client) watchRepository(ctx context.Context, repo string) (*Repository, error) {
	var r watchRepo
	if err := c.request(ctx, repo, inbox, http.MethodGet, "", nil, &r); err != nil {
		return nil, err
	}
	if !r.matchesPrivate(repo) {
		return nil, errResponse
	}
	r.Installation = c.scope.installation
	return &r.Repository, nil
}

// Use the same status-aware decoder as listing pages, including on an
// empty project. A 206 fragment cannot establish repository identity.
func (r *watchRepo) decodePage(data []byte, status int, links []string) error {
	return r.fields().decodePage(data, status, links)
}

func (fields watchFields) decodePage(data []byte, status int, _ []string) error {
	if status != http.StatusOK || !utf8.Valid(data) {
		return errResponse
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if fields.read(d) != nil || len(bytes.Trim(data[d.InputOffset():], " \t\r\n")) != 0 {
		return errResponse
	}
	return nil
}

func (w *watchState) read(d *json.Decoder, repo *Repository) (PullSummary, error) {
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
	_, repeated := w.eligible[pr.Number]
	w.eligible[pr.Number] = !repeated && draft != nil && !*draft && base.privateOrigin() &&
		head.privateOrigin() && !pr.NeedsApproval(repo)
	if !w.previous.IsZero() && updated.After(w.previous) {
		w.moved = true
	}
	w.previous = updated
	return PullSummary{Number: pr.Number, Head: strings.ToLower(pr.Head.SHA), UpdatedAt: updated}, nil
}

// Decode only the exact fields used in admission. Ordinary struct decoding
// merges duplicate keys and accepts case variants. Neither is safe evidence
// for unattended work. Null objects leave zero values for the checks above.
type watchFields map[string]any

// Reuse the page decoder through the selected objects. This keeps large
// ignored descriptions out of per-PR buffers. Only the fixed schema above
// can introduce another level of recursion.
func (fields watchFields) read(d *json.Decoder) error {
	t, err := d.Token()
	if err != nil || t != nil && t != json.Delim('{') {
		return errResponse
	}
	if t == nil {
		return nil
	}
	for n := 0; d.More(); n++ {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || len(name) > 256 || n >= 512 {
			return errResponse
		}
		lower := strings.ToLower(name)
		dest, selected := fields[lower]
		if selected {
			if name != lower || dest == nil {
				return errResponse
			}
			fields[name] = nil
		} else {
			dest = &watchSkip{}
		}
		if child, ok := dest.(*watchFields); ok {
			if child.read(d) != nil {
				return errResponse
			}
		} else if d.Decode(dest) != nil {
			return errResponse
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return errResponse
	}
	return nil
}

// Skip titles, descriptions and unrelated metadata without materializing them.
type watchSkip struct{}

func (*watchSkip) UnmarshalJSON([]byte) error { return nil }
