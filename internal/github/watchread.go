package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// ReadWatchPR rechecks an unattended revision with the read-only inbox
// grant. The runner must also match the returned repository ID and head to
// the queued job, both on admission and before publishing any result.
func (c *Client) ReadWatchPR(ctx context.Context, repo string, number int) (*PullRequest, error) {
	if !c.allows(inbox) {
		return nil, errScope
	}
	if number < 1 || number > 2147483647 {
		return nil, errInput
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	origin, err := c.watchRepository(ctx, repo)
	if err != nil {
		return nil, err
	}
	read := watchRevision{origin: origin, number: number}
	if err := c.request(ctx, repo, inbox, http.MethodGet, fmt.Sprintf("/pulls/%d", number), nil, &read); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return read.pull, nil
}

type watchRevision struct {
	origin *Repository
	number int
	pull   *PullRequest
}

// Decode only the fields used for identity, admission and checkout. Unlike
// a list page, this read needs no ordering timestamp. Both sides must still
// pass the watch provenance checks at the time of this read.
func (r *watchRevision) decodePage(data []byte, status int, _ []string) error {
	if status != http.StatusOK || !utf8.Valid(data) {
		return errResponse
	}
	var pr PullRequest
	var base, head watchRepo
	var draft *bool
	fields := watchFields{
		"number": &pr.Number, "state": &pr.State, "draft": &draft,
		"author_association": &pr.AuthorAssociation,
		"user":               &watchFields{"id": &pr.User.ID, "type": &pr.User.Type, "login": &pr.User.Login},
		"head":               &watchFields{"sha": &pr.Head.SHA, "repo": head.fields()},
		"base":               &watchFields{"sha": &pr.Base.SHA, "ref": &pr.Base.Ref, "repo": base.fields()},
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if fields.read(d) != nil || len(bytes.Trim(data[d.InputOffset():], " \t\r\n")) != 0 ||
		pr.Number != r.number || pr.State != "open" || draft == nil || *draft ||
		!validSHA(pr.Head.SHA) || !validSHA(pr.Base.SHA) || len(pr.Head.SHA) != len(pr.Base.SHA) ||
		!validBranch(pr.Base.Ref) || strings.IndexFunc(pr.Base.Ref, inboxSeparator) >= 0 ||
		!head.privateOrigin() || !base.privateOrigin() {
		return errResponse
	}
	pr.Head.Repo.ID, pr.Head.Repo.FullName, pr.Head.Repo.Private = head.ID, head.FullName, head.Private
	pr.Base.Repo.ID, pr.Base.Repo.FullName, pr.Base.Repo.Private = base.ID, base.FullName, base.Private
	if pr.NeedsApproval(r.origin) {
		return errResponse
	}
	pr.Head.SHA, pr.Base.SHA = strings.ToLower(pr.Head.SHA), strings.ToLower(pr.Base.SHA)
	r.pull = &pr
	return nil
}
