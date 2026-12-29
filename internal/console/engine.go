package console

import (
	"context"
	"net/http"
	"path/filepath"
	"time"

	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/review"
)

// The only executable checks are the two packaged harness probes. Tests
// supply synthetic probes per service, without changing process globals.
type engineChecks struct {
	preflight func(context.Context, string) (harness.Capabilities, error)
	isolation func(context.Context) error
}

type engineReadiness struct {
	runtimeOK, astra, heimdallm bool
	binary, status              string
}

type engineRefresh struct {
	cancel context.CancelFunc
	done   chan struct{}
}

const (
	interruptedRefresh = "Local worker checks were interrupted. Recheck the provider setup."
	missingExecutable  = "Sleipnir was unavailable at startup. Install " + harness.Version + " and restart the service."
)

// Only startup may resolve a configured command name. A refresh uses the
// original absolute executable or fails closed with restart instructions.
// All status strings are local constants. Never surface provider or OS errors.
func (c engineChecks) inspect(ctx context.Context, cfg review.Config, startup bool) engineReadiness {
	if ctx.Err() != nil {
		return engineReadiness{status: interruptedRefresh}
	}
	if !startup && !filepath.IsAbs(cfg.Sleipnir) {
		return engineReadiness{status: missingExecutable}
	}
	if cfg.FileOnly {
		if cfg.Sleipnir != harness.FileOnlyBinary || cfg.Image != "" || c.isolation == nil || c.isolation(ctx) != nil {
			return engineReadiness{status: "File-only isolation checks failed. Verify the packaged worker before retrying."}
		}
	}
	if c.preflight == nil || ctx.Err() != nil {
		return engineReadiness{status: interruptedRefresh}
	}
	cap, err := c.preflight(ctx, cfg.Sleipnir)
	if err != nil || cap.Version != harness.Version || !filepath.IsAbs(cap.Binary) ||
		filepath.IsAbs(cfg.Sleipnir) && cap.Binary != cfg.Sleipnir {
		if !filepath.IsAbs(cfg.Sleipnir) {
			return engineReadiness{status: missingExecutable}
		}
		return engineReadiness{status: "Sleipnir preflight failed. Verify the installed " + harness.Version + " executable and restart if its path changed."}
	}
	// CheckAuth allows the worker's lock directory and transient rotation
	// files. The credential itself stays unopened. The optional Heimdallm
	// check verifies the private file descriptor without reading the key.
	ready := engineReadiness{
		runtimeOK: true, binary: cap.Binary,
		astra:     cfg.ChatGPTFile != "" && harness.CheckAuth(cfg.ChatGPTFile) == nil,
		heimdallm: cfg.HeimdallmKey != "" && harness.CheckHeimdallmKey(cfg.HeimdallmKey) == nil,
	}
	if ctx.Err() != nil {
		return engineReadiness{status: interruptedRefresh}
	}
	ready.status = "Sleipnir " + harness.Version + " verified. "
	if cfg.FileOnly {
		ready.status = "File-only isolation verified. "
	}
	if ready.astra {
		ready.status += "Astra login files meet local requirements. Provider access is checked during reviews."
	} else {
		ready.status += "Configure the dedicated Sleipnir login to enable Astra."
	}
	return ready
}

func (s *Service) refreshEngine(w http.ResponseWriter, r *http.Request) {
	if !body(w, r, &struct{}{}) {
		return
	}
	s.mu.Lock()
	if !s.cfg.Live || s.closing {
		s.mu.Unlock()
		reject(w, 409, "Provider checks require a live deployment.")
		return
	}
	if s.refresh != nil || s.providers.pending != nil {
		s.mu.Unlock()
		reject(w, 409, "A provider operation is already running.")
		return
	}
	if r.Context().Err() != nil {
		s.mu.Unlock()
		reject(w, 408, "Request ended before provider checks started.")
		return
	}
	// A closed browser tab is not evidence of a provider failure. Once
	// admitted, finish the bounded check unless the service shuts down.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 35*time.Second)
	defer cancel()
	probe := &engineRefresh{cancel: cancel, done: make(chan struct{})}
	s.refresh = probe
	checks, cfg := s.checks, s.cfg.Review
	s.mu.Unlock()

	// Keep state reads and cancellation responsive throughout the local
	// probes. Only publish a complete snapshot for both providers.
	ready := checks.inspect(ctx, cfg, false)
	eval := s.eval.checkReadiness(ready.astra)
	s.mu.Lock()
	if ctx.Err() != nil || s.closing {
		ready = engineReadiness{status: interruptedRefresh}
		eval = evaluationReadiness{}
	}
	if !s.closing {
		s.engine, s.heimdallm, s.engineStatus = ready.astra, ready.heimdallm, ready.status
		s.eval.applyReadiness(eval)
		s.revokeUnavailable()
	}
	s.refresh = nil
	close(probe.done)
	s.mu.Unlock()
	if !ready.runtimeOK {
		reject(w, 503, ready.status)
		return
	}
	ok(w)
}

// Provider choice is project-scoped. An empty model list selects Astra.
func (s *Service) providerReady(models []string) bool {
	if s.db.ModelPause != "" || s.providers.pending != nil {
		return false
	}
	if len(models) == 0 {
		return s.engine
	}
	return s.heimdallm
}

// Run under Service.mu. Invalidate reservations as well as queued approvals
// so even immediate recovery cannot resurrect a prior authorization.
func (s *Service) revokeUnavailable() {
	for key, a := range s.approvals {
		if !s.providerReady(a.project.Models) {
			delete(s.approvals, key)
		}
	}
	for key, a := range s.approvedJobs {
		if !s.providerReady(a.project.Models) {
			delete(s.approvedJobs, key)
		}
	}
	changed := false
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.Number == 0 || r.FinishedAt != nil {
			continue
		}
		// Running workers use their original roster. Queued automatic jobs
		// would pick up the current project policy at dispatch.
		models := r.Models
		if r.StartedAt == nil && r.Reason != "manual" {
			if p := s.db.project(r.ProjectID); p != nil {
				models = p.Models
			}
		}
		if !s.providerReady(models) {
			s.q.CancelID(r.ID)
			s.db.finish(r.ID, "canceled", "Local provider checks failed. Verify the provider setup before retrying.")
			changed = true
		}
	}
	if changed {
		s.persist()
	}
}
