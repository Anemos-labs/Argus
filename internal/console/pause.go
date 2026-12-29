package console

import (
	"crypto/rand"
	"net/http"
)

// A revision prevents a resume from an older operator window undoing a
// newer pause. It grants no authority on its own.
type modelPauseStatus struct {
	Paused    bool   `json:"paused"`
	Revision  string `json:"revision"`
	Persisted bool   `json:"persisted"`
}

// Called under Service.mu. Provider readiness remains independently
// inspectable while admissions are suspended.
func (s *Service) pauseStatus() modelPauseStatus {
	return modelPauseStatus{s.db.ModelPause != "", s.db.ModelPause, !s.pauseUnsaved}
}

// Evaluator.mu serializes this decision with the final StartMatrix check.
// A readiness refresh cannot lift a pause, even across a service restart.
func (e *Evaluator) setPaused(paused bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.paused = paused
	e.previews.clear()
	if paused {
		e.cancelLocked()
	}
}

func (s *Service) pauseModel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !body(w, r, &struct{}{}) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		reject(w, 409, "The service is shutting down.")
		return
	}
	// Prioritize stopping work, even if the catalog cannot be saved.
	s.db.ModelPause = rand.Text()
	s.pauseWatches()
	clear(s.approvals)
	clear(s.approvedJobs)
	s.eval.setPaused(true)
	for i := range s.db.Runs {
		run := &s.db.Runs[i]
		if run.Number > 0 && run.FinishedAt == nil {
			s.q.CancelID(run.ID)
			s.db.finish(run.ID, "canceled", "An administrator paused model work. Request a fresh review after resuming.")
		}
	}
	s.db.prune()
	s.pauseUnsaved = s.db.save(s.cfg.State) != nil
	if s.pauseUnsaved {
		reject(w, 503, "Paused in memory. Check catalog storage and save the pause again before restarting.")
		return
	}
	ok(w)
}

func (s *Service) resumeModel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Revision string `json:"revision"`
	}
	if !body(w, r, &req) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || req.Revision == "" || req.Revision != s.db.ModelPause || r.Context().Err() != nil {
		reject(w, 409, "Refresh the current pause before resuming.")
		return
	}
	next := s.db.clone()
	next.ModelPause = ""
	if !s.commit(next) {
		reject(w, 503, "Unable to save the change. Model work remains paused.")
		return
	}
	s.eval.setPaused(false)
	ok(w)
}
