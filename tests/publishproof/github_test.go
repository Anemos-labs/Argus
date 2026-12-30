package publishproof

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/review"
)

// Each trial owns a transport used by one runner. Queue tests inspect it
// only after the worker returns. It cannot fall back to a network client.
type recorder struct {
	t                     *testing.T
	repo                  github.Repository
	pr                    github.PullRequest
	base, head            string
	grants, walks, reacts []string
	reviews               []github.Review
	started, finished     int
	prReads, repoReads    int
	conclusion            string
	failFinalRead         bool
	denyFinish            bool
	answered              bool
}

func (a *recorder) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	w := httptest.NewRecorder()
	send := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(v); err != nil {
			a.t.Error("could not encode fake GitHub response")
		}
	}
	reject := func(reason string) (*http.Response, error) {
		a.t.Error(reason)
		w.WriteHeader(http.StatusBadRequest)
		return w.Result(), nil
	}
	if r.URL.Host != "fixture.invalid" || r.URL.Scheme != "https" || bytes.Contains(body, []byte(marker)) ||
		bytes.Contains(body, []byte("offline-grant-")) || bytes.Contains(body, []byte("PRIVATE KEY")) {
		return reject("unexpected destination or disclosure to fake GitHub")
	}
	if r.Method == "POST" && r.URL.Path == "/app/installations/9/access_tokens" {
		var req struct {
			Repositories []string
			Permissions  map[string]string
		}
		if json.Unmarshal(body, &req) != nil || !slices.Equal(req.Repositories, []string{"palettes"}) ||
			len(req.Permissions) != 2 || req.Permissions["metadata"] != "read" {
			return reject("unexpected repository or grant breadth")
		}
		var grant string
		for key, value := range req.Permissions {
			if key != "metadata" {
				grant = key + ":" + value
			}
		}
		switch grant {
		case "pull_requests:read", "pull_requests:write", "contents:read", "checks:write", "issues:write":
		default:
			return reject("unexpected permission requested")
		}
		a.grants = append(a.grants, grant)
		send(map[string]any{"token": "offline-grant-" + grant, "expires_at": time.Now().Add(time.Hour), "permissions": req.Permissions,
			"repository_selection": "selected", "repositories": []github.Repository{a.repo}})
		return w.Result(), nil
	}
	// Check completion uses only the inbox grant and reads back every
	// published root, even when its severity is below the threshold.
	hasGrant := func(need string) bool {
		return r.Header.Get("Authorization") == "Bearer offline-grant-"+need
	}
	if hasGrant("pull_requests:read") {
		if r.Method == "GET" && r.URL.Path == fmt.Sprintf("/repos/%s/pulls/%d/comments", repository, a.pr.Number) {
			roots := []any{}
			for i := range a.reviews {
				root := int64(31 + i)
				roots = append(roots, github.Comment{ID: root, User: github.User{Type: "Bot"}, Via: &github.AppInfo{ID: 17}})
				if a.answered {
					roots = append(roots, map[string]any{"id": root + 1000, "in_reply_to_id": root,
						"user": github.User{ID: 77, Type: "User", Login: "maintainer"}, "author_association": "MEMBER",
						"body": "Intentional: The documented palette limit applies only to new plans."})
				}
			}
			send(roots)
			return w.Result(), nil
		}
		if r.Method == "POST" && r.URL.Path == "/graphql" {
			var query struct {
				Query     string
				Variables struct {
					Owner, Name string
					Number      int
				}
			}
			if json.Unmarshal(body, &query) != nil || !strings.HasPrefix(query.Query, "query ArgusReviewThreads(") ||
				query.Variables.Owner+"/"+query.Variables.Name != repository || query.Variables.Number != a.pr.Number {
				return reject("unexpected discussion query or repository")
			}
			nodes := []any{}
			total := 1
			if a.answered {
				total++
			}
			for i := range a.reviews {
				nodes = append(nodes, map[string]any{"id": fmt.Sprintf("T%d", i), "isResolved": a.answered, "isOutdated": false,
					"comments": map[string]any{"totalCount": total, "nodes": []any{map[string]any{"fullDatabaseId": 31 + i, "replyTo": nil}}}})
			}
			send(map[string]any{"data": map[string]any{"repository": map[string]any{
				"id": "R", "nameWithOwner": repository, "pullRequest": map[string]any{
					"id": "P", "number": a.pr.Number, "reviewThreads": map[string]any{"totalCount": len(nodes), "nodes": nodes, "pageInfo": map[string]bool{"hasNextPage": false}},
				},
			}}})
			return w.Result(), nil
		}
	}
	suffix, ok := strings.CutPrefix(r.URL.Path, "/repos/"+repository)
	if !ok {
		return reject("request outside generated repository")
	}
	pr := fmt.Sprintf("/pulls/%d", a.pr.Number)
	comments := fmt.Sprintf("/issues/%d/comments", a.pr.Number)
	need := "pull_requests:write"
	switch {
	case suffix == "" || suffix == pr:
		need = "pull_requests:read"
	case suffix == "/branches/main":
		need = "contents:read"
	case strings.HasPrefix(suffix, "/check-runs"):
		need = "checks:write"
	case strings.HasSuffix(suffix, "/reactions"):
		need = "issues:write"
	}
	if !hasGrant(need) {
		return reject("incorrect grant for fake GitHub endpoint")
	}
	switch r.Method + " " + suffix {
	case "GET ":
		a.repoReads++
		send(a.repo)
	case "GET /branches/main":
		send(map[string]any{"name": "main", "commit": map[string]string{"sha": a.base}})
	case "GET " + pr:
		a.prReads++
		if a.failFinalRead && a.prReads > 1 {
			w.WriteHeader(http.StatusForbidden)
		} else {
			send(a.pr)
		}
	case "GET " + comments, "GET " + pr + "/comments", "GET " + pr + "/reviews":
		send([]github.Comment{})
	case "POST " + comments, "PATCH /issues/comments/27":
		var c github.Comment
		if json.Unmarshal(body, &c) != nil || !strings.HasPrefix(c.Body, review.WalkthroughMarker) {
			return reject("malformed walkthrough")
		}
		a.walks = append(a.walks, c.Body)
		send(github.Comment{ID: 27})
	case "POST /issues/comments/55/reactions":
		var rx struct{ Content string }
		if json.Unmarshal(body, &rx) != nil {
			return reject("malformed command reaction")
		}
		a.reacts = append(a.reacts, rx.Content)
		send(struct{}{})
	case "POST " + pr + "/reviews":
		var rv github.Review
		if json.Unmarshal(body, &rv) != nil || rv.Event != "COMMENT" || rv.CommitID != a.head ||
			a.prReads < 2 || a.repoReads < 2 {
			return reject("published without final revision and project checks, wrong commit, or approval attempted")
		}
		a.reviews = append(a.reviews, rv)
		send(github.Comment{ID: 28})
	case "POST /check-runs":
		var start struct {
			Name, Status string
			Head         string `json:"head_sha"`
			Reference    string `json:"external_id"`
			Output       struct{ Title, Summary string }
		}
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if d.Decode(&start) != nil || start.Head != a.head || !strings.HasPrefix(start.Reference, "argus-") || start.Name != github.CheckName ||
			start.Status != "in_progress" || a.started != 0 || start.Output.Title != "Preparing the review" ||
			start.Output.Summary != "Argus is fetching this revision and checking the commits. Follow the run under Live activity in Argus." {
			return reject("check did not start exactly once on the approved head")
		}
		a.started++
		send(map[string]any{"id": 29, "head_sha": a.head, "name": github.CheckName, "app": map[string]int{"id": 17}})
	case "PATCH /check-runs/29":
		var finish struct {
			Status, Conclusion string
			Output             map[string]string
		}
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if d.Decode(&finish) != nil || a.started != 1 || a.finished != 0 || finish.Status != "completed" ||
			len(finish.Output) != 2 || finish.Output["summary"] == "" || finish.Output["title"] == "" {
			return reject("malformed or repeated check completion")
		}
		for _, text := range []string{title, claim, path, "package.json", "paint-rule", "verified-prior", "colors > 3"} {
			if bytes.Contains(body, []byte(text)) {
				return reject("private details appeared in a check result")
			}
		}
		a.finished++
		if a.denyFinish {
			w.WriteHeader(http.StatusForbidden)
		} else {
			a.conclusion = finish.Conclusion
			send(struct{}{})
		}
	default:
		return reject("unrecognized operation, publication route or merge request")
	}
	return w.Result(), nil
}

