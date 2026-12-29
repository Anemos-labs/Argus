package console

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"time"

	"github.com/anemos-labs/argus/internal/adminauth"
	"github.com/anemos-labs/argus/internal/keycheck"
	"github.com/anemos-labs/argus/internal/providerlogin"
	"github.com/anemos-labs/argus/internal/webhook"
)

type providerStorage interface {
	Present() (bool, bool)
	SaveHeimdallm(string) error
	InstallChatGPT(string) error
	Disconnect(string) error
}

type providerControls struct {
	store       providerStorage
	login       func(context.Context, int, providerlogin.Prompts) error
	verify      func(context.Context, string) error
	revision    string
	pending     *providerChange
	result      string
	resultOwner adminauth.Binding
	resultUntil time.Time
}

func newProviderControls(store providerStorage) providerControls {
	return providerControls{store: store, login: providerlogin.Login, verify: keycheck.Verify, revision: rand.Text()}
}

// Provider changes are serialized with admission. Only the initiating
// administrator may open, confirm or cancel a staged browser sign-in.
type providerChange struct {
	owner    adminauth.Binding
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	browser  *browserSignIn
	canceled bool
	saved    bool
	touched  bool
}

// Only explicit presentation fields cross the browser boundary. A revision
// confirms the operator saw this state. It grants no access by itself.
type providerSetupView struct {
	Managed   bool       `json:"managed"`
	ChatGPT   bool       `json:"chatgpt"`
	Heimdallm bool       `json:"heimdallm"`
	Revision  string     `json:"revision"`
	Busy      bool       `json:"busy"`
	Phase     string     `json:"phase"`
	FlowID    string     `json:"flowId,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// Called under Service.mu. A canceled PR can still be draining its worker
// and rotating a login after the catalog has recorded cancellation.
func (s *Service) providerInUse() bool {
	waiting, running := s.q.Snapshot()
	for _, list := range [][]webhook.Job{waiting, running} {
		for _, job := range list {
			if job.Number > 0 {
				return true
			}
		}
	}
	return false
}

func (s *Service) providerView(owner adminauth.Binding, evaluating bool) providerSetupView {
	p := &s.providers
	view := providerSetupView{Managed: p.store != nil, Revision: p.revision, Phase: "idle", ChatGPT: s.engine, Heimdallm: s.heimdallm}
	if !view.Managed {
		return view
	}
	view.ChatGPT, view.Heimdallm = p.store.Present()
	view.Busy = s.closing || s.refresh != nil || p.pending != nil || evaluating || s.providerInUse()
	if op := p.pending; op != nil {
		view.Phase = "busy"
		if b := op.browser; b != nil && op.owner == owner {
			view.Phase, view.FlowID, view.ExpiresAt = b.phase, b.id, &b.expires
		}
	} else if p.resultOwner == owner && time.Now().Before(p.resultUntil) {
		view.Phase = p.result
	}
	return view
}

func (e *Evaluator) lockProviders() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.active != nil || e.changing {
		return false
	}
	e.changing = true
	e.previews.clear()
	return true
}

func (e *Evaluator) unlockProviders() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.changing = false
	e.previews.clear()
}

func (s *Service) beginProvider(r *http.Request, revision string, port int) *providerChange {
	owner := adminauth.Current(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &s.providers
	if p.store == nil || !s.cfg.Live || !s.cfg.Review.FileOnly || s.closing || s.refresh != nil ||
		p.pending != nil || revision == "" || revision != p.revision || !owner.Active() ||
		r.Context().Err() != nil || s.providerInUse() || !s.eval.lockProviders() {
		return nil
	}
	ctx := r.Context()
	wait := 30 * time.Second
	if port > 0 {
		// OAuth spans several requests and may outlive the initial tab.
		ctx = context.Background()
		wait = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	op := &providerChange{owner: owner, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	if port > 0 {
		op.browser = newBrowserSignIn(ctx, port)
	}
	p.pending = op
	for _, project := range s.db.Projects {
		if project.Polling {
			s.watcher.forget(project.ID)
		}
	}
	p.revision = rand.Text()
	p.resultOwner = adminauth.Binding{}
	clear(s.approvals)
	clear(s.approvedJobs)
	go func() {
		select {
		case <-owner.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	return op
}

var errProviderChanged = errors.New("provider operation no longer active")

// All external I/O finishes before entering this section. Recheck the session
// and service under the same lock as the private local credential replacement.
func (s *Service) saveProvider(op *providerChange, write func(providerStorage) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op != s.providers.pending || s.closing || op.canceled || op.saved || op.ctx.Err() != nil || !op.owner.Active() {
		return errProviderChanged
	}
	op.touched = true
	if err := write(s.providers.store); err != nil {
		return err
	}
	op.saved = true
	return nil
}

func (s *Service) finishProvider(op *providerChange) {
	defer close(op.done)
	op.cancel()
	// No model list or inference call. Inspect only the same private file
	// requirements and pinned runtime that a manual recheck would inspect.
	var ready engineReadiness
	var evaluation evaluationReadiness
	if op.touched {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		ready = s.checks.inspect(ctx, s.cfg.Review, false)
		evaluation = s.eval.checkReadiness(ready.astra)
		cancel()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &s.providers
	if !s.closing && op.touched {
		if !op.saved {
			ready = engineReadiness{status: "Could not confirm a provider change. Check the saved connection and recheck the runtime."}
			evaluation = evaluationReadiness{}
		}
		s.engine, s.heimdallm, s.engineStatus = ready.astra, ready.heimdallm, ready.status
		s.eval.applyReadiness(evaluation)
	}
	if op.browser != nil {
		p.resultOwner = op.owner
		p.resultUntil = time.Now().Add(5 * time.Minute)
		switch {
		case op.saved:
			p.result = "complete"
		case op.canceled:
			p.result = "idle"
		default:
			p.result = "failed"
		}
	}
	p.pending = nil
	if op.touched && len(s.db.Watches) > 0 {
		s.pauseWatches()
		s.persist()
	}
	s.wakeWatch()
	p.revision = rand.Text()
	s.eval.unlockProviders()
}

func providerConflict(w http.ResponseWriter) {
	reject(w, 409, "Provider setup changed or is in use. Wait for active work to finish and refresh Settings.")
}

func (s *Service) saveHeimdallm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string `json:"revision"`
		Key      string `json:"key"`
	}
	if !body(w, r, &in) {
		return
	}
	if !keycheck.Valid(in.Key) {
		reject(w, 400, "Use a dedicated Heimdallm inference key.")
		return
	}
	op := s.beginProvider(r, in.Revision, 0)
	if op == nil {
		providerConflict(w)
		return
	}
	defer s.finishProvider(op)
	if err := s.providers.verify(op.ctx, in.Key); err != nil {
		if errors.Is(err, keycheck.ErrRejected) {
			reject(w, 422, "Heimdallm did not accept this inference key.")
		} else {
			reject(w, 503, "Could not confirm access to Heimdallm.")
		}
		return
	}
	if err := s.saveProvider(op, func(store providerStorage) error { return store.SaveHeimdallm(in.Key) }); err != nil {
		reject(w, 503, "Could not save this provider change.")
		return
	}
	ok(w)
}

func (s *Service) disconnectProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision string `json:"revision"`
	}
	if !body(w, r, &in) {
		return
	}
	provider := r.PathValue("provider")
	if provider != "chatgpt" && provider != "heimdallm" {
		reject(w, 404, "Unknown provider.")
		return
	}
	op := s.beginProvider(r, in.Revision, 0)
	if op == nil {
		providerConflict(w)
		return
	}
	defer s.finishProvider(op)
	if err := s.saveProvider(op, func(store providerStorage) error { return store.Disconnect(provider) }); err != nil {
		reject(w, 503, "Could not remove the local provider login.")
		return
	}
	ok(w)
}
