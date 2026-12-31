package github

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRefreshMatchesOnlyLatestAppCheck(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	head := strings.Repeat("d", 40)
	row := pendingCheck(head, "argus-example")
	row["status"], row["conclusion"], row["completed_at"] = "completed", "failure", now
	row["output"] = checkOutput{Title: checkResult[CheckFinding].title}
	rows := []any{row}
	c := checkClient(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Query().Get("app_id") != "42" || r.URL.Query().Get("check_name") != CheckName {
			t.Fatal("unexpected request")
		}
		return checkReply(200, map[string]any{"total_count": len(rows), "check_runs": rows})
	})
	check := func(id int64, at time.Time, want bool) {
		t.Helper()
		saved, e := c.CurrentCheck(t.Context(), "org/project", head, id, now.Add(-time.Minute), at, CheckFinding)
		if (e == nil) != want || want && saved.ID() != 314 {
			t.Fatal(id, e)
		}
	}
	check(0, now, true)
	check(314, now, true)
	check(315, now, false)
	check(0, now.Add(time.Minute), false)
	newer := pendingCheck(head, "argus-next")
	newer["id"] = 315
	rows = append(rows, newer)
	check(314, now, false)
}
func TestResolvedAnchorMatchesOnlyExplainedCurrentThreads(t *testing.T) {
	c, f := resolutionClient(t)
	root := resolutionRoot(1)
	root["body"] = "Medium · **Policy**\n\n**Round tax**\n"
	root["original_commit_id"], root["original_line"] = strings.Repeat("d", 40), 8
	root["line"], root["path"], root["side"] = 8, "cart.go", "RIGHT"
	for _, tc := range []struct {
		resolved, outdated bool
		reason             string
		want               int
	}{
		{true, false, "Intentional: Prices include local taxes", 1},
		{true, true, "Intentional: Prices include local taxes", 0},
		{false, false, "Intentional: Prices include local taxes", 0},
		{true, false, "ok", 0},
	} {
		f.load(resolutionListing(t, root, resolutionReply(2, 1, tc.reason)), resolutionNode(1, 1, tc.resolved, tc.outdated))
		_, anchors, err := c.ResolvedFindings(t.Context(), "team/project", 7)
		if err != nil || len(anchors) != tc.want {
			t.Fatal(tc, err, len(anchors))
		}
	}
}

func TestResolvedHeadingRetainsOnlyThePublishedMarkdownAndKey(t *testing.T) {
	c, f := resolutionClient(t)
	key := strings.Repeat("a", 64)
	title := `run\_job passes a\[b\] &gt; limit &amp; fails`
	root := decisionRoot(1)
	root["body"] = "<!-- argus:discussion:v1:" + key + " -->\n**🔵 Low · " + title + "**\n\nprivate extra details"
	reply := resolutionReply(2, 1, "False positive: The caller checks the count")
	load := func() { f.load(resolutionListing(t, root, reply), resolutionNode(1, 1, true, false)) }
	load()
	_, anchors, err := c.ResolvedFindings(t.Context(), "team/project", 7)
	if err != nil || len(anchors) != 1 || anchors[0].Title != title || anchors[0].DiscussionKey != key {
		t.Fatal("could not bind raw heading", err)
	}
	wire, err := json.Marshal(anchors)
	if err != nil || string(wire) != "[{}]" {
		t.Fatal("serialized resolution")
	}
	load()
	decisions, err := c.ReviewDecisions(t.Context(), "team/project", 7)
	if err != nil || len(decisions) != 1 || decisions[0].Title != "" {
		t.Fatal("changed decision disclosure")
	}
	for _, body := range []string{"unknown\n**Low · title**", "X · **Policy**\n\n**a\nb**", "X · **Policy**\n\n**a\tb**", "<!-- argus:discussion:v1:" + key + " -->\nLow · title**"} {
		if s, k := publishedHeading(body); s != "" || k != "" {
			t.Error("accepted malformed heading")
		}
	}
}
