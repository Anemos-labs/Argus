package console

import (
	"errors"
	"net/http"

	"github.com/anemos-labs/argus/internal/codemap"
)

// File paths travel in the authenticated body, outside URLs and request
// targets. A client can select a path and the displayed revision, never a
// checkout, installation, repository or on-disk cache.
func (s *Service) traceMap(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Base string `json:"base"`
		codemap.TraceQuery
	}
	if !body(w, r, &input) {
		return
	}
	if input.Base == "" || input.From == "" || input.Depth < 1 || input.Depth > 6 ||
		(input.Direction != "callers" && input.Direction != "dependencies") {
		reject(w, 400, "Select a baseline, starting file, direction and depth from 1 to 6.")
		return
	}
	p, exists := s.getProject(w, r)
	if !exists {
		return
	}
	const refresh = "This map is no longer current. Refresh the map and select a file again."
	if p.Map == nil || input.Base != p.Map.Base {
		reject(w, 409, refresh)
		return
	}
	req := codemap.Request{CacheDir: s.cfg.Review.CacheDir, Installation: p.Installation,
		RepositoryID: p.RepositoryID, Repo: p.Repo, Base: p.Map.Base}
	result, err := codemap.Trace(r.Context(), req, input.TraceQuery)
	s.mu.Lock()
	current := s.db.project(p.ID)
	valid := current != nil && current.scope() == p.scope() && current.Branch == p.Branch &&
		current.Map != nil && current.Map.Base == input.Base
	s.mu.Unlock()
	switch {
	case !valid:
		reject(w, 409, refresh)
	case errors.Is(err, codemap.ErrInvalidQuery):
		reject(w, 400, "Use exact repository-relative paths from the selected map.")
	case errors.Is(err, codemap.ErrPathNotMapped):
		reject(w, 404, "A selected file is missing from this map. Search the full index for its current path.")
	case err != nil || result.Base != input.Base:
		reject(w, 409, refresh)
	default:
		w.Header().Set("Cache-Control", "no-store")
		response(w, 200, result)
	}
}
