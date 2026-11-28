package httpapi

import (
	"errors"
	"net/http"

	"finance-sys/internal/dal"
	"finance-sys/internal/service"
	"github.com/go-chi/chi/v5"
)

// handleSupplementDocumentAnalysis reruns a finished document's saved text and
// only adds recommendations for securities it does not cover yet.
func (s *Server) handleSupplementDocumentAnalysis(w http.ResponseWriter, r *http.Request) {
	if s.documentSupplement == nil {
		writeError(w, http.StatusNotImplemented, errors.New("document supplement service not enabled"))
		return
	}
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	requested, err := decodeRerunTradeDate(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := s.documentSupplement.SupplementParsedDocument(r.Context(), id, requested)
	switch {
	case errors.Is(err, dal.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, service.ErrDocumentSupplementNotAllowed), errors.Is(err, service.ErrDocumentSupplementNoParsedText),
		errors.Is(err, service.ErrDocumentAnalysisBusy), errors.Is(err, service.ErrDocumentRetryDateConflict):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, service.ErrDocumentRetryDateRequired):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "code": "RETRY_DATE_REQUIRED"})
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		writeJSON(w, http.StatusOK, result)
	}
}
