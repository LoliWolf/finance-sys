package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"

	"github.com/go-chi/chi/v5"
)

// bloggerPoolService backs the blogger pool tab (service.BloggerPoolService).
type bloggerPoolService interface {
	Overview(context.Context) (*service.PoolOverview, error)
	Account(context.Context, int64) (*service.PoolAccountDetail, error)
	Sync(context.Context) (*service.PoolSyncResult, error)
	AddCandidates(context.Context, service.PoolCandidateRequest) (*service.PoolCandidateResult, error)
	Act(context.Context, service.PoolActionRequest) (*service.PoolActionResult, error)
	EnqueueRun(context.Context, string) (*db_model.ScheduledTaskRun, error)
}

func (s *Server) poolAvailable(w http.ResponseWriter) bool {
	if s.bloggerPool == nil {
		writeError(w, http.StatusNotImplemented, errors.New("blogger pool is not available"))
		return false
	}
	return true
}

// writePoolError maps the pool's errors: the caller's mistakes are 400, a
// disabled pool 409 and a run already queued 409.
func writePoolError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidPoolRequest):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, service.ErrPoolDisabled), errors.Is(err, service.ErrTaskAlreadyActive):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, dal.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

// handleBloggerPool serves the pool tab from the database.
func (s *Server) handleBloggerPool(w http.ResponseWriter, r *http.Request) {
	if !s.poolAvailable(w) {
		return
	}
	overview, err := s.bloggerPool.Overview(r.Context())
	if err != nil {
		writePoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleBloggerPoolAccount(w http.ResponseWriter, r *http.Request) {
	if !s.poolAvailable(w) {
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("account id must be a positive integer"))
		return
	}
	detail, err := s.bloggerPool.Account(r.Context(), id)
	if err != nil {
		writePoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleBloggerPoolSync mirrors the desks into the pool now.
func (s *Server) handleBloggerPoolSync(w http.ResponseWriter, r *http.Request) {
	if !s.poolAvailable(w) {
		return
	}
	result, err := s.bloggerPool.Sync(r.Context())
	if err != nil {
		writePoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleBloggerPoolCandidates queues accounts for admission. No auth, as the
// operator decided for the desks and this page.
func (s *Server) handleBloggerPoolCandidates(w http.ResponseWriter, r *http.Request) {
	if !s.poolAvailable(w) {
		return
	}
	var request service.PoolCandidateRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid candidate request: %w", err))
		return
	}
	result, err := s.bloggerPool.AddCandidates(r.Context(), request)
	if err != nil {
		writePoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleBloggerPoolActions applies an operator action to the selected
// accounts; the page confirms before sending.
func (s *Server) handleBloggerPoolActions(w http.ResponseWriter, r *http.Request) {
	if !s.poolAvailable(w) {
		return
	}
	var request service.PoolActionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid action request: %w", err))
		return
	}
	result, err := s.bloggerPool.Act(r.Context(), request)
	if err != nil {
		writePoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleBloggerPoolRun queues a pool task run (discovery, admission, trial,
// review) now.
func (s *Server) handleBloggerPoolRun(w http.ResponseWriter, r *http.Request) {
	if !s.poolAvailable(w) {
		return
	}
	run, err := s.bloggerPool.EnqueueRun(r.Context(), chi.URLParam(r, "kind"))
	if err != nil {
		writePoolError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task_run_id": run.ID, "task_type": run.TaskType, "task_key": run.TaskKey, "status": run.Status})
}
