package publishproof

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

// These requests go directly into ServeHTTP without opening a listener.
func deliver(t *testing.T, hook *webhook.Handler, api *recorder, action string, want int) {
	t.Helper()
	event := "pull_request"
	payload := map[string]any{
		"installation": map[string]int{"id": 9}, "repository": api.repo,
		"sender": map[string]string{"type": "User"}, "action": action,
	}
	if action == "command" {
		event = "issue_comment"
		payload["action"] = "created"
		payload["issue"] = map[string]any{"number": api.pr.Number, "pull_request": struct{}{}}
		payload["comment"] = map[string]any{"id": 55, "body": "@argus review", "author_association": "MEMBER", "user": map[string]string{"type": "User"}}
	} else {
		payload["pull_request"] = api.pr
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, hook.Secret)
	mac.Write(body)
	r := httptest.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(body))
	r.Header.Set("X-GitHub-Event", event)
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	hook.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s delivery status %d, want %d", action, w.Code, want)
	}
}

func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for the synthetic queue")
		var zero T
		return zero
	}
}

func TestQueuedPrivateReview(t *testing.T) {
	h := generate(t)
	for _, scenario := range []string{"current", "newer delivery", "head changed", "public at dispatch", "draft command", "command on fork"} {
		t.Run(scenario, func(t *testing.T) {
			f := h.trial(t, false, ballots{severity: "high"})
			// Keep the sole worker occupied until the test has observed the
			// queued job and applied the chosen metadata change.
			occupied, release := make(chan struct{}), make(chan struct{})
			result := make(chan review.Outcome, 1)
			q := queue.New(1, func(ctx context.Context, j webhook.Job) {
				if j.ID == "hold" {
					close(occupied)
					select {
					case <-ctx.Done():
					case <-release:
					}
					return
				}
				result <- f.runner.Run(ctx, j)
			})
			defer q.Close()
			if !q.TryAdd(webhook.Job{ID: "hold", Installation: 99, RepositoryID: 100}) {
				t.Fatal("could not occupy queue")
			}
			waitFor(t, occupied)
			hook := &webhook.Handler{Secret: []byte(rand.Text()), Bot: "argus", Admit: q.TryAdd}
			action := "opened"
			switch scenario {
			case "newer delivery":
				f.api.pr.Head.SHA = h.base
			case "draft command":
				action = "command"
				f.api.pr.Draft = true
			case "command on fork":
				action = "command"
				f.api.pr.Head.Repo.ID++
			}
			deliver(t, hook, f.api, action, http.StatusAccepted)
			deliver(t, hook, f.api, action, http.StatusNoContent)
			if scenario == "newer delivery" {
				f.api.pr.Head.SHA = h.head
				deliver(t, hook, f.api, "synchronize", http.StatusAccepted)
			}
			waiting, running := q.Snapshot()
			if len(waiting) != 1 || len(running) != 1 || running[0].ID != "hold" || waiting[0].Approval != nil ||
				waiting[0].RepositoryID != f.job.RepositoryID || waiting[0].Number != f.job.Number ||
				(action == "opened" && waiting[0].Head != h.head) || (action == "command" && waiting[0].CommentID != 55) {
				t.Fatal("replay, replacement or scope error in queued work")
			}
			if scenario == "head changed" {
				f.api.pr.Head.SHA = h.supply
			}
			if scenario == "public at dispatch" {
				f.api.repo.Private = false
			}
			close(release)
			out := waitFor(t, result)
			switch scenario {
			case "head changed", "public at dispatch", "command on fork":
				f.api.verify(t, out, "skipped", "", 0)
				if !slices.Equal(f.api.grants, []string{"pull_requests:read"}) || out.Workers != 0 || len(f.api.walks)+len(f.api.reacts) > 0 {
					t.Fatal("queued work obtained publishing access after losing eligibility")
				}
			default:
				f.api.verify(t, out, "completed", "failure", 1)
				if scenario == "draft command" && !slices.Equal(f.api.reacts, []string{"eyes", "rocket"}) {
					t.Fatal("trusted draft command did not complete its reaction lifecycle")
				}
			}
		})
	}
}

func TestCloseBeforeReleaseCancelsCheck(t *testing.T) {
	h := generate(t)
	f := h.trial(t, false, ballots{severity: "critical"})
	pending := make(chan struct{})
	var barrier sync.Once
	result := make(chan review.Outcome, 1)
	q := queue.New(1, func(ctx context.Context, j webhook.Job) {
		f.runner.Progress = func(o review.Outcome) {
			if o.Workers == 8 {
				barrier.Do(func() {
					close(pending)
					<-ctx.Done()
				})
			}
		}
		result <- f.runner.Run(ctx, j)
	})
	defer q.Close()
	hook := &webhook.Handler{Secret: []byte(rand.Text()), Bot: "argus", Admit: q.TryAdd, Cancel: func(j webhook.Job) {
		if !q.CancelJob(j) {
			t.Error("signed close did not cancel the active review")
		}
	}}
	deliver(t, hook, f.api, "opened", http.StatusAccepted)
	waitFor(t, pending)
	deliver(t, hook, f.api, "closed", http.StatusAccepted)
	out := waitFor(t, result)
	f.api.verify(t, out, "canceled", "cancelled", 0)
	if out.Workers != 8 || len(out.Findings) != 0 {
		t.Fatal("cancellation did not withhold already evaluated findings")
	}
}

func TestUntrustedAutomaticDeliveryNeverQueues(t *testing.T) {
	h := generate(t)
	for _, kind := range []string{"public", "fork", "bot", "draft", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			f := h.trial(t, false, ballots{})
			switch kind {
			case "public":
				f.api.repo.Private = false
			case "fork":
				f.api.pr.Head.Repo.ID++
			case "bot":
				f.api.pr.User.Type = "Bot"
			case "draft":
				f.api.pr.Draft = true
			case "unknown":
				f.api.pr.AuthorAssociation = ""
			}
			hook := &webhook.Handler{Secret: []byte(rand.Text()), Bot: "argus", Admit: func(webhook.Job) bool {
				t.Fatal("untrusted delivery reached queue admission")
				return false
			}}
			deliver(t, hook, f.api, "opened", http.StatusNoContent)
		})
	}
}
