package review

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
)

// Exercise a complete multi-file PR with a real client, a dropped response,
// an author reply, a moved line, a changed finding and a repeated publication.
func TestGitHubDiscussionLifecycle(t *testing.T) {
	out := savedReportExample()
	out.Findings = make([]Summary, 30)
	for i := range out.Findings {
		out.Findings[i] = Summary{Title: fmt.Sprintf("Missing price on item %d", i), Path: fmt.Sprintf("cart/row_%d.go", i), Line: i + 1, Confirms: 3, Severity: "medium"}
	}
	plan, err := GitHubThreadPlan("o/r", 3, out)
	if err != nil {
		t.Fatal(err)
	}
	first := plan.Threads[0]
	root := func(id int64, login string) github.Comment {
		c := fixtureComment(id, login, first.Body)
		c.Path, c.OriginalLine, c.Line, c.OriginalCommitID, c.Side = first.Path, first.Line, first.Line, out.Head, "RIGHT"
		return c
	}
	reply := root(12, "argus[bot]")
	reply.InReplyTo = 11
	comments := []github.Comment{root(11, "someone[bot]"), reply}
	summary := []github.Comment{}
	var batches []int
	updates := 0
	const issues = "/repos/o/r/issues/3/comments"
	const pull = "/repos/o/r/pulls/3"
	_, client, _, _ := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
		respond := func(x any) { _ = json.NewEncoder(w).Encode(x) }
		switch r.Method + " " + r.URL.Path {
		case "GET " + issues:
			respond(summary)
		case "GET " + pull + "/comments":
			respond(comments)
		case "POST " + pull + "/reviews":
			var rv github.Review
			if json.NewDecoder(r.Body).Decode(&rv) != nil || rv.CommitID != out.Head || rv.Event != "COMMENT" || len(rv.Comments) == 0 {
				t.Fatal("invalid review")
			}
			batches = append(batches, len(rv.Comments))
			for _, row := range rv.Comments {
				if row.Side != "RIGHT" || row.Line < 1 || !strings.HasPrefix(row.Body, "<!-- argus:discussion:v1:") {
					t.Fatal("missing marker or position")
				}
				root := fixtureComment(int64(5000000000+len(comments)), "argus[bot]", row.Body)
				root.Path, root.OriginalLine, root.Line, root.OriginalCommitID, root.Side = row.Path, row.Line, row.Line, rv.CommitID, row.Side
				comments = append(comments, root)
			}
			if len(batches) == 1 {
				// The write was accepted before the gateway returned a failure.
				http.Error(w, "private fixture transport message", http.StatusBadGateway)
				return
			}
			respond(map[string]int{"id": 123})
		case "POST " + issues, "PATCH /repos/o/r/issues/comments/42":
			var payload github.Comment
			if json.NewDecoder(r.Body).Decode(&payload) != nil || strings.Count(payload.Body, "#discussion_r") != 30 ||
				strings.Contains(payload.Body, "#discussion_r11") || strings.Contains(payload.Body, "#discussion_r12") ||
				strings.Contains(payload.Body, "argus:link:") || strings.Contains(payload.Body, "private fixture") {
				t.Fatal("incorrect links")
			}
			if (r.Method == "POST") != (len(summary) == 0) {
				t.Fatal("unexpected summary write")
			}
			updates++
			summary = []github.Comment{fixtureComment(42, "argus[bot]", payload.Body)}
			respond(summary[0])
		default:
			t.Fatalf("unexpected operation %s", r.URL.Path)
		}
	})
	publish := func() GitHubReport {
		t.Helper()
		receipt, err := PublishGitHubThreads(t.Context(), client, "o/r", 3, out, func() bool { return true })
		if err != nil || receipt.Failed || receipt.ThreadFailure || len(receipt.Threads) != 30 || receipt.Withheld != 0 ||
			receipt.URL != "https://github.com/o/r/pull/3#issuecomment-42" {
			t.Fatalf("missing receipt %v", err)
		}
		return receipt
	}
	before := publish()
	publish()
	if len(batches) != 1 || batches[0] != 30 || updates != 1 {
		t.Fatal("duplicate threads, overwritten replies or unnecessary update")
	}
	// A push moved one finding. Keep its root if GitHub maps it, regardless
	// of changed votes. Another issue no longer has a current anchor.
	out.Head = strings.Repeat("e", 40)
	comments[2].Line += 12
	out.Findings[first.Index].Line += 12
	out.Findings[first.Index].Confirms++
	comments[3].Line = 0
	after := publish()
	if len(batches) != 2 || batches[1] != 1 || updates != 2 || before.Threads[0].URL != after.Threads[0].URL || before.Threads[1].URL == after.Threads[1].URL {
		t.Fatalf("wrong identity across push %v %d", batches, updates)
	}
	publish()
	if len(batches) != 2 || updates != 2 {
		t.Fatal("rerun duplicated a review")
	}
}

func TestGitHubDiscussionReadbackAndRevocation(t *testing.T) {
	for _, kind := range []string{"revoked", "partial", "ambiguous", "unavailable"} {
		t.Run(kind, func(t *testing.T) {
			out := savedReportExample()
			plan, err := GitHubThreadPlan("o/r", 3, out)
			if err != nil {
				t.Fatal(err)
			}
			writes, readbacks, summaries := 0, 0, 0
			_, client, _, _ := testPublisher(t, func(w http.ResponseWriter, r *http.Request) {
				send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
				switch r.Method + " " + r.URL.Path {
				case "GET /repos/o/r/issues/3/comments":
					send([]github.Comment{})
				case "GET /repos/o/r/pulls/3/comments":
					readbacks++
					if kind == "unavailable" {
						http.Error(w, "private", http.StatusForbidden)
						return
					}
					if writes == 0 {
						send([]github.Comment{})
						return
					}
					if kind == "ambiguous" {
						http.Error(w, "private", http.StatusForbidden)
						return
					}
					draft := plan.Threads[0]
					c := fixtureComment(987, "argus[bot]", draft.Body)
					c.Path, c.OriginalLine, c.OriginalCommitID, c.Side = draft.Path, draft.Line, out.Head, "RIGHT"
					send([]github.Comment{c})
				case "POST /repos/o/r/pulls/3/reviews":
					writes++
					send(map[string]int{"id": 110})
				case "POST /repos/o/r/issues/3/comments":
					summaries++
					var payload github.Comment
					if json.NewDecoder(r.Body).Decode(&payload) != nil || !strings.Contains(payload.Body, "Inline review incomplete") || strings.Contains(payload.Body, "private") {
						t.Fatal("missing or unsafe delivery notice")
					}
					send(fixtureComment(77, "argus[bot]", payload.Body))
				default:
					t.Fatal("unexpected request")
				}
			})
			rec, err := PublishGitHubThreads(t.Context(), client, "o/r", 3, out, func() bool { return kind != "revoked" })
			if err == nil || strings.Contains(err.Error(), "private") {
				t.Fatal("failure was hidden or disclosed private content")
			}
			if kind == "revoked" || kind == "unavailable" {
				if writes != 0 || summaries != 0 || !rec.Failed {
					t.Fatal("posted with incomplete access or state")
				}
			} else if writes != 1 || (kind == "partial" && readbacks != 3 || kind == "ambiguous" && readbacks != 2) || summaries != 1 || !rec.ThreadFailure || (len(rec.Threads) == 1) != (kind == "partial") {
				t.Fatal("incorrect receipt or repeated ambiguous write")
			}
		})
	}
}
