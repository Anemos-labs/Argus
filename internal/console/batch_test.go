package console

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/bench"
)

func TestEvaluationBatchScopeAndCapacity(t *testing.T) {
	e := evaluationFixture(t)
	used := make(chan bench.Options, 1)
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		used <- o
		summary, err := bench.Preview(o)
		if err != nil {
			return summary, err
		}
		return summary, bench.ErrBatchLimit
	}
	handler, cookie := historyHandler(t, e)
	send := func(cap any, code int) {
		t.Helper()
		m := map[string]any{"configs": "A,B,C", "split": "dev", "limit": 2}
		if cap != nil {
			m["maxNewTrials"] = cap
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if code == 200 {
			raw = previewedRun(t, handler, cookie, m)
		}
		historyCheck(t, handler, historyRequest("POST", "/api/evaluations/run", raw, cookie), code)
	}
	for _, value := range []any{-1, 0, 129, 1.25, "1", true, []int{1}} {
		send(value, 400)
	}
	if len(used) != 0 {
		t.Fatal("invalid batch dispatched")
	}
	var id string
	for _, cap := range []int{1, 3, 128, 1} {
		if cap == 1 {
			send(nil, 200)
		} else {
			send(cap, 200)
		}
		o := selectedOptions(t, e, used)
		if o.MaxNewTrials != cap || o.Parallel != 1 || o.Limit != 2 {
			t.Fatal("batch contract changed")
		}
		summary, err := bench.Preview(o)
		if err != nil || summary.Planned != 6 || id != "" && summary.PlanID != id {
			t.Fatal("batch changed the planned experiment")
		}
		id = summary.PlanID
		ready, running, msg, _ := e.Status()
		if !ready || running || !strings.Contains(msg, "Batch stopped at your limit") || !strings.Contains(msg, "0 of 6") {
			t.Fatal("batch status hid the original denominator")
		}
	}
	if e.defaults.MaxNewTrials != 1 {
		t.Fatal("server lost the single-attempt default")
	}
}
