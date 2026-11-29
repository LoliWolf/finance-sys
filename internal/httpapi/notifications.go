package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"finance-sys/internal/service"

	"github.com/go-chi/chi/v5"
)

var notificationKinds = map[string]string{
	"consensus":    service.NotificationKindConsensus,
	"top-bloggers": service.NotificationKindTopBlogger,
}

type notificationRunRequest struct {
	DryRun bool `json:"dry_run"`
}

// handleNotificationRun previews a digest inline with {"dry_run": true};
// otherwise it queues a manual run for the notify lane. Poll the queued run
// via GET /admin/scheduled-task-runs/{id}.
func (s *Server) handleNotificationRun(w http.ResponseWriter, r *http.Request) {
	kind, ok := notificationKinds[chi.URLParam(r, "kind")]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown notification kind %q, expected consensus or top-bloggers", chi.URLParam(r, "kind")))
		return
	}
	if s.notifications == nil {
		writeError(w, http.StatusNotImplemented, errors.New("notifications are not available"))
		return
	}
	var request notificationRunRequest
	if r.Body != nil {
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if request.DryRun {
		result, err := s.notifications.PreviewNotification(r.Context(), kind)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	run, err := s.notifications.EnqueueManualNotificationRun(r.Context(), kind)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task_run_id": run.ID, "task_key": run.TaskKey, "status": run.Status})
}
