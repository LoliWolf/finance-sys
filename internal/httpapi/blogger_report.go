package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"finance-sys/internal/service"
)

// bloggerReportService backs the blogger report page (service.BloggerReportService).
type bloggerReportService interface {
	Report(context.Context) (*service.BloggerReport, error)
	Blacklist(context.Context, service.BloggerBlacklistRequest) (*service.BloggerBlacklistResponse, error)
}

// handleBloggerReport lists every desk blogger and OpenList author with what
// their articles produced and their desk subscription and blacklist state.
func (s *Server) handleBloggerReport(w http.ResponseWriter, r *http.Request) {
	if s.bloggerReports == nil {
		writeError(w, http.StatusNotImplemented, errors.New("blogger report is not available"))
		return
	}
	response, err := s.bloggerReports.Report(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleBloggerBlacklist blacklists the selected desk accounts. No auth, as
// the operator decided; the page confirms before sending.
func (s *Server) handleBloggerBlacklist(w http.ResponseWriter, r *http.Request) {
	if s.bloggerReports == nil {
		writeError(w, http.StatusNotImplemented, errors.New("blogger report is not available"))
		return
	}
	var request service.BloggerBlacklistRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid blacklist request: %w", err))
		return
	}
	response, err := s.bloggerReports.Blacklist(r.Context(), request)
	if errors.Is(err, service.ErrInvalidBlacklistRequest) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}
