package github

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// Keep the aliases plus repository metadata within the GraphQL decoder's
// 32-field bound. No pagination over unrelated PRs is needed.
const PullStateBatch = 25

// PullState is display-only. Admission and publication still read the
// full revision independently with their own grants.
type PullState struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	Head    string `json:"head"`
	Base    string `json:"base"`
	BaseRef string `json:"baseRef"`
	Title   string `json:"title,omitempty"`
}

type pullStatePage struct {
	Data struct {
		Repository map[string]json.RawMessage
	}
	Errors []struct{ Path []any }
}

func (p *pullStatePage) decodePage(data []byte, status int, _ []string) error {
	return decodeGraphPage(data, status, p)
}

// PullStates reads exactly the requested PRs, including old or closed ones.
// Each missing or inconsistent row keeps its zero value. The caller can
// distinguish it from a confirmed closure without guessing from absence.
func (c *Client) PullStates(ctx context.Context, repo Repository, numbers []int) ([]PullState, error) {
	if !c.allows(inbox) || !repo.valid() || repo.Installation != c.scope.installation ||
		!strings.EqualFold(repo.FullName, c.scope.repo) || repo.Archived || repo.Disabled {
		return nil, errScope
	}
	if len(numbers) == 0 || len(numbers) > PullStateBatch {
		return nil, errInput
	}
	keys := make(map[string]int, len(numbers))
	var query strings.Builder
	query.WriteString(`query ArgusPullStates($owner:String!, $name:String!) {
  repository(owner:$owner, name:$name) {
    databaseId nameWithOwner isPrivate isDisabled isArchived
`)
	for i, n := range numbers {
		key := "pr" + strconv.Itoa(n)
		if _, seen := keys[key]; seen || n < 1 || n > math.MaxInt32 {
			return nil, errInput
		}
		keys[key] = i
		// The only interpolated values are checked positive GraphQL Ints.
		fmt.Fprintf(&query, "    %s:pullRequest(number:%d){number state head:headRefOid base:baseRefOid baseRef:baseRefName title}\n", key, n)
	}
	query.WriteString("  }\n}")
	owner, name, _ := strings.Cut(repo.FullName, "/")
	request := map[string]any{"query": query.String(), "variables": map[string]string{"owner": owner, "name": name}}
	var page pullStatePage
	if err := c.do(ctx, inbox, http.MethodPost, "/graphql", request, &page); err != nil {
		return nil, err
	}
	fields := page.Data.Repository
	var actual string
	if string(fields["databaseId"]) != strconv.FormatInt(repo.ID, 10) ||
		json.Unmarshal(fields["nameWithOwner"], &actual) != nil || !ValidRepo(actual) || !strings.EqualFold(actual, repo.FullName) ||
		string(fields["isPrivate"]) != strconv.FormatBool(repo.Private) ||
		string(fields["isDisabled"]) != "false" || string(fields["isArchived"]) != "false" {
		return nil, errResponse
	}
	// Only a title error can leave the complete revision usable. If GitHub
	// nulled the whole PR, the identity checks below still reject it.
	var omitTitle [PullStateBatch]bool
	for _, issue := range page.Errors {
		if len(issue.Path) < 2 || issue.Path[0] != "repository" {
			return nil, errResponse
		}
		key, _ := issue.Path[1].(string)
		i, ok := keys[key]
		if !ok {
			return nil, errResponse
		}
		if len(issue.Path) == 3 && issue.Path[2] == "title" {
			omitTitle[i] = true
			continue
		}
		delete(fields, key)
	}
	rows := make([]PullState, len(numbers))
	for key, i := range keys {
		var row struct {
			PullState
			Label json.RawMessage `json:"title"`
		}
		if json.Unmarshal(fields[key], &row) != nil || row.Number != numbers[i] ||
			!validSHA(row.Head) || !validSHA(row.Base) || len(row.Head) != len(row.Base) || !validBranch(row.BaseRef) {
			continue
		}
		switch row.State {
		case "OPEN", "CLOSED", "MERGED":
			row.State = strings.ToLower(row.State)
			var title string
			if !omitTitle[i] && json.Unmarshal(row.Label, &title) == nil {
				row.Title = displayPullTitle(title)
			}
			rows[i] = row.PullState
		}
	}
	return rows, nil
}
