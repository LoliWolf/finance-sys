package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"finance-sys/internal/service"
	"finance-sys/internal/stats"
)

// handleSentiment takes date (YYYY-MM-DD, the last recommend date of the
// look-back), lookback_days and baseline_days; omitted values take
// yesterday, the consensus look-back and two weeks.
func (s *Server) handleSentiment(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	request := service.SentimentRequest{}
	if raw := strings.TrimSpace(r.URL.Query().Get("date")); raw != "" {
		value, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid date %q, expected YYYY-MM-DD", raw))
			return
		}
		request.Date = &value
	}
	if !readSentimentSpans(w, r, &request.LookbackDays, &request.BaselineDays) {
		return
	}
	response, err := s.signals.Sentiment(r.Context(), request)
	writeSentimentResponse(w, response, err)
}

// handleSentimentCrowding takes date_from/date_to (entry sessions),
// window_days, lookback_days and baseline_days; omitted values take the last
// 60 days, 5 sessions and the board's spans.
func (s *Server) handleSentimentCrowding(w http.ResponseWriter, r *http.Request) {
	if s.signals == nil {
		writeError(w, http.StatusNotImplemented, errors.New("signals are not available"))
		return
	}
	request := service.SentimentCrowdingRequest{}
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
	if !readSentimentSpans(w, r, &request.LookbackDays, &request.BaselineDays) {
		return
	}
	response, err := s.signals.SentimentCrowding(r.Context(), request)
	writeSentimentResponse(w, response, err)
}

func readSentimentSpans(w http.ResponseWriter, r *http.Request, lookback *int, baseline *int) bool {
	for name, target := range map[string]*int{"lookback_days": lookback, "baseline_days": baseline} {
		value, err := queryInt(r, name, 0)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return false
		}
		*target = value
	}
	return true
}

func writeSentimentResponse[T any](w http.ResponseWriter, response *T, err error) {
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
