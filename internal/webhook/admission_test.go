package webhook

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const commandEvent = `{"action":"created","installation":{"id":7},"repository":` + privateRepo + `,
	"issue":{"number":12,"pull_request":{}},"comment":{"id":5,"body":"@argus review",
	"author_association":"OWNER","user":{"type":"User"}}}`

// Vary one property of a known-good, signed fixture. A nil value represents
// an omitted property. Raw JSON null is tested separately.
func changeDelivery(t *testing.T, body, path string, value any) string {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(body), &obj); err != nil {
		t.Fatal(err)
	}
	dst := obj
	for {
		key, rest, more := strings.Cut(path, ".")
		if !more {
			if value == nil {
				delete(dst, key)
			} else {
				dst[key] = value
			}
			break
		}
		next, ok := dst[key].(map[string]any)
		if !ok {
			t.Fatalf("missing object %s in test fixture", key)
		}
		dst, path = next, rest
	}
	out, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func requireIgnored(t *testing.T, event, body string) {
	t.Helper()
	if j, action, _ := parse(event, []byte(body), "argus"); action != ignore || j != (Job{}) {
		t.Fatal("parse returned an ineligible review")
	}
	var callbacks int
	h := &Handler{
		Secret: []byte("s"), Bot: "argus",
		Admit:  func(Job) bool { callbacks++; return true },
		Push:   func(Job) bool { callbacks++; return true },
		Cancel: func(Job) { callbacks++ },
	}
	rec := deliver(h, event, body, "ignored")
	if rec.Code != http.StatusNoContent || callbacks != 0 ||
		len(h.replays.accepted) != 0 || len(h.replays.pending) != 0 {
		t.Fatalf("ineligible review triggered work or saved a receipt, status %d", rec.Code)
	}
}

func TestReviewRequiresExplicitPrivateRepository(t *testing.T) {
	for event, original := range map[string]string{
		"pull_request": fmt.Sprintf(prEvent, "opened", "false"), "issue_comment": commandEvent,
	} {
		t.Run(event, func(t *testing.T) {
			for _, private := range []any{nil, false, json.RawMessage("null"), "true", 1} {
				requireIgnored(t, event, changeDelivery(t, original, "repository.private", private))
			}
			for _, visibility := range []string{"public", "internal", "unknown", ""} {
				requireIgnored(t, event, changeDelivery(t, original, "repository.visibility", visibility))
			}
			// Even an explicit "private" string cannot supply an absent boolean.
			noFlag := changeDelivery(t, original, "repository.private", nil)
			requireIgnored(t, event, changeDelivery(t, noFlag, "repository.visibility", "private"))
		})
	}
}

func TestPullRequestNeedsSamePrivateRepositoryAndTrustedAuthor(t *testing.T) {
	good := fmt.Sprintf(prEvent, "opened", "false")
	requireIgnored(t, "pull_request", changeDelivery(t, good, "repository.fork", true))
	requireIgnored(t, "pull_request", changeDelivery(t, good, "sender", map[string]string{"type": "Bot"}))
	for _, side := range []string{"head", "base"} {
		t.Run(side, func(t *testing.T) {
			repo := "pull_request." + side + ".repo"
			for _, tc := range []struct {
				key   string
				value any
			}{
				{"", nil}, {"", json.RawMessage("null")}, {".id", nil}, {".id", 0}, {".id", 23},
				{".full_name", nil}, {".full_name", "another/r"}, {".full_name", "o/another"},
				{".fork", true}, {".private", false}, {".private", nil}, {".visibility", "public"},
			} {
				requireIgnored(t, "pull_request", changeDelivery(t, good, repo+tc.key, tc.value))
			}
		})
	}
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"user", nil}, {"user", json.RawMessage("null")}, {"user.id", nil}, {"user.id", 0},
		{"user.type", nil}, {"user.type", "Bot"}, {"user.type", "Mannequin"}, {"user.type", "Organization"},
		{"user.login", nil}, {"user.login", " "}, {"user.login", "ghost"}, {"user.login", "robot[bot]"},
		{"author_association", nil}, {"author_association", "NONE"}, {"author_association", "CONTRIBUTOR"},
		{"author_association", "FIRST_TIME_CONTRIBUTOR"}, {"author_association", "member"},
	} {
		requireIgnored(t, "pull_request", changeDelivery(t, good, "pull_request."+tc.key, tc.value))
	}
}

