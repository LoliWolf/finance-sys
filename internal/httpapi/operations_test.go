package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

type fakeOperations struct {
	days      []int
	rerunErr  error
	rerunsFor []int64
	hkSyncs   []service.HKDailySyncRequest
	hkErr     error
}

func (f *fakeOperations) Overview(_ context.Context, days int) (*service.OperationsOverview, error) {
	f.days = append(f.days, days)
	return &service.OperationsOverview{Days: days}, nil
}

func (f *fakeOperations) Rerun(_ context.Context, id int64) (*db_model.ScheduledTaskRun, error) {
	f.rerunsFor = append(f.rerunsFor, id)
	if f.rerunErr != nil {
		return nil, f.rerunErr
	}
	return &db_model.ScheduledTaskRun{ID: 99, TaskType: 12, TaskKey: "manual-x", Status: "QUEUED"}, nil
}

func (f *fakeOperations) EnqueueHKDailySync(_ context.Context, request service.HKDailySyncRequest) (*db_model.ScheduledTaskRun, error) {
	f.hkSyncs = append(f.hkSyncs, request)
	if f.hkErr != nil {
		return nil, f.hkErr
	}
	return &db_model.ScheduledTaskRun{ID: 7, TaskType: 17, TaskKey: "manual-hk", Status: "QUEUED"}, nil
}

func TestEnqueueHKDailySyncAcceptsEmptyBodyAndMapsConflicts(t *testing.T) {
	fake := &fakeOperations{}
	recorder := httptest.NewRecorder()
	(&Server{operations: fake}).handleEnqueueHKDailySync(recorder, httptest.NewRequest(http.MethodPost, "/admin/market/hk-daily/sync", http.NoBody))
	require.Equal(t, http.StatusAccepted, recorder.Code, recorder.Body.String())
	recorder = httptest.NewRecorder()
	(&Server{operations: fake}).handleEnqueueHKDailySync(recorder, httptest.NewRequest(http.MethodPost, "/admin/market/hk-daily/sync", strings.NewReader(`{"end_date":"2026-12-11"}`)))
	require.Equal(t, http.StatusAccepted, recorder.Code, recorder.Body.String())
	require.Equal(t, []service.HKDailySyncRequest{{}, {EndDate: "2026-12-11"}}, fake.hkSyncs)

	recorder = httptest.NewRecorder()
	(&Server{operations: &fakeOperations{hkErr: fmt.Errorf("%w: HK_DAILY_SYNC", service.ErrTaskAlreadyActive)}}).handleEnqueueHKDailySync(recorder, httptest.NewRequest(http.MethodPost, "/admin/market/hk-daily/sync", http.NoBody))
	require.Equal(t, http.StatusConflict, recorder.Code)
}

func rerunRequest(id string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/admin/operations/runs/"+id+"/rerun", http.NoBody)
	routeContext := chi.NewRouteContext()
	routeContext.URLParams.Add("id", id)
	return request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, routeContext))
}

func TestOperationsOverviewValidatesDays(t *testing.T) {
	fake := &fakeOperations{}
	s := &Server{operations: fake}
	recorder := httptest.NewRecorder()
	s.handleOperationsOverview(recorder, httptest.NewRequest(http.MethodGet, "/admin/operations/overview", http.NoBody))
	require.Equal(t, http.StatusOK, recorder.Code)
	recorder = httptest.NewRecorder()
	s.handleOperationsOverview(recorder, httptest.NewRequest(http.MethodGet, "/admin/operations/overview?days=14", http.NoBody))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, []int{0, 14}, fake.days, "no days means the service default")

	recorder = httptest.NewRecorder()
	s.handleOperationsOverview(recorder, httptest.NewRequest(http.MethodGet, "/admin/operations/overview?days=-1", http.NoBody))
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestRerunScheduledTaskMapsServiceErrors(t *testing.T) {
	for _, test := range []struct {
		err    error
		status int
	}{
		{nil, http.StatusAccepted},
		{dal.ErrNotFound, http.StatusNotFound},
		{fmt.Errorf("%w: ths", service.ErrTaskAlreadyActive), http.StatusConflict},
		{fmt.Errorf("%w: trading", service.ErrTaskNotRerunnable), http.StatusBadRequest},
	} {
		fake := &fakeOperations{rerunErr: test.err}
		recorder := httptest.NewRecorder()
		(&Server{operations: fake}).handleRerunScheduledTask(recorder, rerunRequest("42"))
		require.Equal(t, test.status, recorder.Code, "%v: %s", test.err, recorder.Body.String())
		require.Equal(t, []int64{42}, fake.rerunsFor)
	}

	recorder := httptest.NewRecorder()
	(&Server{operations: &fakeOperations{}}).handleRerunScheduledTask(recorder, rerunRequest("abc"))
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}
