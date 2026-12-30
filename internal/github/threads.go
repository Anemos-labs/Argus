package github

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ReviewThreadState is GitHub's current metadata for an inline discussion.
// Replies excludes the root. Resolution and obsolescence are independent.
type ReviewThreadState struct {
	Resolved bool
	Outdated bool
	Replies  int
}

const (
	threadPageSize = 100
	maxThreadPages = 10

	// Select just the first comment's stable REST identifier and verify it
	// is a root. GitHub's deprecated databaseId cannot represent 64-bit IDs.
	reviewThreadQuery = `query ArgusReviewThreads($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    id nameWithOwner
    pullRequest(number: $number) {
      id number
      reviewThreads(first: 100, after: $after) {
        totalCount
        pageInfo { hasNextPage endCursor }
        nodes {
          id isResolved isOutdated
          comments(first: 1) { totalCount nodes { fullDatabaseId replyTo { id } } }
        }
      }
    }
  }
}`
)

// ReviewThreadStates returns a complete bounded listing by root comment ID.
// It uses only the repository's inbox grant and never fetches comment text.
// A missing root is not evidence of resolution. Discard the entire result
// if any page fails or the repository, PR or connection changes identity.
func (c *Client) ReviewThreadStates(ctx context.Context, repo string, number int) (map[int64]ReviewThreadState, error) {
	if !c.allows(inbox) || !ValidRepo(repo) || !strings.EqualFold(repo, c.scope.repo) {
		return nil, errScope
	}
	if number < 1 || number > math.MaxInt32 {
		return nil, errInput
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	owner, name, _ := strings.Cut(c.scope.repo, "/")
	vars := map[string]any{"owner": owner, "name": name, "number": number, "after": nil}
	request := map[string]any{"query": reviewThreadQuery, "variables": vars}
	states := make(map[int64]ReviewThreadState)
	threads, cursors := make(map[string]bool), make(map[string]bool)
	var repoID, pullID string
	var total int
	for i := range maxThreadPages {
		var page threadPage
		if err := c.do(ctx, inbox, http.MethodPost, "/graphql", request, &page); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := &page.Data.Repository
		pr := &r.PullRequest
		conn := &pr.ReviewThreads
		if !ValidRepo(r.NameWithOwner) || !strings.EqualFold(r.NameWithOwner, repo) ||
			!threadOpaque(r.ID) || !threadOpaque(pr.ID) || pr.ID == r.ID || pr.Number != number ||
			conn.TotalCount == nil || *conn.TotalCount < 0 || conn.Nodes == nil || conn.PageInfo.HasNextPage == nil {
			return nil, errResponse
		}
		if *conn.TotalCount > threadPageSize*maxThreadPages || len(conn.Nodes) > threadPageSize {
			return nil, errSize
		}
		if i == 0 {
			repoID, pullID, total = r.ID, pr.ID, *conn.TotalCount
		} else if repoID != r.ID || pullID != pr.ID || total != *conn.TotalCount {
			return nil, errResponse
		}
		for _, node := range conn.Nodes {
			id, state, ok := node.state()
			if _, duplicate := states[id]; !ok || duplicate || threads[node.ID] || node.ID == repoID || node.ID == pullID {
				return nil, errResponse
			}
			threads[node.ID], states[id] = true, state
		}

		more := *conn.PageInfo.HasNextPage
		if len(states) > total || more != (len(states) < total) || total > 0 && len(conn.Nodes) == 0 {
			return nil, errResponse
		}
		cursor := conn.PageInfo.EndCursor
		if more && cursor == "" || cursor != "" && (!threadOpaque(cursor) || cursors[cursor]) {
			return nil, errResponse
		}
		if !more {
			return states, nil
		}
		cursors[cursor], vars["after"] = true, cursor
	}
	return nil, errSize
}

type threadPage struct {
	Data struct {
		Repository struct {
			ID            string `json:"id"`
			NameWithOwner string `json:"nameWithOwner"`
			PullRequest   struct {
				ID            string `json:"id"`
				Number        int    `json:"number"`
				ReviewThreads struct {
					TotalCount *int `json:"totalCount"`
					PageInfo   struct {
						HasNextPage *bool  `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []threadNode `json:"nodes"`
				} `json:"reviewThreads"`
			} `json:"pullRequest"`
		} `json:"repository"`
	} `json:"data"`
	Errors []struct{} `json:"errors"`
}

type threadNode struct {
	ID       string `json:"id"`
	Resolved *bool  `json:"isResolved"`
	Outdated *bool  `json:"isOutdated"`
	Comments struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			FullDatabaseID json.Number     `json:"fullDatabaseId"`
			ReplyTo        json.RawMessage `json:"replyTo"`
		} `json:"nodes"`
	} `json:"comments"`
}

func (n threadNode) state() (int64, ReviewThreadState, bool) {
	if !threadOpaque(n.ID) || n.Resolved == nil || n.Outdated == nil ||
		n.Comments.TotalCount < 1 || n.Comments.TotalCount > math.MaxInt32 || len(n.Comments.Nodes) != 1 {
		return 0, ReviewThreadState{}, false
	}
	root := n.Comments.Nodes[0]
	// BigInt can arrive as a quoted decimal. Never round-trip through float64.
	id, err := root.FullDatabaseID.Int64()
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != root.FullDatabaseID.String() || string(root.ReplyTo) != "null" {
		return 0, ReviewThreadState{}, false
	}
	return id, ReviewThreadState{Resolved: *n.Resolved, Outdated: *n.Outdated, Replies: n.Comments.TotalCount - 1}, true
}

func threadOpaque(s string) bool {
	return len(s) > 0 && len(s) <= 1024 && strings.IndexFunc(s, func(r rune) bool { return r < '!' || r > '~' }) < 0
}

// A successful HTTP response may still contain GraphQL errors with partial
// data. Never propagate messages, paths, cursors or a partial state map.
func (p *threadPage) decodePage(data []byte, status int, _ []string) error {
	if err := decodeGraphPage(data, status, p); err != nil {
		return err
	}
	if len(p.Errors) != 0 {
		return errResponse
	}
	return nil
}

func decodeGraphPage(data []byte, status int, page any) error {
	if len(data) > 256<<10 {
		return errSize
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if status != http.StatusOK || !utf8.Valid(data) || !graphJSON(d, 0) ||
		json.Unmarshal(data, page) != nil {
		return errResponse
	}
	return nil
}

// Check duplicate keys before struct decoding can merge conflicting states
// or overwrite a GraphQL error. Bound collections before allocating slices.
func graphJSON(d *json.Decoder, depth int) bool {
	if depth > 12 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[string]bool)
		for d.More() {
			t, err := d.Token()
			k, ok := t.(string)
			k = strings.ToLower(k)
			if err != nil || !ok || len(keys) >= 32 || keys[k] || !graphJSON(d, depth+1) {
				return false
			}
			keys[k] = true
		}
	case json.Delim('['):
		for i := 0; d.More(); i++ {
			if i >= threadPageSize || !graphJSON(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}
