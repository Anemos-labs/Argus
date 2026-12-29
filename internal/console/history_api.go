package console

import (
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/anemos-labs/argus/internal/bench"
)

func (s *Service) evaluationHistory(w http.ResponseWriter, r *http.Request) {
	items, _, err := s.eval.history(r.Context(), "")
	if err != nil {
		reject(w, 503, "Evaluation history is unavailable.")
		return
	}
	snapshot(w, r, items)
}

func (s *Service) evaluationReport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if len(id) != 64 || id != strings.ToLower(id) {
		reject(w, 404, "Evaluation not found.")
		return
	}
	if _, err := hex.DecodeString(id); err != nil {
		reject(w, 404, "Evaluation not found.")
		return
	}
	_, report, err := s.eval.history(r.Context(), id)
	if err != nil {
		reject(w, 503, "Evaluation history is unavailable.")
		return
	}
	if report == nil {
		reject(w, 404, "Evaluation not found.")
		return
	}
	snapshot(w, r, report)
}

func (s *Service) importEvaluation(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 {
		reject(w, 415, "Send uncompressed application/json.")
		return
	}
	if r.ContentLength > historyMaxBytes {
		reject(w, 413, "A summary can be at most 4 MiB.")
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, historyMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			reject(w, 413, "A summary can be at most 4 MiB.")
		} else {
			reject(w, 400, "Could not read the summary.")
		}
		return
	}
	report, err := bench.DecodeSummary(b)
	if err != nil {
		reject(w, 400, "Choose a compatible Argus summary.json with consistent aggregate results.")
		return
	}
	id, err := s.eval.retain(r.Context(), report, "import")
	if err != nil {
		reject(w, 503, "Could not save evaluation history.")
		return
	}
	response(w, 200, map[string]string{"id": id})
}
