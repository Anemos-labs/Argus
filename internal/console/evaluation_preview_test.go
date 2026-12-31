package console

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
)

const previewBatchURL = "/api/evaluations/preview"
const launchBatchURL = "/api/evaluations/run"

func batchPayload(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeBatchPlan(t *testing.T, body []byte) evaluationPlan {
	t.Helper()
	var plan evaluationPlan
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&plan); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{plan.PlanID, plan.PreviewID} {
		if id == "" && !plan.Launchable && plan.PlanID != "" {
			continue
		}
		if _, err := hex.DecodeString(id); err != nil || len(id) != 64 || id != strings.ToLower(id) {
			t.Fatal("invalid plan or approval identifier")
		}
	}
	if plan.Launchable != (plan.PreviewID != "") {
		t.Fatal("preview availability and approval disagree")
	}
	return plan
}

func previewedRun(t *testing.T, h http.Handler, cookie *http.Cookie, request map[string]any) []byte {
	t.Helper()
	w := historyCheck(t, h, historyRequest("POST", previewBatchURL, batchPayload(t, request), cookie), 200)
	plan := decodeBatchPlan(t, w.Body.Bytes())
	if !plan.Launchable || plan.Mode != "new" {
		t.Fatal("expected a fresh approval")
	}
	req := maps.Clone(request)
	req["previewId"] = plan.PreviewID
	return batchPayload(t, req)
}

func (f *githubConsole) previewEvaluation(request map[string]any) map[string]any {
	f.t.Helper()
	plan := decodeBatchPlan(f.t, f.call(previewBatchURL, request, 200))
	if !plan.Launchable || plan.Mode != "new" {
		f.t.Fatal("expected a fresh approval")
	}
	req := maps.Clone(request)
	req["previewId"] = plan.PreviewID
	return req
}

func TestEvaluationPreviewOffline(t *testing.T) {
	e, called := packagedEvaluator(t)
	ready := e.snapshot().evaluationReadiness
	ready.available = false
	e.applyReadiness(ready)
	snapshot := e.snapshot()
	if ids := snapshot.planCorpora(); !slices.Equal(ids, []string{"fixtures", "challenge", "selfreview", "constraints", "continuity", "ledger"}) || len(snapshot.corpora()) != 0 {
		t.Fatal("planning and provider state are not independent")
	}
	h, cookie := historyHandler(t, e)
	input := map[string]any{"configs": "A,B,E", "corpus": "ledger", "split": "holdout", "limit": 0, "restricted": true, "maxNewTrials": 5}
	data := batchPayload(t, input)
	historyCheck(t, h, historyRequest("POST", previewBatchURL, data, nil), 401)
	w := historyCheck(t, h, historyRequest("POST", previewBatchURL, data, cookie), 200)
	plan := decodeBatchPlan(t, w.Body.Bytes())
	want := evaluationPlan{Mode: "new", PlanID: plan.PlanID, Planned: 48, Eligible: 48, Unattempted: 48,
		Selected: 5, TrialSeconds: 1200, WallSeconds: 7200, Runtime: bench.EvidenceOnlyRuntime}
	if plan != want {
		t.Fatalf("plan metadata mismatch, mode %s with %d selected", plan.Mode, plan.Selected)
	}
	historyCheck(t, h, historyRequest("POST", launchBatchURL, data, cookie), 409)
	for key, value := range map[string]any{"extra": "ignored", "previewId": "irrelevant", "confirmTransition": true, "limit": 15, "corpus": "other", "maxNewTrials": 0} {
		alt := maps.Clone(input)
		alt[key] = value
		historyCheck(t, h, historyRequest("POST", previewBatchURL, batchPayload(t, alt), cookie), 400)
	}
	if _, err := os.Stat(e.dir); !errors.Is(err, os.ErrNotExist) || len(called) != 0 || len(e.previews.open) != 0 {
		t.Fatal("an offline preview wrote data, dispatched a job or issued approval")
	}
	ready.available = true
	e.applyReadiness(ready)
	e.setPaused(true)
	w = historyCheck(t, h, historyRequest("POST", previewBatchURL, data, cookie), 200)
	if decodeBatchPlan(t, w.Body.Bytes()) != want {
		t.Fatal("pause should preserve planning without launch permission")
	}
	e.setPaused(false)
	historyCheck(t, h, historyRequest("POST", launchBatchURL, data, cookie), 409)
	if len(called) != 0 {
		t.Fatal("resuming accepted an offline selection")
	}
}

