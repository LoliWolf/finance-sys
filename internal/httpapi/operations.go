package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"

	"github.com/go-chi/chi/v5"
)

type operationsService interface {
	Overview(context.Context, int) (*service.OperationsOverview, error)
	Rerun(context.Context, int64) (*db_model.ScheduledTaskRun, error)
	EnqueueHKDailySync(context.Context, service.HKDailySyncRequest) (*db_model.ScheduledTaskRun, error)
}

// handleOperationsOverview serves the operations page; ?days= picks 1-31 days.
func (s *Server) handleOperationsOverview(w http.ResponseWriter, r *http.Request) {
	if s.operations == nil {
		writeError(w, http.StatusNotImplemented, errors.New("operations overview is not available"))
		return
	}
	days := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("days must be a positive integer"))
			return
		}
		days = value
	}
	overview, err := s.operations.Overview(r.Context(), days)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

// handleRerunScheduledTask queues a manual repeat of one scheduled run.
func (s *Server) handleRerunScheduledTask(w http.ResponseWriter, r *http.Request) {
	if s.operations == nil {
		writeError(w, http.StatusNotImplemented, errors.New("task reruns are not available"))
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("run id must be a positive integer"))
		return
	}
	run, err := s.operations.Rerun(r.Context(), id)
	switch {
	case errors.Is(err, dal.ErrNotFound):
		writeError(w, http.StatusNotFound, fmt.Errorf("scheduled task run %d not found", id))
		return
	case errors.Is(err, service.ErrTaskAlreadyActive):
		writeError(w, http.StatusConflict, err)
		return
	case errors.Is(err, service.ErrTaskNotRerunnable):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task_run_id": run.ID, "task_type": run.TaskType, "task_key": run.TaskKey, "status": run.Status})
}

// handleEnqueueHKDailySync queues a manual HK quote sync; the body may set
// end_date (YYYY-MM-DD, default yesterday).
func (s *Server) handleEnqueueHKDailySync(w http.ResponseWriter, r *http.Request) {
	if s.operations == nil {
		writeError(w, http.StatusNotImplemented, errors.New("HK daily sync is not available"))
		return
	}
	var request service.HKDailySyncRequest
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	run, err := s.operations.EnqueueHKDailySync(r.Context(), request)
	switch {
	case errors.Is(err, service.ErrTaskAlreadyActive):
		writeError(w, http.StatusConflict, err)
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task_run_id": run.ID, "task_type": run.TaskType, "task_key": run.TaskKey, "status": run.Status})
}
