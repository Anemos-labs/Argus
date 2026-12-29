package console

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/anemos-labs/argus/internal/bench"
)

const evaluationApprovalTTL = 5 * time.Minute
const maxEvaluationPreviews = 32

var errPreviewChanged = errors.New("the evaluation preview is no longer current")
var errPlanStorage = errors.New("the saved plan could not be verified")

type evaluationRequest struct {
	Configs           string `json:"configs"`
	Split             string `json:"split"`
	Corpus            string `json:"corpus"`
	Restricted        bool   `json:"restricted"`
	Limit             *int   `json:"limit"`
	MaxNewTrials      *int   `json:"maxNewTrials"`
	PreviewID         string `json:"previewId"`
	ConfirmTransition bool   `json:"confirmTransition"`
}

type evaluationPlan struct {
	PlanID          string `json:"planId"`
	PreviewID       string `json:"previewId"`
	Launchable      bool   `json:"launchable"`
	Mode            string `json:"mode"`
	Runtime         string `json:"runtime"`
	Planned         int    `json:"planned"`
	Completed       int    `json:"completed"`
	Retryable       int    `json:"retryable"`
	Exhausted       int    `json:"exhausted"`
	Unattempted     int    `json:"unattempted"`
	Eligible        int    `json:"eligible"`
	Selected        int    `json:"selected"`
	SelectedRetries int    `json:"selectedRetries"`
	TrialSeconds    int    `json:"trialSeconds"`
	WallSeconds     int    `json:"wallSeconds"`
}

// A ticket binds the exact accepted options and both local artifacts to a
// single launch. No trial names, labels, filenames or usage are returned.
type evaluationApproval struct {
	options bench.Options
	state   evaluationSelection
	expires time.Time
}

type evaluationSelection struct {
	plan                evaluationPlan
	checkpoint, summary string
}

// Accessed under Evaluator.mu. Invalidate pending previews on every
// admission and readiness change, even if no trial has yet been saved.
type evaluationPreviews struct {
	open       map[string]evaluationApproval
	generation uint64
	reading    bool
}

func (p *evaluationPreviews) clear() {
	p.generation++
	clear(p.open)
}

func (p *evaluationPreviews) remember(a evaluationApproval) string {
	if p.open == nil {
		p.open = make(map[string]evaluationApproval)
	}
	now := time.Now()
	var oldest string
	for id, old := range p.open {
		if !now.Before(old.expires) {
			delete(p.open, id)
		} else if oldest == "" || old.expires.Before(p.open[oldest].expires) {
			oldest = id
		}
	}
	if len(p.open) >= maxEvaluationPreviews {
		delete(p.open, oldest)
	}
	var key [32]byte
	rand.Read(key[:])
	id := hex.EncodeToString(key[:])
	a.expires = now.Add(evaluationApprovalTTL)
	p.open[id] = a
	return id
}

func (e *Evaluator) batchRequest(w http.ResponseWriter, r *http.Request) {
	var input evaluationRequest
	if !body(w, r, &input) {
		return
	}
	if input.Limit == nil {
		reject(w, 400, "Choose a number of cases.")
		return
	}
	launch := r.PathValue("action") == "run"
	if !launch && (input.PreviewID != "" || input.ConfirmTransition) {
		reject(w, 400, "Send the selection alone for a new preview.")
		return
	}
	plan, err := e.reviewBatch(r.Context(), input, launch)
	switch {
	case errors.Is(err, ErrEvaluationOptions):
		reject(w, 400, err.Error())
	case errors.Is(err, errPreviewChanged):
		reject(w, 409, "The preview changed or expired. Check the selection and preview it again.")
	case errors.Is(err, errPlanStorage):
		reject(w, 503, "Check the packaged cases and saved evaluation storage before trying again.")
	case err != nil:
		reject(w, 409, "Evaluation planning is unavailable or another batch is in progress.")
	case launch:
		ok(w)
	default:
		response(w, 200, plan)
	}
}

