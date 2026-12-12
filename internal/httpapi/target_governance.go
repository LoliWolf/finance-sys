package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"finance-sys/internal/service"
)

// targetGovernanceService backs the target governance page (service.TargetGovernanceService).
type targetGovernanceService interface {
	Overview(context.Context, int) (*service.TargetGovernanceOverview, error)
	SearchSecurities(context.Context, string) ([]service.TargetCandidate, error)
	Decide(context.Context, service.TargetDecisionRequest) (*service.TargetDecisionResponse, error)
}

// handleTargetGovernance lists untrackable target names of the last ?days=
// (1-90, default 14) with suggestions and decisions.
func (s *Server) handleTargetGovernance(w http.ResponseWriter, r *http.Request) {
	if s.targetGovernance == nil {
		writeError(w, http.StatusNotImplemented, errors.New("target governance is not available"))
		return
	}
	days := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("days must be an integer"))
			return
		}
		days = value
	}
	response, err := s.targetGovernance.Overview(r.Context(), days)
	writeTargetGovernanceResponse(w, response, err)
}

func (s *Server) handleTargetGovernanceSearch(w http.ResponseWriter, r *http.Request) {
	if s.targetGovernance == nil {
		writeError(w, http.StatusNotImplemented, errors.New("target governance is not available"))
		return
	}
	response, err := s.targetGovernance.SearchSecurities(r.Context(), r.URL.Query().Get("q"))
	writeTargetGovernanceResponse(w, map[string]any{"items": response}, err)
}

// handleTargetGovernanceDecisions applies decisions and queues the supplement.
// No auth, as the operator decided; the page confirms before sending.
func (s *Server) handleTargetGovernanceDecisions(w http.ResponseWriter, r *http.Request) {
	if s.targetGovernance == nil {
		writeError(w, http.StatusNotImplemented, errors.New("target governance is not available"))
		return
	}
	var request service.TargetDecisionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid decision request: %w", err))
		return
	}
	response, err := s.targetGovernance.Decide(r.Context(), request)
	writeTargetGovernanceResponse(w, response, err)
}

func writeTargetGovernanceResponse(w http.ResponseWriter, payload any, err error) {
	if errors.Is(err, service.ErrInvalidTargetDecision) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}