func (a *recorder) verify(t *testing.T, out review.Outcome, status, conclusion string, posted int) {
	t.Helper()
	history, err := json.Marshal(out)
	if err != nil || bytes.Contains(history, []byte(marker)) || bytes.Contains(history, []byte("offline-grant-")) {
		t.Fatal("worker diagnostics or private grant entered job history")
	}
	if out.Status != status || out.GateConclusion != conclusion || a.conclusion != conclusion {
		t.Fatalf("got run %q, recorded check %q, delivered check %q. Want %q and %q", out.Status, out.GateConclusion, a.conclusion, status, conclusion)
	}
	checks := 0
	if conclusion != "" || a.denyFinish {
		checks = 1
	}
	if a.started != checks || a.finished != checks || slices.Contains(a.grants, "checks:write") != (checks != 0) {
		t.Fatalf("expected %d check lifecycles, got %d starts and %d completion attempts", checks, a.started, a.finished)
	}
	if out.Posted != posted || len(a.reviews) != posted {
		t.Fatalf("expected %d findings posted, got %d recorded and %d reviews", posted, out.Posted, len(a.reviews))
	}
	if posted > 0 {
		c := a.reviews[0].Comments
		if len(c) != 1 || c[0].Path != path || c[0].Side != "RIGHT" || c[0].Line != 2 || !strings.Contains(c[0].Body, title) {
			t.Fatal("a corroborated finding lost its changed line, title or side")
		}
	}
	if (status != "completed" || a.denyFinish) && len(a.reviews) == 0 {
		for i, text := range a.walks {
			// A check-finalization error happens after the completed clean
			// walkthrough. Only a released partial result can also name a
			// verified file, and only in the final partial walkthrough.
			partial := status == "partial" && i == len(a.walks)-1 && out.Coverage != nil && out.Coverage.Verified > 0 && strings.Contains(text, "**Partial review**")
			if strings.Contains(text, title) || strings.Contains(text, claim) || (!a.denyFinish && !partial && strings.Contains(text, path)) {
				t.Fatal("a stopped review released findings in a walkthrough")
			}
		}
	}
	if out.Restricted && (len(a.walks)+len(a.reviews)+len(a.reacts) > 0 ||
		slices.Contains(a.grants, "pull_requests:write") || slices.Contains(a.grants, "issues:write")) {
		t.Fatal("restricted review used a publication permission or comment endpoint")
	}
}
