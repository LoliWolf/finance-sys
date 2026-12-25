package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"finance-sys/internal/service"
	"finance-sys/internal/stats"
)

// signalService backs the signal page (service.SignalService).
type signalService interface {
	Today(context.Context) (*service.SignalToday, error)
	Backtest(context.Context, service.SignalBacktestRequest) (*service.SignalBacktestResponse, error)
	Features(context.Context, service.SignalFeatureRequest) (*stats.SignalFeatureReport, error)
	Candidates(context.Context, service.SignalCandidateRequest) (*service.SignalCandidateReport, error)
	Sentiment(context.Context, service.SentimentRequest) (*stats.SentimentReport, error)
	SentimentCrowding(context.Context, service.SentimentCrowdingRequest) (*stats.SentimentCrowdingReport, error)
}

// handleSignalsToday shows today's digests: pushed, or previewed until they go out.
func (s *Server) handleSignalsToday(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	response, err := s.signals.Today(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleSignalBacktest takes date_from/date_to (signal days), hold_days,
// benchmark, the replay overrides top_n, ranking_lookback_days and
// min_bloggers (omitted values keep the configured rules), include_limit_up
// (true/1 keeps chased limit-ups in the replay and the pool), and a candidate
// rule: rule_max_pre_return_5d and rule_max_volume_ratio (ratios),
// rule_max_bloggers, rule_first_mention (true/1), rule_sources (comma
// separated source keys) and rule_participation (comma separated
// participation types).
func (s *Server) handleSignalBacktest(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	values := r.URL.Query()
	request := service.SignalBacktestRequest{Benchmark: strings.ToUpper(strings.TrimSpace(values.Get("benchmark")))}
	if err := parseSignalDates(r, &request.DateFrom, &request.DateTo); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	for name, target := range map[string]*int{"hold_days": &request.HoldDays, "top_n": &request.TopN, "ranking_lookback_days": &request.RankingLookbackDays, "min_bloggers": &request.MinBloggers, "rule_max_bloggers": &request.Rule.MaxBloggers} {
		value, err := queryInt(r, name, 0)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		*target = value
	}
	for name, target := range map[string]**float64{"rule_max_pre_return_5d": &request.Rule.MaxPreReturn5D, "rule_max_volume_ratio": &request.Rule.MaxVolumeRatio} {
		raw := strings.TrimSpace(values.Get(name))
		if raw == "" {
			continue
		}
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid %s %q", name, raw))
			return
		}
		*target = &value
	}
	for name, target := range map[string]*bool{"rule_first_mention": &request.Rule.FirstMentionOnly, "include_limit_up": &request.IncludeLimitUp} {
		value, err := signalQueryBool(values, name)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		*target = value
	}
	for _, source := range strings.Split(values.Get("rule_sources"), ",") {
		if source = strings.ToLower(strings.TrimSpace(source)); source != "" {
			request.Rule.Sources = append(request.Rule.Sources, source)
		}
	}
	for _, participation := range strings.Split(values.Get("rule_participation"), ",") {
		if participation = strings.ToUpper(strings.TrimSpace(participation)); participation != "" {
			request.Rule.Participation = append(request.Rule.Participation, participation)
		}
	}
	response, err := s.signals.Backtest(r.Context(), request)
	if errors.Is(err, service.ErrInvalidSignalRequest) || errors.Is(err, stats.ErrInvalidFilter) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleSignalFeatures takes date_from/date_to (recommend dates),
// window_days and asset_type; omitted values take the last 60 days, the
// 5-day window and A shares.
func (s *Server) handleSignalFeatures(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	request := service.SignalFeatureRequest{AssetType: strings.TrimSpace(r.URL.Query().Get("asset_type"))}
	if err := parseSignalDates(r, &request.DateFrom, &request.DateTo); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	window, err := queryInt(r, "window_days", 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	request.WindowDays = window
	response, err := s.signals.Features(r.Context(), request)
	if errors.Is(err, service.ErrInvalidSignalRequest) || errors.Is(err, stats.ErrInvalidFilter) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// handleSignalCandidates shows the pre-registered candidate rules' records
// since their freeze days; benchmark picks the excess return's benchmark.
func (s *Server) handleSignalCandidates(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	response, err := s.signals.Candidates(r.Context(), service.SignalCandidateRequest{Benchmark: strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("benchmark")))})
	if errors.Is(err, stats.ErrInvalidFilter) {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// parseSignalDates reads the optional date_from and date_to (YYYY-MM-DD).
func parseSignalDates(r *http.Request, from **time.Time, to **time.Time) error {
	for name, target := range map[string]**time.Time{"date_from": from, "date_to": to} {
		raw := strings.TrimSpace(r.URL.Query().Get(name))
		if raw == "" {
			continue
		}
		value, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			return fmt.Errorf("invalid %s %q, expected YYYY-MM-DD", name, raw)
		}
		*target = &value
	}
	return nil
}

// signalQueryBool reads an optional true/false (or 1/0) query flag.
func signalQueryBool(values url.Values, name string) (bool, error) {
	switch raw := strings.ToLower(strings.TrimSpace(values.Get(name))); raw {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, fmt.Errorf("invalid %s %q, expected true or false", name, raw)
	}
}
