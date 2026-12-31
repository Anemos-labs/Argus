package console

import (
	"errors"
	"net/http"
	"slices"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/review"
)

// scanMap is read-only. The browser can request the displayed revision of
// one project. It cannot supply file names, exclusions, a location or a ref.
func (s *Service) scanMap(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Base           string `json:"base"`
		PolicyRevision string `json:"policyRevision"`
	}
	if !body(w, r, &input) {
		return
	}
	if input.Base == "" || input.PolicyRevision == "" {
		reject(w, 400, "Select a saved code map and current project settings.")
		return
	}
	p, ok := s.getProject(w, r)
	if !ok {
		return
	}
	const refresh = "The saved code map or project settings changed. Refresh the page and rebuild the map if needed."
	if p.Map == nil || p.Map.Base != input.Base || p.Map.Head != "" || input.PolicyRevision != p.PolicyRevision || !review.ValidFixturePaths(p.FixturePaths) {
		reject(w, 409, refresh)
		return
	}
	if !s.scanMu.TryLock() {
		reject(w, 429, "Another repository scan is running. Try again shortly.")
		return
	}
	defer s.scanMu.Unlock()
	result, err := codemap.Scan(r.Context(), codemap.Request{
		CacheDir: s.cfg.Review.CacheDir, Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo, Base: input.Base,
		SavedScan: review.SavedScanFilter(p.Branch, p.Private, p.FixturePaths),
	}, nil)
	if r.Context().Err() != nil {
		return
	}
	s.mu.Lock()
	current := s.db.project(p.ID)
	valid := current != nil && current.scope() == p.scope() && current.Private == p.Private && current.Branch == p.Branch &&
		current.PolicyRevision == input.PolicyRevision && slices.Equal(current.FixturePaths, p.FixturePaths) &&
		current.Map != nil && current.Map.Base == input.Base && current.Map.Head == ""
	s.mu.Unlock()
	switch {
	case !valid:
		reject(w, 409, refresh)
	case errors.Is(err, codemap.ErrNoMap):
		reject(w, 409, "There is no matching index for this revision. Rebuild the code map and scan again.")
	case err != nil || result.Base != input.Base:
		reject(w, 500, "Argus could not read the saved index. Check the map storage and try again.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		response(w, http.StatusOK, result)
	}
}
