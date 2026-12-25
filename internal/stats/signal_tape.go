package stats

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/dal"
)

// Sessions and spans a signal's price features look back over.
const (
	signalShortRunSessions = 5
	signalLongRunSessions  = 20
	// signalVolumeBaseSessions is the turnover baseline before the last
	// session; at least signalMinBaseSessions of them must have traded.
	signalVolumeBaseSessions = 20
	signalMinBaseSessions    = 10
	// signalStaleDays: a last bar further back than this before the entry
	// describes a suspension, not the run-up into the signal.
	signalStaleDays = 15
	// signalTapeLeadDays covers the longest look-back in calendar days,
	// holidays included.
	signalTapeLeadDays = 60
)

// signalPriceFeatures describe a code's sessions before the one it is bought
// in. Nil means the stored bars cannot tell.
type signalPriceFeatures struct {
	// PreReturn5 and PreReturn20 chain the last 5 and 20 sessions' closes
	// over their ex-rights reference closes.
	PreReturn5  *float64
	PreReturn20 *float64
	// PrevReturn is the last session's return alone.
	PrevReturn *float64
	// VolumeRatio is the last session's turnover over the mean of the 20
	// sessions before it: above 1 the stock traded hotter than usual.
	VolumeRatio *float64
	// AvgAmount is the mean turnover of the last 20 sessions, standing in for
	// size and liquidity: the database keeps no market value.
	AvgAmount *float64
	// LimitUp tells how the last session before the entry ended against the
	// up limit; chasing a limit-up buys the open after it.
	LimitUp LimitUp
}

// signalTape holds daily bars per code in trade-date order, with what the
// limit-up check reads besides: the market sessions over the same dates and
// the A shares' listings.
type signalTape struct {
	bars     map[string][]dal.DailyChange
	sessions []time.Time
	listings map[string]tapeListing
}

// tapeListing is what the security master says about one A-share code.
type tapeListing struct {
	assetType string
	listDate  *time.Time
}

// loadSignalTape reads the codes' bars dated from..to; HK codes come from the
// HK source, and have none while HK tracking is off. With A-share codes among
// them it also reads their listings and, as the market sessions, the default
// benchmark's quote dates (none when no benchmark is configured).
func (s *Service) loadSignalTape(ctx context.Context, codes []string, from time.Time, to time.Time) (*signalTape, error) {
	tape := &signalTape{bars: map[string][]dal.DailyChange{}, listings: map[string]tapeListing{}}
	if len(codes) == 0 || to.Before(from) {
		return tape, nil
	}
	hkSource, hkEnabled := configuredHKQuoteSource(s.runtime)
	bySource := map[string][]string{}
	var aShares []string
	for _, code := range codes {
		code = strings.ToUpper(code)
		source := configuredQuoteSource(s.runtime)
		if isHKTSCode(code) {
			if !hkEnabled {
				continue
			}
			source = hkSource
		}
		bySource[source] = append(bySource[source], code)
		if _, _, ok := aSharePriceLimit(code); ok {
			aShares = append(aShares, code)
		}
	}
	sources := make([]string, 0, len(bySource))
	for source := range bySource {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	for _, source := range sources {
		list := bySource[source]
		sort.Strings(list)
		rows, err := dal.StockDailyQuotes.QueryDailyChangesByTSCodesRange(ctx, s.db, list, source, from, to)
		if err != nil {
			return nil, fmt.Errorf("load signal bars from %s: %w", source, err)
		}
		for _, row := range rows {
			code := strings.ToUpper(row.TSCode)
			row.TradeDate = dateOnlyUTC(row.TradeDate)
			tape.bars[code] = append(tape.bars[code], row)
		}
	}
	if len(aShares) == 0 {
		return tape, nil
	}
	sort.Strings(aShares)
	securities, err := dal.SecurityMasters.QueryByTSCodes(ctx, s.db, aShares)
	if err != nil {
		return nil, fmt.Errorf("load signal listings: %w", err)
	}
	for _, security := range securities {
		listing := tapeListing{assetType: strings.ToUpper(security.AssetType)}
		if security.ListDate != nil {
			listed := dateOnlyUTC(*security.ListDate)
			listing.listDate = &listed
		}
		tape.listings[strings.ToUpper(security.TSCode)] = listing
	}
	axisCode, _, err := s.benchmarkChoice(Filter{})
	if err != nil {
		return nil, err
	}
	if axisCode == "" {
		return tape, nil
	}
	axis, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, s.db, axisCode, configuredQuoteSource(s.runtime), from, to)
	if err != nil {
		return nil, fmt.Errorf("load market sessions from %s: %w", axisCode, err)
	}
	for _, quote := range axis {
		tape.sessions = append(tape.sessions, dateOnlyUTC(quote.TradeDate))
	}
	return tape, nil
}

// before describes the code's bars dated before the entry day, which is
// what a buyer at that session's open could have seen.
func (t *signalTape) before(code string, entry time.Time) signalPriceFeatures {
	var result signalPriceFeatures
	code = strings.ToUpper(code)
	bars := t.bars[code]
	end := sort.Search(len(bars), func(i int) bool { return !bars[i].TradeDate.Before(entry) })
	if end == 0 || entry.Sub(bars[end-1].TradeDate) > signalStaleDays*24*time.Hour {
		return result
	}
	bars = bars[:end]
	result.PreReturn5, result.PreReturn20 = chainedReturn(bars, signalShortRunSessions), chainedReturn(bars, signalLongRunSessions)
	if value, ok := barReturn(bars, len(bars)-1); ok {
		result.PrevReturn = roundedPointer(value)
	}
	last := bars[len(bars)-1]
	if base, ok := meanAmount(bars[max(0, len(bars)-1-signalVolumeBaseSessions) : len(bars)-1]); ok && last.Amount > 0 {
		result.VolumeRatio = roundedPointer(last.Amount / base)
	}
	if recent, ok := meanAmount(bars[max(0, len(bars)-signalVolumeBaseSessions):]); ok {
		result.AvgAmount = roundedPointer(recent)
	}
	result.LimitUp = t.limitUp(code, bars, entry)
	return result
}

// barReturn is one bar's close over its ex-rights reference close, or over
// the previous close where the reference is unknown (sector indexes).
func barReturn(bars []dal.DailyChange, index int) (float64, bool) {
	bar := bars[index]
	reference := bar.PreClosePrice
	if reference <= 0 && index > 0 {
		reference = bars[index-1].ClosePrice
	}
	if bar.ClosePrice <= 0 || reference <= 0 {
		return 0, false
	}
	return bar.ClosePrice/reference - 1, true
}

// chainedReturn compounds the last sessions' returns; nil when fewer bars
// exist or one of them cannot be priced.
func chainedReturn(bars []dal.DailyChange, sessions int) *float64 {
	if len(bars) < sessions {
		return nil
	}
	growth := 1.0
	for index := len(bars) - sessions; index < len(bars); index++ {
		value, ok := barReturn(bars, index)
		if !ok {
			return nil
		}
		growth *= 1 + value
	}
	return roundedPointer(growth - 1)
}

// meanAmount averages the bars that traded, if enough of them did.
func meanAmount(bars []dal.DailyChange) (float64, bool) {
	total, count := 0.0, 0
	for _, bar := range bars {
		if bar.Amount > 0 {
			total += bar.Amount
			count++
		}
	}
	if count < signalMinBaseSessions {
		return 0, false
	}
	return total / float64(count), true
}

func roundedPointer(value float64) *float64 {
	rounded := round(value, 8)
	return &rounded
}
