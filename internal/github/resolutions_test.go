package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

// Reuse the thread fixture for App grant and GraphQL assertions. Only the
// inline listing and authenticated bot identity lookup are new requests.
type resolutionFixture struct {
	*threadFixture
	rest        []string
	restStatus  int
	links       []string
	reads       int
	appLookups  int
	appIdentity string
}

func resolutionClient(t *testing.T) (*Client, *resolutionFixture) {
	t.Helper()
	c, g := threadClient(t)
	f := &resolutionFixture{threadFixture: g, appIdentity: `{"id":42,"slug":"canonical"}`}
	c.app.HTTP.Transport = f
	return c, f
}

func (f *resolutionFixture) load(list string, nodes ...string) {
	f.rest, f.links, f.restStatus, f.reads = []string{list}, nil, 200, 0
	f.pages, f.cursors, f.status = []string{threadResponse(len(nodes), false, "", nodes...)}, nil, 200
}

func (f *resolutionFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodPost {
		return f.threadFixture.RoundTrip(r)
	}
	reply := func(status int, body, link string) (*http.Response, error) {
		h := make(http.Header)
		if link != "" {
			h.Set("Link", link)
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if r.Method != http.MethodGet || r.URL.Host != "fixture.invalid" {
		f.t.Error("unexpected request outside resolution fixture")
		return reply(400, "", "")
	}
	if r.URL.Path == "/app" && r.URL.RawQuery == "" && r.Header.Get("Authorization") != "Bearer thread-fixture" {
		f.appLookups++
		return reply(200, f.appIdentity, "")
	}
	i := f.reads
	f.reads++
	if i >= len(f.rest) || r.Header.Get("Authorization") != "Bearer thread-fixture" ||
		!strings.EqualFold(r.URL.Path, "/repos/team/project/pulls/7/comments") || r.URL.RawQuery != fmt.Sprintf("per_page=100&page=%d", i+1) {
		f.t.Error("unexpected resolution listing, grant or page")
		return reply(400, "", "")
	}
	link := ""
	if i < len(f.links) {
		link = f.links[i]
	}
	return reply(f.restStatus, f.rest[i], link)
}

func resolutionListing(t *testing.T, rows ...any) string {
	t.Helper()
	out, err := json.Marshal(rows)
	if err != nil {
		t.Fatal("cannot encode fixture")
	}
	return string(out)
}

func resolutionRoot(id int64) map[string]any {
	return map[string]any{
		"id": id, "user": User{ID: 123, Type: "Bot", Login: "canonical[bot]"},
		"performed_via_github_app": map[string]int64{"id": 42},
		"body":                     "Fixed: added request validation", // root text is never a reply
	}
}

func resolutionReply(id, root int64, body string) map[string]any {
	return map[string]any{
		"id": id, "in_reply_to_id": root, "body": body, "author_association": "MEMBER",
		"user": User{ID: 77, Type: "User", Login: "maintainer"},
	}
}

func resolutionNode(id int64, replies int, resolved, outdated bool) string {
	return fmt.Sprintf(`{"id":"T_%d","isResolved":%t,"isOutdated":%t,"comments":{"totalCount":%d,"nodes":[{"fullDatabaseId":"%d","replyTo":null}]}}`, id, resolved, outdated, replies+1, id)
}

func TestReviewResolutionsCounts(t *testing.T) {
	c, f := resolutionClient(t)
	const large = 9007199254740993
	canonical := resolutionRoot(2)
	canonical["performed_via_github_app"] = nil
	canonical["body"] = "No marker or template is required."
	foreign := resolutionRoot(5)
	foreign["performed_via_github_app"] = map[string]int64{"id": 43}
	human := resolutionRoot(6)
	human["user"] = User{ID: 88, Login: "canonical", Type: "User"}
	other := resolutionRoot(7)
	delete(other, "performed_via_github_app")
	other["user"] = User{ID: 321, Login: "unrelated[bot]", Type: "Bot"}

	f.load(resolutionListing(t,
		resolutionReply(20, large, "Fixed: added request validation"), // preceding root
		resolutionRoot(large), canonical, resolutionRoot(3), resolutionRoot(4), foreign, human, other,
		resolutionReply(21, 2, "INTENTIONAL: preserve existing client compatibility"),
		resolutionReply(22, 3, "thanks"), resolutionReply(23, 5, "Fixed: handled missing argument"),
		resolutionReply(24, 6, "False positive: callers already validate"),
	), resolutionNode(large, 1, true, false), resolutionNode(2, 1, false, true),
		resolutionNode(3, 1, true, true), resolutionNode(4, 0, false, false),
		resolutionNode(5, 1, false, false), resolutionNode(6, 1, true, false), resolutionNode(7, 0, false, false))
	got, err := c.ReviewResolutions(t.Context(), "TEAM/project", 7)
	wire, marshalErr := json.Marshal(got)
	if err != nil || marshalErr != nil || string(wire) != `{"total":4,"open":2,"missingReasons":2}` ||
		f.appLookups != 1 || len(f.cursors) != 1 || f.reads != 1 {
		t.Fatalf("incorrect counts, root attribution or response shape: %+v %v", got, err)
	}
}

func TestDiscussionChecklistKeepsOnlyActionableAppThreads(t *testing.T) {
	c, f := resolutionClient(t)
	const large = 9007199254740993
	other := resolutionRoot(19)
	other["performed_via_github_app"] = map[string]int64{"id": 43}
	list := resolutionListing(t, resolutionRoot(large), resolutionRoot(11), resolutionRoot(12), resolutionRoot(13), other,
		resolutionReply(21, large, "not a reason"), resolutionReply(22, 11, "Fixed: added receipt checks"),
		resolutionReply(23, 13, "Intentional: preserve earlier behavior"))
	nodes := []string{resolutionNode(large, 1, true, true), resolutionNode(11, 1, false, false),
		resolutionNode(12, 0, false, true), resolutionNode(13, 1, true, false), resolutionNode(19, 0, false, false)}
	f.load(list, nodes...)
	got, err := c.ReviewChecklist(t.Context(), "team/project", 7)
	wire, encodeErr := json.Marshal(got)
	const want = `{"total":4,"open":2,"missingReasons":2,"pending":[{"root":"9007199254740993","open":false,"missingReason":true,"outdated":true},{"root":"11","open":true,"missingReason":false,"outdated":false},{"root":"12","open":true,"missingReason":true,"outdated":true}]}`
	if err != nil || encodeErr != nil || string(wire) != want || f.reads != 1 || len(f.cursors) != 1 {
		t.Fatalf("incorrect checklist or unexpected fields: %s %v", wire, err)
	}
	f.load(list, nodes[:len(nodes)-1]...)
	if got, err := c.ReviewChecklist(t.Context(), "team/project", 7); err == nil || got.Total != 0 || len(got.Pending) != 0 {
		t.Fatal("partial reconciliation must return no links")
	}
}

func TestReviewResolutionsSameThreadAndAuthor(t *testing.T) {
	c, f := resolutionClient(t)
	trusted := User{ID: 21, Login: "case-Reviewer", Type: "User"}
	for _, tc := range []struct {
		label, association string
		user               User
		via                bool
		valid              bool
	}{
		{"member", "MEMBER", trusted, false, true},
		{"owner", "OWNER", trusted, false, true},
		{"collaborator", "COLLABORATOR", trusted, false, true},
		{"contributor", "CONTRIBUTOR", trusted, false, false},
		{"outsider", "NONE", trusted, false, false},
		{"unknown", "", trusted, false, false},
		{"association case", "member", trusted, false, false},
		{"app", "OWNER", trusted, true, false},
		{"bot account", "OWNER", User{ID: 2, Type: "Bot", Login: "maintainer"}, false, false},
		{"bot name", "MEMBER", User{ID: 2, Type: "User", Login: "maintainer[bot]"}, false, false},
		{"ghost", "OWNER", User{ID: 2, Type: "User", Login: "Ghost"}, false, false},
		{"zero id", "OWNER", User{Type: "User", Login: "maintainer"}, false, false},
		{"invalid login", "OWNER", User{ID: 2, Type: "User", Login: "other/user"}, false, false},
		{"missing login", "OWNER", User{ID: 2, Type: "User"}, false, false},
		{"missing type", "OWNER", User{ID: 2, Login: "maintainer"}, false, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			reply := resolutionReply(91, 1, "False positive: callers already validate")
			reply["user"], reply["author_association"] = tc.user, tc.association
			if tc.via {
				reply["performed_via_github_app"] = map[string]int{"id": 73}
			}
			f.load(resolutionListing(t, resolutionRoot(1), resolutionRoot(2), reply,
				resolutionReply(92, 2, "Not applicable: fixture excludes archived repositories"),
				resolutionReply(93, 2, "Fixed: added request validation")),
				resolutionNode(1, 1, true, false), resolutionNode(2, 2, true, false))
			want := DiscussionStatus{Total: 2}
			if !tc.valid {
				want.MissingReasons = 1
			}
			if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err != nil || got != want {
				t.Fatalf("reason credited to wrong author or discussion: %+v %v", got, err)
			}
		})
	}
}

func TestResolutionReason(t *testing.T) {
	for _, valid := range []string{
		"Fixed: Added request validation.",
		"Fixed: `guard()` now checks branch ownership.",
		"Fixed: request ``owner`` checks `branch` ownership.",
		"  iNtEnTiOnAl: caller controls request lifetime  ",
		"False positive: callers already validate",
		"NOT APPLICABLE:\nWindows clients only",
		"Fixed: Clients now retry.\n\n> Previous behavior",
	} {
		if !resolutionReason(valid) {
			t.Error("valid reason was rejected")
		}
	}
	for _, invalid := range []string{
		"", "Fixed", "fixed:", "Fixed:   ", "Fixed: added checks", "Intentional: keep this",
		"Reason: added request validation", "Not applicable - fixture testing only",
		"Fixed: ... 42 #423", "Fixed: yup yup yup", "Fixed: a b c", "Fixed: done thanks okay",
		"Fixed: Thanks for the catch!", "Fixed: looks good to me", "Fixed: I will do this later",
		"Fixed: please mark resolved", "Fixed: this is done now", "Fixed: https://fixture.invalid/one/two/three",
		"> Fixed: added request validation", "Fixed: > added request validation", "Fixed:\n> added request validation",
		"Fixed: \"added request validation\"", "Fixed: ‘added request validation’",
		"Fixed: `added request validation`", "Fixed: ``added request validation``", "Fixed: `guard()` checks branches",
		"    Fixed: added request validation", "Fixed:\n    added request validation",
		"Fixed: <!-- added request validation -->", "Fixed: ```\nadded request validation\n```",
		"\nAcknowledged.\nFixed: added request validation",
	} {
		if resolutionReason(invalid) {
			t.Error("placeholder, quoted reply or missing reason accepted")
		}
	}
}

func TestReviewResolutionsScopedAndEmpty(t *testing.T) {
	c, f := resolutionClient(t)
	f.load("[]")
	for grant := discover; grant < accessCount; grant++ {
		if grant == inbox {
			continue
		}
		other := &Client{app: c.app, scope: scope{7, inboxRepo, grant}}
		got, err := other.ReviewResolutions(t.Context(), inboxRepo, 7)
		if !errors.Is(err, errScope) || got != (DiscussionStatus{}) {
			t.Fatal("accepted a non-inbox grant")
		}
	}
	for _, tc := range []struct {
		repo   string
		number int
		want   error
	}{
		{"different/project", 7, errScope},
		{"team/project/other", 7, errScope},
		{inboxRepo, 0, errInput},
		{inboxRepo, -1, errInput},
	} {
		if got, err := c.ReviewResolutions(t.Context(), tc.repo, tc.number); !errors.Is(err, tc.want) || got != (DiscussionStatus{}) {
			t.Fatal("invalid repository or PR accepted")
		}
	}
	if math.MaxInt > math.MaxInt32 {
		if _, err := c.ReviewResolutions(t.Context(), inboxRepo, math.MaxInt); !errors.Is(err, errInput) {
			t.Fatal("accepted PR number beyond GraphQL integer range")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.ReviewResolutions(ctx, inboxRepo, 7); !errors.Is(err, context.Canceled) || f.reads != 0 || len(f.cursors) != 0 {
		t.Fatal("invalid or canceled request contacted GitHub")
	}
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err != nil || got != (DiscussionStatus{}) ||
		f.reads != 1 || len(f.cursors) != 1 || f.appLookups != 0 {
		t.Fatal("empty listing was not verified against GraphQL")
	}
}

func TestReviewResolutionsIncomplete(t *testing.T) {
	c, f := resolutionClient(t)
	root := resolutionRoot(1)
	row := resolutionListing(t, root)
	graphRoot := resolutionNode(1, 0, true, false)
	other := resolutionNode(2, 0, true, false)
	reply := resolutionReply(2, 1, "Fixed: sentinel-private added request validation")
	for _, tc := range []struct {
		label, list string
		nodes       []string
	}{
		{"hidden root", "[]", []string{graphRoot}},
		{"missing GraphQL root", row, nil},
		{"wrong GraphQL root", row, []string{other}},
		{"omitted REST root", row, []string{graphRoot, other}},
		{"missing reply", row, []string{resolutionNode(1, 1, true, false)}},
		{"extra reply", resolutionListing(t, root, reply), []string{graphRoot}},
		{"orphan reply", resolutionListing(t, reply), nil},
		{"reply to reply", resolutionListing(t, root, reply, resolutionReply(3, 2, "ok")), []string{resolutionNode(1, 2, true, false)}},
		{"duplicate root", resolutionListing(t, root, root), []string{graphRoot}},
		{"duplicate reply", resolutionListing(t, root, reply, reply), []string{resolutionNode(1, 2, true, false)}},
		{"zero id", resolutionListing(t, resolutionRoot(0)), nil},
		{"negative parent", resolutionListing(t, root, resolutionReply(2, -1, "done")), []string{graphRoot}},
		{"explicit zero parent", resolutionListing(t, root, resolutionReply(2, 0, "done")), []string{graphRoot, other}},
		{"missing user", `[{"id":1}]`, []string{graphRoot}},
		{"unknown root type", `[{"id":1,"user":{"type":"bot","login":"name"}}]`, []string{graphRoot}},
		{"unknown app id", `[{"id":1,"user":{"type":"Bot","login":"canonical[bot]"},"performed_via_github_app":{}}]`, []string{graphRoot}},
		{"duplicate app id", strings.Replace(row, `"id":42`, `"id":73,"id":42`, 1), []string{graphRoot}},
		{"duplicate user type", strings.Replace(row, `"type":"Bot"`, `"type":"User","type":"Bot"`, 1), []string{graphRoot}},
		{"duplicate association", strings.Replace(resolutionListing(t, root, reply), `"author_association"`, `"author_association":"NONE","author_association"`, 1), []string{resolutionNode(1, 1, true, false)}},
		{"wrong case", strings.Replace(row, `"user"`, `"User"`, 1), []string{graphRoot}},
		{"invalid top level", "null", nil},
		{"empty row", "[null]", nil},
		{"trailing data", row + "[]", []string{graphRoot}},
		{"truncated", row[:len(row)-1], []string{graphRoot}},
		{"invalid UTF-8", "[" + string([]byte{0xff}) + "]", nil},
		{"ambiguous graph", row, []string{strings.Replace(graphRoot, `"isResolved":true`, `"isResolved":null`, 1)}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f.load(tc.list, tc.nodes...)
			got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7)
			if err == nil || got != (DiscussionStatus{}) || strings.Contains(err.Error(), "sentinel-private") {
				t.Fatal("partial, ambiguous or sensitive result returned")
			}
		})
	}
	for _, code := range []int{204, 206, 404} {
		f.load(row, graphRoot)
		f.restStatus = code
		if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err == nil || got != (DiscussionStatus{}) || len(f.cursors) != 0 {
			t.Fatal("non-200 listing was accepted")
		}
	}
	f.load(row, graphRoot)
	f.pages[0] = strings.Replace(f.pages[0], `{"data":`, `{"errors":[{"message":"sentinel-private"}],"data":`, 1)
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err == nil || got != (DiscussionStatus{}) || strings.Contains(err.Error(), "sentinel-private") {
		t.Fatal("accepted or exposed GraphQL error")
	}
	delete(root, "performed_via_github_app")
	f.load(resolutionListing(t, root), graphRoot)
	f.appIdentity = `{"id":99,"slug":"canonical"}`
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err == nil || got != (DiscussionStatus{}) || f.appLookups != 1 {
		t.Fatal("could not verify authenticated App yet returned counts")
	}
}

func TestReviewResolutionsPagination(t *testing.T) {
	c, f := resolutionClient(t)
	rows := []any{resolutionRoot(1)}
	for n := int64(2); n <= 100; n++ {
		rows = append(rows, resolutionReply(n, 1, "done"))
	}
	first := resolutionListing(t, rows...)
	last := resolutionListing(t, resolutionReply(101, 1, "Fixed: added input validation"))
	const next = `<https://ignored.invalid/unrelated>; rel="next"`
	const prev = `<https://ignored.invalid/unrelated>; rel="prev"`
	f.load(first, resolutionNode(1, 100, true, false))
	f.rest, f.links = append(f.rest, last), []string{next, prev}
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err != nil || got != (DiscussionStatus{Total: 1}) || f.reads != 2 {
		t.Fatalf("missing last-page reply: %+v %v", got, err)
	}
	f.load(first, resolutionNode(1, 99, true, false))
	f.rest = append(f.rest, "[]")
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err != nil || got != (DiscussionStatus{Total: 1, MissingReasons: 1}) || f.reads != 2 {
		t.Fatal("failed to verify a full page without a Link header")
	}
	f.load(first, resolutionNode(1, 99, true, false))
	f.rest, f.links = append(f.rest, "[]"), []string{next}
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err == nil || got != (DiscussionStatus{}) {
		t.Fatal("accepted a missing continuation")
	}
	f.load(resolutionListing(t, rows[0]), resolutionNode(1, 0, true, false))
	f.links = []string{next}
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); err == nil || got != (DiscussionStatus{}) {
		t.Fatal("accepted a contradictory short page")
	}
	f.load(resolutionListing(t, append(rows, resolutionReply(101, 1, "done"))...), resolutionNode(1, 100, true, false))
	if got, err := c.ReviewResolutions(t.Context(), inboxRepo, 7); !errors.Is(err, errSize) || got != (DiscussionStatus{}) {
		t.Fatal("accepted more than one page in a response")
	}
}