func TestTrustedPrivateDeliveriesCannotAttachManualApproval(t *testing.T) {
	approval := map[string]any{"Head": validHead, "Restricted": true, "SupplyRun": "fixture"}
	for _, role := range []string{"OWNER", "MEMBER", "COLLABORATOR"} {
		for _, action := range []string{"opened", "reopened", "synchronize", "ready_for_review", "created"} {
			t.Run(role+"/"+action, func(t *testing.T) {
				event, association := "pull_request", "pull_request.author_association"
				body := fmt.Sprintf(prEvent, action, "false")
				if action == "created" {
					event, association, body = "issue_comment", "comment.author_association", commandEvent
				} else {
					body = changeDelivery(t, body, "pull_request.head.repo.full_name", "O/R")
				}
				body = changeDelivery(t, body, association, role)
				body = changeDelivery(t, body, "repository.visibility", "private")
				body = changeDelivery(t, body, "approval", approval)
				var jobs []Job
				h := &Handler{Secret: []byte("s"), Bot: "argus", Admit: func(j Job) bool {
					jobs = append(jobs, j)
					return true
				}}
				if got := deliver(h, event, body, "").Code; got != 202 || len(jobs) != 1 {
					t.Fatalf("eligible delivery returned %d with %d jobs", got, len(jobs))
				}
				job := jobs[0]
				if job.Approval != nil || job.ID != "" || job.RepositoryID != 22 || job.Number != 12 ||
					(event == "pull_request" && (job.Reason != action || job.Head != validHead)) ||
					(event == "issue_comment" && (job.Reason != "command" || job.CommentID != 5 || job.Head != "")) {
					t.Fatal("delivery changed review identity or supplied an approval")
				}
			})
		}
	}
	var job Job
	if err := json.Unmarshal([]byte(`{"Approval":{"Restricted":true,"SupplyRun":"fixture"}}`), &job); err != nil || job.Approval != nil {
		t.Fatal("approval is writable through JSON")
	}
	job.Approval = &Approval{Restricted: true, Head: "fixture"}
	if raw, err := json.Marshal(job); err != nil || strings.Contains(string(raw), "fixture") {
		t.Fatal("approval appeared in job JSON")
	}
}

func TestControlRoutesSurviveLossOfReviewEligibility(t *testing.T) {
	for _, private := range []any{nil, false} {
		var stopped, mapped int
		h := &Handler{
			Secret: []byte("s"),
			Admit:  func(Job) bool { t.Fatal("control delivery started a review"); return false },
			Cancel: func(j Job) {
				if j.Number != 12 || j.RepositoryID != 22 || j.Approval != nil {
					t.Fatal("wrong cancellation target")
				}
				stopped++
			},
			Push: func(j Job) bool {
				if j.Number != 0 || j.RepositoryID != 22 || j.Approval != nil {
					t.Fatal("wrong map target")
				}
				mapped++
				return true
			},
		}
		for _, action := range []string{"closed", "converted_to_draft", "synchronize"} {
			body := fmt.Sprintf(`{"action":%q,"installation":{"id":7},"repository":%s,"pull_request":{"number":12,"draft":true}}`, action, privateRepo)
			body = changeDelivery(t, body, "repository.private", private)
			body = changeDelivery(t, body, "sender", map[string]string{"type": "Bot"})
			if got := deliver(h, "pull_request", body, "").Code; got != 202 {
				t.Fatalf("lost cancellation %s, status %d", action, got)
			}
		}
		body := fmt.Sprintf(`{"installation":{"id":7},"repository":{"id":22,"full_name":"o/r","default_branch":"main"},"ref":"refs/heads/main","after":%q}`, validHead)
		body = changeDelivery(t, body, "repository.private", private)
		if got := deliver(h, "push", body, "").Code; got != 202 || stopped != 3 || mapped != 1 {
			t.Fatalf("control callbacks status %d, stopped %d, mapped %d", got, stopped, mapped)
		}
	}
}
