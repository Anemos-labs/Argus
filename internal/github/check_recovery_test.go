package github

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Requests never leave the in-memory transport. Use the real Checks scope,
// response decoding, rate limits and context deadlines.
func checkClient(t *testing.T, handler watchTransport) *Client {
	t.Helper()
	s := scope{7, "org/project", checks}
	a := &App{ID: 42, API: "https://example.invalid", HTTP: &http.Client{Transport: handler}, now: time.Now,
		paused: make(map[int64]time.Time),
		tokens: map[scope]token{s: {value: "checks", expires: time.Now().Add(time.Hour)}}}
	c, err := a.ChecksClientFor(t.Context(), s.installation, s.repo)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkReply(code int, data any) (*http.Response, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}

func pendingCheck(head, reference string) map[string]any {
	return map[string]any{
		"id": 314, "app": map[string]int{"id": 42}, "head_sha": head,
		"name": CheckName, "external_id": reference, "status": "in_progress",
		"completed_at": nil, "conclusion": nil,
	}
}

func TestLostCheckStart(t *testing.T) {
	for _, mode := range []string{"match", "duplicate", "incomplete", "missing", "completed", "different-app", "different-head", "denied", "bad-reply"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sha := strings.Repeat("a", 40)
				var reference string
				var posts, reads int
				c := checkClient(t, func(req *http.Request) (*http.Response, error) {
					if req.Header.Get("Authorization") != "Bearer checks" {
						t.Fatal("wrong scope")
					}
					switch req.Method + " " + req.URL.Path {
					case "POST /repos/org/project/check-runs":
						posts++
						var sent checkSnapshot
						if json.NewDecoder(req.Body).Decode(&sent) != nil || sent.Head != sha || !strings.HasPrefix(sent.Reference, "argus-") ||
							sent.Name != CheckName || sent.Output != checkStages["fetch"] || sent.Status != "in_progress" {
							t.Fatal("incorrect check creation")
						}
						reference = sent.Reference
						if mode == "denied" {
							return checkReply(403, nil)
						}
						if mode == "bad-reply" {
							return checkReply(201, nil)
						}
						return nil, io.ErrUnexpectedEOF
					case "GET /repos/org/project/commits/" + sha + "/check-runs":
						reads++
						q := req.URL.Query()
						if len(q) != 4 || q.Get("app_id") != "42" || q.Get("check_name") != CheckName || q.Get("filter") != "all" ||
							q.Get("per_page") != "100" || reference == "" {
							t.Fatal("lookup not limited to this app and commit")
						}
						row := pendingCheck(sha, reference)
						other := pendingCheck(sha, "other")
						other["id"] = 301
						rows := []map[string]any{other, row}
						switch mode {
						case "duplicate":
							other["external_id"] = reference
						case "missing":
							rows = rows[:1]
						case "completed":
							row["status"] = "completed"
						case "different-app":
							row["app"] = map[string]int{"id": 18}
						case "different-head":
							row["head_sha"] = strings.Repeat("b", 40)
						}
						count := len(rows)
						if mode == "incomplete" {
							count++
						}
						return checkReply(200, map[string]any{"total_count": count, "check_runs": rows})
					default:
						t.Fatalf("unexpected %s request", req.Method)
						return nil, nil
					}
				})
				r, err := c.StartCheck(t.Context(), "org/project", sha)
				want := mode == "match" || mode == "bad-reply"
				if want && (err != nil || r == nil || r.id != 314 || r.reference != reference) || !want && (err == nil || r != nil) {
					t.Fatal("wrong check recovered")
				}
				if posts != 1 || (mode == "denied" && reads != 0) || (mode != "denied" && reads != 1) {
					t.Fatalf("check creation writes=%d reads=%d", posts, reads)
				}
			})
		})
	}
}

