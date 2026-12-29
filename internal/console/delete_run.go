package console

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/anemos-labs/argus/internal/webhook"
)

type deleteRunRequest struct {
	confirm string
}

// Require one exact field. Struct decoding also accepts case aliases and
// repeated keys, which would make the confirmation ambiguous.
func (v *deleteRunRequest) UnmarshalJSON(raw []byte) error {
	invalid := errors.New("invalid run deletion confirmation")
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return invalid
	}
	key, err := d.Token()
	var id string
	if err != nil || key != "confirm" || d.Decode(&id) != nil || id == "" || len(id) > 128 || d.More() {
		return invalid
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return invalid
	}
	v.confirm = id
	return nil
}

// Service.mu excludes new admissions and report claims. A canceled worker
// can still be settling usage, or using a prior run's supply evidence.
func (s *Service) runInUse(run *Run) bool {
	if run.FinishedAt == nil || s.activity[run.ID] != nil || s.postingReports[run.ID] > 0 {
		return true
	}
	switch run.Status {
	case "completed", "partial", "failed", "skipped", "canceled":
	default:
		return true
	}
	waiting, running := s.q.Snapshot()
	uses := func(j webhook.Job) bool {
		return j.ID == run.ID || j.Approval != nil && j.Approval.SupplyRun == run.ID
	}
	return slices.ContainsFunc(waiting, uses) || slices.ContainsFunc(running, uses)
}

// Delete only the local history row and its feedback. As with history
// rotation, completed attestations keep their recorded evidence ID. Project
// maps, memory, quotas, watch receipts and GitHub discussions are independent.
func (s *Service) deleteRun(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req deleteRunRequest
	if !body(w, r, &req) {
		return
	}
	id := r.PathValue("run")
	if req.confirm != id {
		reject(w, 400, "Confirm the exact run ID.")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	project := s.db.project(r.PathValue("id"))
	index := slices.IndexFunc(s.db.Runs, func(run Run) bool { return run.ID == id })
	if project == nil || index < 0 || s.db.Runs[index].ProjectID != project.ID || !strings.EqualFold(s.db.Runs[index].Repo, project.Repo) {
		reject(w, 404, "Run not found for this project.")
		return
	}
	run := &s.db.Runs[index]
	if s.closing || s.runInUse(run) {
		reject(w, 409, "Wait for work using this run to finish before deleting it.")
		return
	}
	if r.Context().Err() != nil {
		reject(w, 408, "Request ended before deletion started.")
		return
	}
	next := s.db.clone()
	next.Runs = slices.Delete(next.Runs, index, index+1)
	if !s.commit(next) {
		reject(w, 500, "Could not delete the run.")
		return
	}
	// Revoke dependent previews only after the removal is durable.
	for key, a := range s.reportPermits {
		if a.runID == id {
			delete(s.reportPermits, key)
		}
	}
	for key, a := range s.approvals {
		if a.approval.SupplyRun == id {
			delete(s.approvals, key)
		}
	}
	for key, a := range s.approvedJobs {
		if a.approval.SupplyRun == id {
			delete(s.approvedJobs, key)
		}
	}
	ok(w)
}
