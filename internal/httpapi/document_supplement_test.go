package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"finance-sys/internal/dal"
	"finance-sys/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

type fakeDocumentSupplementer struct {
	err   error
	calls int
	date  *time.Time
}

func (f *fakeDocumentSupplementer) SupplementParsedDocument(_ context.Context, id int64, date *time.Time) (*service.DocumentSupplementResult, error) {
	f.calls++
	f.date = date
	return &service.DocumentSupplementResult{DocumentID: id, Status: "PLANNED", TradeDate: "2026-11-26", Added: []string{"BK0478.DC"}, Kept: []string{"300476.SZ"}, Ignored: []string{"600000.SH"}}, f.err
}

func supplementHTTPServer(fake *fakeDocumentSupplementer) http.Handler {
	s := &Server{documentSupplement: fake}
	router := chi.NewRouter()
	router.Post("/documents/{id}/supplement-analysis", s.handleSupplementDocumentAnalysis)
	return router
}

func TestSupplementAnalysisHTTPMapsRefusals(t *testing.T) {
	for _, item := range []struct {
		err    error
		status int
	}{
		{service.ErrDocumentSupplementNotAllowed, 409}, {service.ErrDocumentSupplementNoParsedText, 409}, {service.ErrDocumentAnalysisBusy, 409},
		{service.ErrDocumentRetryDateConflict, 409}, {service.ErrDocumentRetryDateRequired, 422}, {dal.ErrNotFound, 404},
	} {
		recorder := httptest.NewRecorder()
		supplementHTTPServer(&fakeDocumentSupplementer{err: item.err}).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/documents/7/supplement-analysis", strings.NewReader(`{}`)))
		require.Equal(t, item.status, recorder.Code, item.err.Error())
	}
}

func TestSupplementAnalysisHTTPRejectsMalformedInput(t *testing.T) {
	for _, body := range []string{`{"force":true}`, `{} {}`, `{"trade_date":"bad-date"}`} {
		fake := &fakeDocumentSupplementer{}
		recorder := httptest.NewRecorder()
		supplementHTTPServer(fake).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/documents/7/supplement-analysis", strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, recorder.Code, body)
		require.Zero(t, fake.calls)
	}
}

func TestSupplementAnalysisHTTPReturnsAddedAndKept(t *testing.T) {
	fake := &fakeDocumentSupplementer{}
	recorder := httptest.NewRecorder()
	supplementHTTPServer(fake).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/documents/7/supplement-analysis", strings.NewReader(`{"trade_date":"2026-11-26"}`)))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "2026-11-26", fake.date.Format(time.DateOnly))
	require.Contains(t, recorder.Body.String(), `"added":["BK0478.DC"]`)
	require.Contains(t, recorder.Body.String(), `"kept":["300476.SZ"]`)
	require.Contains(t, recorder.Body.String(), `"ignored":["600000.SH"]`)

	recorder = httptest.NewRecorder()
	supplementHTTPServer(fake).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/documents/7/supplement-analysis", http.NoBody))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Nil(t, fake.date, "an empty body uses the recorded date")
}