func TestAmbiguousCheckCompletion(t *testing.T) {
	for _, tc := range []struct {
		mode          string
		reason        CheckReason
		writes, reads int
		ok            bool
	}{
		{"accepted", CheckIncomplete, 1, 1, true},
		{"retry", CheckInterrupted, 2, 1, true},
		{"retry", CheckFinding, 2, 1, true},
		{"retry", CheckDiscussions, 2, 1, true},
		{"lost-again", CheckPassed, 2, 2, true},
		{"still-open", CheckCanceled, 2, 2, false},
		{"denied", CheckPassed, 1, 0, false},
		{"canceled", CheckPassed, 1, 0, false},
		{"slow", CheckPassed, 2, 1, true},
		{"retry-after", CheckIncomplete, 2, 1, true},
		{"long-pause", CheckIncomplete, 1, 0, false},
		{"unavailable", CheckIncomplete, 1, 1, false},
		{"different-conclusion", CheckPassed, 1, 1, false},
		{"different-output", CheckIncomplete, 1, 1, false},
		{"different-time", CheckIncomplete, 1, 1, false},
		{"wrong-id", CheckIncomplete, 1, 1, false},
		{"wrong-head", CheckIncomplete, 1, 1, false},
		{"wrong-reference", CheckIncomplete, 1, 1, false},
		{"wrong-name", CheckIncomplete, 1, 1, false},
		{"wrong-app", CheckIncomplete, 1, 1, false},
		{"missing-state", CheckIncomplete, 1, 1, false},
		{"conflict", CheckIncomplete, 1, 1, false},
		{"already-finished", CheckIncomplete, 1, 1, false},
	} {
		t.Run(tc.mode+"-"+string(tc.reason), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				start := time.Now()
				var reads, writes int
				var first string
				sha := strings.Repeat("b", 40)
				row := pendingCheck(sha, "test-review")
				c := checkClient(t, func(req *http.Request) (*http.Response, error) {
					if req.URL.Path != "/repos/org/project/check-runs/314" || req.URL.RawQuery != "" ||
						req.Header.Get("Authorization") != "Bearer checks" {
						t.Fatal("unexpected check address or permission")
					}
					switch req.Method {
					case http.MethodPatch:
						writes++
						b, err := io.ReadAll(req.Body)
						if err != nil {
							t.Fatal(err)
						}
						if writes == 1 {
							first = string(b)
						}
						var sent struct {
							Status, Conclusion string
							Output             checkOutput
						}
						if string(b) != first || json.Unmarshal(b, &sent) != nil || sent.Status != "completed" ||
							sent.Conclusion != tc.reason.Conclusion() || sent.Output.Title != checkResult[tc.reason].title ||
							sent.Output.Summary != "Reviewed the change." {
							t.Fatal("invalid or inconsistent completion")
						}
						if writes == 2 && tc.mode != "lost-again" && tc.mode != "still-open" {
							return checkReply(200, nil)
						}
						switch tc.mode {
						case "denied":
							return checkReply(403, nil)
						case "canceled":
							cancel()
							return nil, context.Canceled
						case "slow":
							<-req.Context().Done()
							return nil, req.Context().Err()
						case "retry-after", "long-pause":
							reply, _ := checkReply(429, nil)
							reply.Header.Set("Retry-After", "3")
							if tc.mode == "long-pause" {
								reply.Header.Set("Retry-After", "60")
							}
							return reply, nil
						case "accepted":
							return nil, io.ErrUnexpectedEOF
						default:
							return checkReply(502, nil)
						}
					case http.MethodGet:
						reads++
						if tc.mode == "unavailable" {
							return checkReply(404, nil)
						}
						if tc.mode == "retry-after" && time.Since(start) < 3*time.Second {
							t.Error("read during GitHub cooldown")
						}
						reply := maps.Clone(row)
						if (tc.mode == "lost-again" && writes == 2) || tc.mode == "accepted" || strings.HasPrefix(tc.mode, "different-") {
							reply["status"] = "completed"
							reply["conclusion"] = tc.reason.Conclusion()
							reply["completed_at"] = time.Now()
							reply["output"] = checkOutput{checkResult[tc.reason].title, "Reviewed the change."}
						}
						switch tc.mode {
						case "different-conclusion":
							reply["conclusion"] = "failure"
						case "different-output":
							reply["output"] = checkOutput{"Unexpected", "Unknown"}
						case "different-time":
							reply["completed_at"] = nil
						case "wrong-id":
							reply["id"] = 99
						case "wrong-head":
							reply["head_sha"] = strings.Repeat("a", 40)
						case "wrong-reference":
							reply["external_id"] = "other"
						case "wrong-name":
							reply["name"] = "Other"
						case "wrong-app":
							delete(reply, "app")
						case "missing-state":
							delete(reply, "conclusion")
						case "conflict":
							reply["conclusion"] = "failure"
						case "already-finished":
							reply["completed_at"] = time.Now()
						}
						return checkReply(200, reply)
					default:
						t.Fatalf("unexpected %s request", req.Method)
						return nil, nil
					}
				})
				r := &CheckRun{client: c, repo: "org/project", id: 314, head: sha, reference: "test-review"}
				err := r.Finish(ctx, tc.reason, "Reviewed the change.")
				if (err == nil) != tc.ok || reads != tc.reads || writes != tc.writes || time.Since(start) >= 15*time.Second {
					t.Fatalf("writes=%d reads=%d elapsed=%s error=%v", writes, reads, time.Since(start), err)
				}
			})
		})
	}
}
