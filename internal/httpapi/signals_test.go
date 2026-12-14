package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"finance-sys/internal/service"
	"finance-sys/internal/stats"

	"github.com/stretchr/testify/require"
)

type fakeSignalService struct {
	backtest   service.SignalBacktestRequest
	features   service.SignalFeatureRequest
	candidates service.SignalCandidateRequest
	sentiment  service.SentimentRequest
	crowding   service.SentimentCrowdingRequest
	err        error
}

func (f *fakeSignalService) Sentiment(_ context.Context, request service.SentimentRequest) (*stats.SentimentReport, error) {
	f.sentiment = request
	if f.err != nil {
		return nil, f.err
	}
	return &stats.SentimentReport{}, nil
}

func (f *fakeSignalService) SentimentCrowding(_ context.Context, request service.SentimentCrowdingRequest) (*stats.SentimentCrowdingReport, error) {
	f.crowding = request
	if f.err != nil {
		return nil, f.err
	}
	return &stats.SentimentCrowdingReport{}, nil
}

func (f *fakeSignalService) Today(context.Context) (*service.SignalToday, error) {
	return &service.SignalToday{}, nil
}

func (f *fakeSignalService) Backtest(_ context.Context, request service.SignalBacktestRequest) (*service.SignalBacktestResponse, error) {
	f.backtest = request
	return &service.SignalBacktestResponse{SignalOutcomeReport: &stats.SignalOutcomeReport{}}, nil
}

func (f *fakeSignalService) Features(_ context.Context, request service.SignalFeatureRequest) (*stats.SignalFeatureReport, error) {
	f.features = request
	return &stats.SignalFeatureReport{}, nil
}

func (f *fakeSignalService) Candidates(_ context.Context, request service.SignalCandidateRequest) (*service.SignalCandidateReport, error) {
	f.candidates = request
	return &service.SignalCandidateReport{Candidates: []service.SignalCandidate{}}, nil
}

func TestSignalBacktestReadsTheCandidateRule(t *testing.T) {
	fake := &fakeSignalService{}
	s := &Server{signals: fake}
	recorder := httptest.NewRecorder()
	s.handleSignalBacktest(recorder, httptest.NewRequest(http.MethodGet, "/signals/backtest?hold_days=5&rule_max_pre_return_5d=0.2&rule_max_volume_ratio=0.8&rule_max_bloggers=4&rule_first_mention=true&rule_sources=THS,%20xueqiu,&rule_participation=buy,%20HOLD,", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	rule := fake.backtest.Rule
	require.InDelta(t, 0.2, *rule.MaxPreReturn5D, 1e-12)
	require.InDelta(t, 0.8, *rule.MaxVolumeRatio, 1e-12)
	require.Equal(t, 4, rule.MaxBloggers)
	require.True(t, rule.FirstMentionOnly)
	require.Equal(t, []string{"ths", "xueqiu"}, rule.Sources)
	require.Equal(t, []string{"BUY", "HOLD"}, rule.Participation)
	require.Equal(t, 5, fake.backtest.HoldDays)

	for _, query := range []string{"rule_first_mention=maybe", "rule_max_volume_ratio=lots", "rule_max_bloggers=x"} {
		recorder = httptest.NewRecorder()
		s.handleSignalBacktest(recorder, httptest.NewRequest(http.MethodGet, "/signals/backtest?"+query, nil))
		require.Equal(t, http.StatusBadRequest, recorder.Code, query)
	}
}

func TestSignalFeaturesReadsItsFilter(t *testing.T) {
	fake := &fakeSignalService{}
	s := &Server{signals: fake}
	recorder := httptest.NewRecorder()
	s.handleSignalFeatures(recorder, httptest.NewRequest(http.MethodGet, "/signals/features?date_from=2026-11-01&date_to=2026-12-10&window_days=3&asset_type=ETF", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "2026-11-01", fake.features.DateFrom.Format("2006-01-02"))
	require.Equal(t, "2026-12-10", fake.features.DateTo.Format("2006-01-02"))
	require.Equal(t, 3, fake.features.WindowDays)
	require.Equal(t, "ETF", fake.features.AssetType)

	recorder = httptest.NewRecorder()
	s.handleSignalFeatures(recorder, httptest.NewRequest(http.MethodGet, "/signals/features?date_from=12-01", nil))
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestSignalCandidatesPassTheBenchmark(t *testing.T) {
	fake := &fakeSignalService{}
	s := &Server{signals: fake}
	recorder := httptest.NewRecorder()
	s.handleSignalCandidates(recorder, httptest.NewRequest(http.MethodGet, "/signals/candidates?benchmark=510500.sh", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "510500.SH", fake.candidates.Benchmark)
	require.JSONEq(t, `{"date":"","window_days":0,"min_signal_days":0,"first_mention_days":0,"candidates":[]}`, recorder.Body.String())
}

func TestSentimentReadsItsDayAndSpans(t *testing.T) {
	fake := &fakeSignalService{}
	s := &Server{signals: fake}
	recorder := httptest.NewRecorder()
	s.handleSentiment(recorder, httptest.NewRequest(http.MethodGet, "/sentiment?date=2026-12-11&lookback_days=5&baseline_days=21", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "2026-12-11", fake.sentiment.Date.Format("2006-01-02"))
	require.Equal(t, 5, fake.sentiment.LookbackDays)
	require.Equal(t, 21, fake.sentiment.BaselineDays)

	recorder = httptest.NewRecorder()
	s.handleSentiment(recorder, httptest.NewRequest(http.MethodGet, "/sentiment", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Nil(t, fake.sentiment.Date, "an omitted day is left to the service")

	for _, query := range []string{"date=12-11", "lookback_days=x"} {
		recorder = httptest.NewRecorder()
		s.handleSentiment(recorder, httptest.NewRequest(http.MethodGet, "/sentiment?"+query, nil))
		require.Equal(t, http.StatusBadRequest, recorder.Code, query)
	}
	fake.err = service.ErrInvalidSignalRequest
	recorder = httptest.NewRecorder()
	s.handleSentiment(recorder, httptest.NewRequest(http.MethodGet, "/sentiment?lookback_days=99", nil))
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestSentimentCrowdingReadsItsFilter(t *testing.T) {
	fake := &fakeSignalService{}
	s := &Server{signals: fake}
	recorder := httptest.NewRecorder()
	s.handleSentimentCrowding(recorder, httptest.NewRequest(http.MethodGet, "/sentiment/crowding?date_from=2026-11-01&date_to=2026-12-10&window_days=3&lookback_days=2", nil))
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "2026-11-01", fake.crowding.DateFrom.Format("2006-01-02"))
	require.Equal(t, "2026-12-10", fake.crowding.DateTo.Format("2006-01-02"))
	require.Equal(t, 3, fake.crowding.WindowDays)
	require.Equal(t, 2, fake.crowding.LookbackDays)
	require.Zero(t, fake.crowding.BaselineDays)

	recorder = httptest.NewRecorder()
	s.handleSentimentCrowding(recorder, httptest.NewRequest(http.MethodGet, "/sentiment/crowding?window_days=five", nil))
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}
