package stats

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/dal"
)

// LimitUp tells how an A share's last session before a buy ended against its
// up limit. Buying the open after a session that closed at or touched the
// limit chases the move (追涨).
type LimitUp string

const (
	// LimitUpUnknown: not an A share, no bar on the market's last session
	// before the buy (a suspension or a missing quote), missing prices, or a
	// new listing's sessions that trade without a price limit.
	LimitUpUnknown LimitUp = ""
	// LimitUpNone stayed below the limit all session.
	LimitUpNone LimitUp = "NONE"
	// LimitUpClosed closed at the limit.
	LimitUpClosed LimitUp = "CLOSED"
	// LimitUpTouched reached the limit but closed below it (炸板).
	LimitUpTouched LimitUp = "TOUCHED"
)

// Chase reports a session that closed at or touched the up limit.
func (l LimitUp) Chase() bool {
	return l == LimitUpClosed || l == LimitUpTouched
}

// limitUpLeadDays is how far before the first buy a limit-up check reads
// bars: comfortably more sessions than a new listing trades without a limit,
// even across the longest market holiday.
const limitUpLeadDays = 30

// aSharePriceLimit is an A share's daily price limit in percent and how many
// sessions after listing trade without one. ChiNext (30xxxx.SZ) and STAR
// (68xxxx.SH) shares move up to 20%, Beijing shares 30% and the rest 10%,
// risk-warned (ST) main-board shares included. New listings trade without a
// limit for five sessions in Shanghai and Shenzhen and for one in Beijing.
// ok is false for codes that cannot be A shares; funds share the code ranges,
// so the security master's asset type settles the rest.
func aSharePriceLimit(code string) (percent int64, freeSessions int, ok bool) {
	number, exchange, found := strings.Cut(strings.ToUpper(strings.TrimSpace(code)), ".")
	if !found || len(number) != 6 || strings.Trim(number, "0123456789") != "" {
		return 0, 0, false
	}
	switch exchange {
	case "SZ":
		if strings.HasPrefix(number, "30") {
			return 20, 5, true
		}
		return 10, 5, true
	case "SH":
		if strings.HasPrefix(number, "68") {
			return 20, 5, true
		}
		return 10, 5, true
	case "BJ":
		return 30, 1, true
	}
	return 0, 0, false
}

// limitUpCents is the up-limit price in cents: the reference close times
// 1 + percent/100, rounded half up to the cent as the exchanges price it.
// Integer arithmetic keeps 1.35 × 1.1 = 1.485 from rounding down to 1.48.
func limitUpCents(preClose float64, percent int64) int64 {
	// Quotes keep four decimals; ten-thousandths of a yuan times
	// (100 + percent) are millionths, ten thousand of which make a cent.
	return (int64(math.Round(preClose*10000))*(100+percent) + 5000) / 10000
}

func priceCents(price float64) int64 {
	return int64(math.Round(price * 100))
}

// limitUp judges the code's last bar before the entry against its up limit.
// bars are the code's bars dated before the entry, oldest first and not
// empty. The bar must fall on the market's last session before the entry: a
// stock without a bar that day did not trade then or lacks the quote.
func (t *signalTape) limitUp(code string, bars []dal.DailyChange, entry time.Time) LimitUp {
	percent, freeSessions, ok := aSharePriceLimit(code)
	listing, listed := t.listings[code]
	if !ok || !listed || listing.assetType != "STOCK" {
		return LimitUpUnknown
	}
	session := sort.Search(len(t.sessions), func(i int) bool { return !t.sessions[i].Before(entry) })
	bar := bars[len(bars)-1]
	if session == 0 || !bar.TradeDate.Equal(t.sessions[session-1]) {
		return LimitUpUnknown
	}
	// A listing before the loaded sessions is long past its free sessions.
	if listing.listDate != nil && !listing.listDate.Before(t.sessions[0]) {
		first := sort.Search(len(t.sessions), func(i int) bool { return !t.sessions[i].Before(*listing.listDate) })
		if session-first <= freeSessions {
			return LimitUpUnknown
		}
	}
	if bar.PreClosePrice <= 0 || bar.HighPrice <= 0 || bar.ClosePrice <= 0 {
		return LimitUpUnknown
	}
	limit := limitUpCents(bar.PreClosePrice, percent)
	switch {
	case priceCents(bar.ClosePrice) >= limit:
		return LimitUpClosed
	case priceCents(bar.HighPrice) >= limit:
		return LimitUpTouched
	}
	return LimitUpNone
}

