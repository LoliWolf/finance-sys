package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

type fakeNotificationRunner struct {
	previews []string
	enqueued []string
}

func (f *fakeNotificationRunner) PreviewNotification(_ context.Context, kind string) (*service.NotificationResult, error) {
	f.previews = append(f.previews, kind)
	return &service.NotificationResult{Kind: kind, DryRun: true, Title: "预览", Items: []service.NotificationItem{}}, nil
}

func (f *fakeNotificationRunner) EnqueueManualNotificationRun(_ context.Context, kind string) (*db_model.ScheduledTaskRun, error) {
	f.enqueued = append(f.enqueued, kind)
	return &db_model.ScheduledTaskRun{ID: 9, TaskKey: "manual-x", Status: "QUEUED"}, nil
}

func notificationRequest(kind string, body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/admin/notifications/"+kind+"/runs", strings.NewReader(body))
	route := chi.NewRouteContext()
	route.URLParams.Add("kind", kind)
	return request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, route))
}

func TestNotificationRunPreviewsInlineAndQueuesRealRuns(t *testing.T) {
	fake := &fakeNotificationRunner{}
	s := &Server{notifications: fake}

	recorder := httptest.NewRecorder()
	s.handleNotificationRun(recorder, notificationRequest("top-bloggers", `{"dry_run":true}`))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var preview service.NotificationResult
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &preview))
	require.True(t, preview.DryRun)

	recorder = httptest.NewRecorder()
	s.handleNotificationRun(recorder, notificationRequest("consensus", ``))
	require.Equal(t, http.StatusAccepted, recorder.Code, recorder.Body.String())

	require.Equal(t, []string{service.NotificationKindTopBlogger}, fake.previews)
	require.Equal(t, []string{service.NotificationKindConsensus}, fake.enqueued)
}

func TestNotificationRunRejectsUnknownKindAndFields(t *testing.T) {
	fake := &fakeNotificationRunner{}
	s := &Server{notifications: fake}

	recorder := httptest.NewRecorder()
	s.handleNotificationRun(recorder, notificationRequest("weekly", `{}`))
	require.Equal(t, http.StatusNotFound, recorder.Code)

	recorder = httptest.NewRecorder()
	s.handleNotificationRun(recorder, notificationRequest("consensus", `{"dryRun":true}`))
	require.Equal(t, http.StatusBadRequest, recorder.Code, "a misspelled field must not silently publish")
	require.Empty(t, fake.enqueued)
}
