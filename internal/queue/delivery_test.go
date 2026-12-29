package queue_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/anemos-labs/argus/internal/queue"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Exercise the path from signed HTTP requests through admission to actual
// worker cancellation. A failed admission must remain eligible for redelivery.
func TestBackpressureAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan int, 4)
		stopped := make(chan error, 4)
		q := queue.NewWithLimits(1, func(ctx context.Context, j webhook.Job) {
			started <- j.Number
			<-ctx.Done()
			stopped <- context.Cause(ctx)
		}, queue.Limits{Waiting: 1, PerInstallation: 1})
		defer q.Close()
		h := &webhook.Handler{Secret: []byte("fixture"), Admit: q.TryAdd, Cancel: func(j webhook.Job) { q.CancelJob(j) }}
		deliver := func(number int, action string) int {
			const repo = `{"id":2,"full_name":"o/r","private":true,"fork":false}`
			body := fmt.Sprintf(`{"action":%q,"installation":{"id":1},"repository":%s,"pull_request":{
				"number":%d,"author_association":"MEMBER","user":{"id":3,"login":"member","type":"User"},
				"head":{"sha":%q,"repo":%s},"base":{"repo":%s}}}`, action, repo, number, strings.Repeat("a", 40), repo, repo)
			req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
			m := hmac.New(sha256.New, h.Secret)
			_, _ = m.Write([]byte(body))
			req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(m.Sum(nil)))
			req.Header.Set("X-GitHub-Event", "pull_request")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			return w.Code
		}
		if deliver(1, "opened") != 202 || <-started != 1 {
			t.Fatal("first review did not start")
		}
		if deliver(2, "opened") != 202 || deliver(3, "opened") != 503 {
			t.Fatal("queue did not apply backpressure")
		}
		if deliver(2, "converted_to_draft") != 202 || q.Len() != 0 {
			t.Fatal("draft PR still in queue")
		}
		if deliver(3, "opened") != 202 || deliver(3, "opened") != 204 {
			t.Fatal("redelivery never accepted, or accepted twice")
		}
		if deliver(1, "closed") != 202 || <-stopped != queue.ErrCanceled || <-started != 3 {
			t.Fatal("close did not cancel and release worker")
		}
		if deliver(3, "closed") != 202 || <-stopped != queue.ErrCanceled {
			t.Fatal("final cancellation not observed")
		}
		synctest.Wait()
		if waiting, running := q.Snapshot(); len(waiting)+len(running)+len(started)+len(stopped) != 0 {
			t.Fatal("unexpected queue activity")
		}
	})
}