func TestEvaluationPreviewScopeAndRevocation(t *testing.T) {
	e := evaluationFixture(t)
	h, cookie := historyHandler(t, e)
	input := map[string]any{"configs": "A,B", "split": "dev", "limit": 2}
	issue := func() map[string]any {
		t.Helper()
		var req map[string]any
		if err := json.Unmarshal(previewedRun(t, h, cookie, input), &req); err != nil {
			t.Fatal(err)
		}
		return req
	}
	denied := func(req map[string]any) {
		t.Helper()
		historyCheck(t, h, historyRequest("POST", launchBatchURL, batchPayload(t, req), cookie), 409)
	}
	denied(input)
	for key, value := range map[string]any{"configs": "A", "split": "holdout", "limit": 0, "maxNewTrials": 6, "confirmTransition": true} {
		orig := issue()
		altered := maps.Clone(orig)
		altered[key] = value
		denied(altered)
		denied(orig)
	}
	expired := issue()
	old := expired["previewId"].(string)
	entry := e.previews.open[old]
	entry.expires = time.Now()
	e.previews.open[old] = entry
	denied(expired)
	ready := e.snapshot().evaluationReadiness
	refresh := issue()
	e.applyReadiness(ready)
	denied(refresh)
	paused := issue()
	e.setPaused(true)
	e.setPaused(false)
	denied(paused)
	current := issue()
	path := filepath.Join(e.defaults.Corpus, "short", "head", "word.go")
	if err := os.WriteFile(path, []byte("package word\nconst Label = \"two\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	denied(current)
	if _, err := os.Stat(e.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("denied launch touched storage")
	}
}

func TestEvaluationPreviewSingleUse(t *testing.T) {
	e := evaluationFixture(t)
	called := make(chan bench.Options, 1)
	e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
		called <- o
		return bench.Summary{}, errors.New("synthetic stop")
	}
	h, cookie := historyHandler(t, e)
	input := map[string]any{"configs": "A,B", "split": "dev", "limit": 2}
	data := previewedRun(t, h, cookie, input)
	other := previewedRun(t, h, cookie, input)
	req := historyRequest("POST", launchBatchURL, data, cookie)
	historyCheck(t, h, req, 200)
	opts := selectedOptions(t, e, called)
	if opts.ExpectedPlanID != historyPreview(t, e.defaultsWithSelection("A,B", 2)).PlanID ||
		opts.ExpectedCheckpointID != "" || opts.MaxNewTrials != 1 {
		t.Fatal("missing locked launch condition")
	}
	for _, raw := range [][]byte{data, other} {
		historyCheck(t, h, historyRequest("POST", launchBatchURL, raw, cookie), 409)
	}
	if len(called) != 0 {
		t.Fatal("stale ticket started a second batch")
	}
	oldest := previewedRun(t, h, cookie, input)
	for range maxEvaluationPreviews {
		previewedRun(t, h, cookie, input)
	}
	if len(e.previews.open) != maxEvaluationPreviews {
		t.Fatal("unbounded approvals")
	}
	historyCheck(t, h, historyRequest("POST", launchBatchURL, oldest, cookie), 409)
}

func (e *Evaluator) defaultsWithSelection(arms string, limit int) bench.Options {
	o := e.defaults
	o.Configs, o.Limit = arms, limit
	return o
}

// The private-format fixture is an interrupted attempt on both members
// of writeEvaluationPair under survey. It contains no successful scores.
func writeInterrupted(t *testing.T, e *Evaluator, count int) []byte {
	t.Helper()
	source, err := os.ReadFile("testdata/interrupted-evaluation.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Plan   json.RawMessage              `json:"plan"`
		Trials map[string][]json.RawMessage `json:"trials"`
	}
	if err := json.Unmarshal(source, &saved); err != nil {
		t.Fatal(err)
	}
	for k, v := range saved.Trials {
		saved.Trials[k] = slices.Repeat(v, count)
	}
	body := batchPayload(t, saved)
	if err := os.MkdirAll(e.defaults.Out, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.defaults.Out, "results.json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestEvaluationPreviewCheckpointTransitions(t *testing.T) {
	for _, scenario := range []struct {
		mode, configs string
		attempts      int
	}{{"resume", "A", 1}, {"repeat", "A", 3}, {"replace", "D", 1}} {
		t.Run(scenario.mode, func(t *testing.T) {
			e := evaluationFixture(t)
			called := make(chan bench.Options, 1)
			e.run = func(ctx context.Context, o bench.Options) (bench.Summary, error) {
				called <- o
				return bench.Summary{}, errors.New("synthetic stop")
			}
			h, cookie := historyHandler(t, e)
			input := map[string]any{"configs": scenario.configs, "split": "dev", "limit": 2}
			preview := func() evaluationPlan {
				t.Helper()
				response := historyCheck(t, h, historyRequest("POST", previewBatchURL, batchPayload(t, input), cookie), 200)
				return decodeBatchPlan(t, response.Body.Bytes())
			}
			launch := func(p evaluationPlan, transition bool, code int) {
				t.Helper()
				data := maps.Clone(input)
				data["previewId"] = p.PreviewID
				data["confirmTransition"] = transition
				historyCheck(t, h, historyRequest("POST", launchBatchURL, batchPayload(t, data), cookie), code)
			}
			stale := preview()
			original := writeInterrupted(t, e, scenario.attempts)
			launch(stale, false, 409)
			p := preview()
			if p.Mode != scenario.mode || !p.Launchable || p.Planned != 2 || p.Selected != 1 {
				t.Fatalf("wrong transition %s, selected %d", p.Mode, p.Selected)
			}
			switch p.Mode {
			case "resume":
				if p.SelectedRetries != 1 || p.Retryable != 2 || p.Eligible != 2 || p.Unattempted != 0 {
					t.Fatal("last two failed trials must remain retryable")
				}
			case "repeat":
				if p.Exhausted != 2 || p.Eligible+p.SelectedRetries+p.Retryable+p.Unattempted != 0 {
					t.Fatal("exhausted attempts cannot resume")
				}
			case "replace":
				if p.Unattempted != 2 || p.Eligible != 2 || p.Exhausted+p.SelectedRetries+p.Retryable != 0 {
					t.Fatal("new plan inherited failed attempts")
				}
			}
			if _, err := os.Stat(filepath.Join(e.defaults.Out, "summary.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("preview wrote a dashboard")
			}
			transition := scenario.mode != "resume"
			launch(p, !transition, 409)
			if current, err := os.ReadFile(filepath.Join(e.defaults.Out, "results.json")); err != nil || !bytes.Equal(current, original) {
				t.Fatal("confirmation mismatch changed the pending checkpoint")
			}
			launch(preview(), transition, 200)
			opts := selectedOptions(t, e, called)
			if opts.ExpectedPlanID != p.PlanID || (opts.ExpectedCheckpointID != "") == transition || opts.RetryFailed == transition {
				t.Fatal("rotation or resume disagrees with the approved selection")
			}
			path := filepath.Join(e.defaults.Out, "results.json")
			if transition {
				path = filepath.Join(e.dir, "console-previous-results.json")
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, original) {
				t.Fatal("previous attempts were lost")
			}
		})
	}
}
