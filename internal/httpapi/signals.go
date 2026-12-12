package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"finance-sys/internal/service"
	"finance-sys/internal/stats"
)

// signalService backs the signal page (service.SignalService).
type signalService interface {
	Today(context.Context) (*service.SignalToday, error)
	Backtest(context.Context, service.SignalBacktestRequest) (*service.SignalBacktestResponse, error)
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
// benchmark, and the replay overrides top_n, ranking_lookback_days and
// min_bloggers; omitted values keep the configured rules.
func (s *Server) handleSignalBacktest(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	values := r.URL.Query()
	request := service.SignalBacktestRequest{Benchmark: strings.ToUpper(strings.TrimSpace(values.Get("benchmark")))}
	for name, target := range map[string]**time.Time{"date_from": &request.DateFrom, "date_to": &request.DateTo} {
		raw := strings.TrimSpace(values.Get(name))
		if raw == "" {
			continue
		}
		value, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid %s %q, expected YYYY-MM-DD", name, raw))
			return
		}
		*target = &value
	}
	for name, target := range map[string]*int{"hold_days": &request.HoldDays, "top_n": &request.TopN, "ranking_lookback_days": &request.RankingLookbackDays, "min_bloggers": &request.MinBloggers} {
		value, err := queryInt(r, name, 0)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		*target = value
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