// requireMarketSessions fails when no default benchmark gives the market
// sessions a limit-up check needs.
func (s *Service) requireMarketSessions() error {
	axisCode, _, err := s.benchmarkChoice(Filter{})
	if err != nil {
		return err
	}
	if axisCode == "" {
		return fmt.Errorf("evaluation.recommendation_performance.benchmark_ts_code is required to know the market sessions")
	}
	return nil
}

// LimitUps judges, for a signal sent at sentAt (Asia/Shanghai) and bought at
// the first opening auction after it, how each code's last session before
// that open ended against the up limit. Codes that are not A shares come
// back LimitUpUnknown.
func (s *Service) LimitUps(ctx context.Context, codes []string, sentAt time.Time) (map[string]LimitUp, error) {
	if err := s.requireMarketSessions(); err != nil {
		return nil, err
	}
	unique := uniqueUpper(codes)
	entry := signalEntryDay(sentAt)
	tape, err := s.loadSignalTape(ctx, unique, entry.AddDate(0, 0, -limitUpLeadDays), entry.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}
	result := make(map[string]LimitUp, len(unique))
	for _, code := range unique {
		result[code] = tape.before(code, entry).LimitUp
	}
	return result, nil
}

// LoadLimitUps readies limit-up checks of signals sent on the days first..last
// whose symbols were recommended over a look-back of lookbackDays ending on
// their day: it reads those symbols' bars, listings and the market sessions.
// Replays that leave out chased signals call it before asking.
func (h *SignalHistory) LoadLimitUps(ctx context.Context, first time.Time, last time.Time, lookbackDays int) error {
	if lookbackDays < 1 {
		return fmt.Errorf("limit-up checks need a positive look-back")
	}
	if err := h.service.requireMarketSessions(); err != nil {
		return err
	}
	first, last = dateOnlyUTC(first), dateOnlyUTC(last)
	from := first.AddDate(0, 0, -(lookbackDays - 1))
	var codes []string
	for _, event := range h.events {
		if date := dateOnlyUTC(event.RecommendDate); !date.Before(from) && !date.After(last) {
			codes = append(codes, event.TSCode)
		}
	}
	codes = uniqueUpper(codes)
	tape, err := h.service.loadSignalTape(ctx, codes, first.AddDate(0, 0, -limitUpLeadDays), last)
	if err != nil {
		return err
	}
	h.limitUps = tape
	h.limitUpCodes = make(map[string]struct{}, len(codes))
	for _, code := range codes {
		h.limitUpCodes[code] = struct{}{}
	}
	return nil
}

// LimitUpAt judges a signal of the code sent at sentAt from what
// LoadLimitUps read; a code it did not read is an error, not a guess.
func (h *SignalHistory) LimitUpAt(code string, sentAt time.Time) (LimitUp, error) {
	code = strings.ToUpper(code)
	if _, ok := h.limitUpCodes[code]; !ok {
		return LimitUpUnknown, fmt.Errorf("limit-up data of %s was not loaded for this replay", code)
	}
	return h.limitUps.before(code, signalEntryDay(sentAt)).LimitUp, nil
}

// LimitUps answers the replayed digests' limit-up checks from what
// LoadLimitUps read.
func (p *PointInTimeStats) LimitUps(_ context.Context, codes []string, sentAt time.Time) (map[string]LimitUp, error) {
	result := make(map[string]LimitUp, len(codes))
	for _, code := range codes {
		state, err := p.history.LimitUpAt(code, sentAt)
		if err != nil {
			return nil, err
		}
		result[strings.ToUpper(code)] = state
	}
	return result, nil
}

func uniqueUpper(codes []string) []string {
	seen := make(map[string]struct{}, len(codes))
	result := make([]string, 0, len(codes))
	for _, code := range codes {
		code = strings.ToUpper(strings.TrimSpace(code))
		if _, ok := seen[code]; ok || code == "" {
			continue
		}
		seen[code] = struct{}{}
		result = append(result, code)
	}
	sort.Strings(result)
	return result
}
