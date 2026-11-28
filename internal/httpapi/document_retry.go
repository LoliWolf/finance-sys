package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"finance-sys/internal/dal"
	"finance-sys/internal/service"
	"github.com/go-chi/chi/v5"
)

func (s *Server) handleRetryDocumentAnalysis(w http.ResponseWriter, r *http.Request) {
	if s.documentRetry == nil {
		writeError(w, http.StatusNotImplemented, errors.New("document retry service not enabled"))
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
	result, err := s.documentRetry.RetryFailedDocument(r.Context(), id, requested)
	switch {
	case errors.Is(err, dal.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, service.ErrDocumentRetryNotAllowed), errors.Is(err, service.ErrDocumentAnalysisBusy), errors.Is(err, service.ErrDocumentRetryDateConflict):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, service.ErrDocumentRetryDateRequired):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "code": "RETRY_DATE_REQUIRED"})
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		writeJSON(w, http.StatusOK, result)
	}
}

// decodeRerunTradeDate reads the optional {"trade_date":"YYYY-MM-DD"} body of
// a document rerun; nil means the service uses the recorded date.
func decodeRerunTradeDate(w http.ResponseWriter, r *http.Request) (*time.Time, error) {
	var body struct {
		TradeDate string `json:"trade_date"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("expected one JSON object")
	}
	date, present, err := parseOptionalTradeDate(body.TradeDate)
	if err != nil || !present {
		return nil, err
	}
	return &date, nil
}