// Reading packaged fixtures and counters cannot start a process. Keep it
// outside the service and evaluator locks to leave cancellation responsive.
func (e *Evaluator) reviewBatch(ctx context.Context, req evaluationRequest, launch bool) (evaluationPlan, error) {
	var empty evaluationPlan
	if req.Limit == nil {
		return empty, ErrEvaluationOptions
	}
	batch := 1
	if req.MaxNewTrials != nil {
		batch = *req.MaxNewTrials
	}
	e.mu.Lock()
	o, err := e.selectionLocked(req.Configs, req.Split, *req.Limit, req.Corpus, req.Restricted, batch)
	if err != nil {
		e.mu.Unlock()
		return empty, err
	}
	if e.active != nil || e.previews.reading {
		e.mu.Unlock()
		return empty, ErrEvaluationRunning
	}
	if ctx.Err() != nil {
		e.mu.Unlock()
		return empty, ctx.Err()
	}
	var approval evaluationApproval
	if launch {
		var found bool
		approval, found = e.previews.open[req.PreviewID]
		delete(e.previews.open, req.PreviewID)
		replace := approval.state.plan.Mode == "replace" || approval.state.plan.Mode == "repeat"
		if !found || !e.available || e.paused || e.changing || !time.Now().Before(approval.expires) ||
			approval.options != o || replace != req.ConfirmTransition {
			e.mu.Unlock()
			return empty, errPreviewChanged
		}
	}
	generation := e.previews.generation
	e.previews.reading = true
	e.mu.Unlock()
	state, err := e.readSelection(o)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.previews.reading = false
	if generation != e.previews.generation || e.closed || ctx.Err() != nil {
		return empty, errPreviewChanged
	}
	if err != nil {
		return empty, errPlanStorage
	}
	if launch {
		if approval.state != state || !time.Now().Before(approval.expires) {
			return empty, errPreviewChanged
		}
		return empty, e.launchLocked(o, req.Corpus, &approval)
	}
	plan := state.plan
	if e.available && !e.paused && !e.changing {
		plan.PreviewID = e.previews.remember(evaluationApproval{options: o, state: state})
		plan.Launchable = true
	}
	return plan, nil
}

// The durable checkpoint wins over a possibly older progress summary.
// A summary without counters must be archived before starting a new plan.
func (e *Evaluator) readSelection(o bench.Options) (evaluationSelection, error) {
	var state evaluationSelection
	if err := evaluationDirectory(e.dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return state, err
	}
	o.RetryFailed = true
	p, err := bench.PreviewDispatch(o)
	if err != nil {
		return state, err
	}
	state.checkpoint = p.CheckpointID
	summary, err := bench.ReadSummary(filepath.Join(o.Out, "summary.json"))
	switch {
	case err == nil:
		if p.CheckpointID != "" && p.CheckpointPlanID != summary.PlanID {
			return state, errPlanStorage
		}
		data, encodeErr := historyJSON(summary)
		if encodeErr != nil {
			return state, encodeErr
		}
		state.summary = historyID(data)
	case !errors.Is(err, os.ErrNotExist):
		return state, err
	case p.CheckpointID == "":
		if _, err := os.Lstat(filepath.Join(o.Out, "report.md")); !errors.Is(err, os.ErrNotExist) {
			return state, errPlanStorage
		}
	}
	mode := "new"
	switch {
	case p.CheckpointPlanID == p.PlanID:
		mode = "resume"
		if p.Eligible == 0 {
			mode = "repeat"
			p.Selected = min(o.MaxNewTrials, p.Planned)
		}
	case state.checkpoint != "" || state.summary != "":
		mode = "replace"
	}
	runtime := "docker"
	if o.Restricted {
		runtime = bench.EvidenceOnlyRuntime
	} else if o.FileOnly {
		runtime = bench.FileOnlyRuntime
	}
	state.plan = evaluationPlan{
		PlanID: p.PlanID, Mode: mode, Runtime: runtime,
		Planned: p.Planned, Completed: p.Completed, Retryable: p.Retryable,
		Exhausted: p.Exhausted, Unattempted: p.Unattempted, Eligible: p.Eligible,
		Selected: p.Selected, SelectedRetries: p.SelectedRetries,
		TrialSeconds: int(o.Timeout / time.Second), WallSeconds: int(o.WallTimeout / time.Second),
	}
	return state, nil
}

// Recheck under the service's rotation lock. bench.Run repeats the digest
// comparison under its output lock before any provider or runtime preflight.
func (e *Evaluator) confirmCheckpoint(o *bench.Options, approval *evaluationApproval) error {
	state, err := e.readSelection(*o)
	if err != nil || approval.state != state || !time.Now().Before(approval.expires) {
		return errPreviewChanged
	}
	o.ExpectedPlanID = state.plan.PlanID
	if state.plan.Mode == "resume" {
		o.ExpectedCheckpointID = state.checkpoint
	}
	return nil
}
