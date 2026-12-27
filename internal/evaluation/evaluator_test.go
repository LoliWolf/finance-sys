package evaluation_test

import (
	"testing"
	"time"

	"finance-sys/internal/evaluation"

	"github.com/stretchr/testify/require"
)

func TestEvaluateWindowLong(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate:         date("2026-01-02"),
		Direction:             "LONG",
		WindowDays:            5,
		Quotes:                longQuotes(),
		MarketTradingDates:    dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09"),
		LatestMarketDate:      date("2026-01-09"),
		WinThresholdRatio:     0,
		MinQuoteCoverageRatio: 1,
	})

	require.Equal(t, evaluation.StatusReady, result.Status)
	require.Equal(t, "2026-01-02", result.BaseDate.Format(time.DateOnly))
	require.Equal(t, "2026-01-05", result.EntryDate.Format(time.DateOnly))
	require.Equal(t, "2026-01-09", result.ExitDate.Format(time.DateOnly))
	require.InDelta(t, 10, *result.EntryPrice, 0.000001)
	require.InDelta(t, 0.2, *result.RawReturnRatio, 0.000001)
	require.InDelta(t, 0.2, *result.DirectionReturnRatio, 0.000001)
	require.InDelta(t, 0.3, *result.MaxFavorableReturnRatio, 0.000001)
	require.InDelta(t, -0.1, *result.MaxAdverseReturnRatio, 0.000001)
	require.InDelta(t, -0.0608695652, *result.MaxDrawdownRatio, 0.000001)
	require.True(t, *result.WinFlag)
	require.Equal(t, 5, result.ActualQuoteCount)
	require.Zero(t, result.MissingQuoteCount)
}

func TestEvaluateWindowShortUsesDirectionalFormula(t *testing.T) {
	quotes := []evaluation.Quote{
		quote("2026-01-02", 10, 10.4, 9.8, 10),
		quote("2026-01-05", 10, 10.2, 9.2, 9.5),
		quote("2026-01-06", 9.5, 9.7, 8.8, 9),
	}
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate:      date("2026-01-02"),
		Direction:          "short",
		WindowDays:         2,
		Quotes:             quotes,
		MarketTradingDates: dates("2026-01-05", "2026-01-06"),
		LatestMarketDate:   date("2026-01-06"),
	})

	require.Equal(t, evaluation.StatusReady, result.Status)
	require.InDelta(t, -0.1, *result.RawReturnRatio, 0.000001)
	require.InDelta(t, 10.0/9.0-1, *result.DirectionReturnRatio, 0.000001)
	require.InDelta(t, 10.0/8.8-1, *result.MaxFavorableReturnRatio, 0.000001)
	require.InDelta(t, 10.0/10.2-1, *result.MaxAdverseReturnRatio, 0.000001)
	require.True(t, *result.WinFlag)
}

func TestEvaluateWindowPendingWhenWindowHasNotMatured(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    5,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 10, 10, 10, 10),
			quote("2026-01-05", 10, 11, 9, 10.5),
			quote("2026-01-06", 10.5, 11, 10, 10.8),
		},
		MarketTradingDates: dates("2026-01-05", "2026-01-06"),
		LatestMarketDate:   date("2026-01-06"),
	})

	require.Equal(t, evaluation.StatusPending, result.Status)
	require.Equal(t, evaluation.ReasonWindowNotMatured, result.ReasonCode)
	require.Equal(t, "2026-01-05", result.EntryDate.Format(time.DateOnly))
	require.Nil(t, result.ExitDate)
	require.Equal(t, 2, result.ActualQuoteCount)
	require.Equal(t, 3, result.MissingQuoteCount)
}

func TestEvaluateWindowIncompleteWhenMarketMaturedButQuotesMissing(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    5,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 10, 10, 10, 10),
			quote("2026-01-05", 10, 11, 9, 10.5),
			quote("2026-01-06", 10.5, 11, 10, 10.8),
			quote("2026-01-09", 10.8, 11.2, 10.5, 11),
		},
		MarketTradingDates:    dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09"),
		LatestMarketDate:      date("2026-01-09"),
		MinQuoteCoverageRatio: 1,
	})

	require.Equal(t, evaluation.StatusIncomplete, result.Status)
	require.Equal(t, evaluation.ReasonQuoteGap, result.ReasonCode)
	require.Equal(t, 3, result.ActualQuoteCount)
	require.Equal(t, 2, result.MissingQuoteCount)
}

func TestEvaluateWindowUsesFixedMarketWindowWhenStockQuoteIsMissing(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    5,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 9.8, 10.2, 9.7, 10),
			quote("2026-01-05", 10, 11, 9, 10.5),
			quote("2026-01-06", 10.5, 12, 10.2, 11.5),
			quote("2026-01-08", 11.5, 13, 11, 12.5),
			quote("2026-01-09", 12.5, 12.8, 11.5, 12),
			quote("2026-01-12", 12, 14, 11.8, 13.5),
		},
		MarketTradingDates:    dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09", "2026-01-12"),
		LatestMarketDate:      date("2026-01-12"),
		MinQuoteCoverageRatio: 1,
	})

	require.Equal(t, evaluation.StatusIncomplete, result.Status)
	require.Equal(t, evaluation.ReasonQuoteGap, result.ReasonCode)
	require.Equal(t, "2026-01-05", result.EntryDate.Format(time.DateOnly))
	require.Equal(t, "2026-01-09", result.ExitDate.Format(time.DateOnly))
	require.InDelta(t, 12, *result.ExitClosePrice, 0.000001)
	require.Equal(t, 4, result.ActualQuoteCount)
	require.Equal(t, 1, result.MissingQuoteCount)
	require.Nil(t, result.DirectionReturnRatio)
}

func TestEvaluateWindowCanEvaluatePartialCoverageWithoutExtendingWindow(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    5,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 9.8, 10.2, 9.7, 10),
			quote("2026-01-05", 10, 11, 9, 10.5),
			quote("2026-01-06", 10.5, 12, 10.2, 11.5),
			quote("2026-01-08", 11.5, 13, 11, 12.5),
			quote("2026-01-09", 12.5, 12.8, 11.5, 12),
			quote("2026-01-12", 12, 14, 11.8, 13.5),
		},
		MarketTradingDates:    dates("2026-01-09", "2026-01-05", "2026-01-06", "2026-01-08", "2026-01-07", "2026-01-09", "2026-01-12"),
		LatestMarketDate:      date("2026-01-12"),
		MinQuoteCoverageRatio: 0.8,
	})

	require.Equal(t, evaluation.StatusReady, result.Status)
	require.Equal(t, "2026-01-09", result.ExitDate.Format(time.DateOnly))
	require.Equal(t, 4, result.ActualQuoteCount)
	require.Equal(t, 1, result.MissingQuoteCount)
	require.InDelta(t, 0.2, *result.DirectionReturnRatio, 0.000001)
}

func TestEvaluateWindowMissingEntryQuoteIsIncomplete(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    5,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 9.8, 10.2, 9.7, 10),
			quote("2026-01-06", 10.5, 12, 10.2, 11.5),
			quote("2026-01-07", 11.5, 12, 11, 11.8),
			quote("2026-01-08", 11.8, 13, 11.5, 12.5),
			quote("2026-01-09", 12.5, 12.8, 11.5, 12),
			quote("2026-01-12", 12, 14, 11.8, 13.5),
		},
		MarketTradingDates: dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09", "2026-01-12"),
		LatestMarketDate:   date("2026-01-12"),
	})

	require.Equal(t, evaluation.StatusIncomplete, result.Status)
	require.Equal(t, evaluation.ReasonEntryQuoteMissing, result.ReasonCode)
	require.Equal(t, "2026-01-05", result.EntryDate.Format(time.DateOnly))
	require.Nil(t, result.EntryPrice)
	require.Equal(t, "2026-01-09", result.ExitDate.Format(time.DateOnly))
	require.Nil(t, result.DirectionReturnRatio)
}

func TestEvaluateWindowMissingExitQuoteIsIncomplete(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    5,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 9.8, 10.2, 9.7, 10),
			quote("2026-01-05", 10, 11, 9, 10.5),
			quote("2026-01-06", 10.5, 12, 10.2, 11.5),
			quote("2026-01-07", 11.5, 12, 11, 11.8),
			quote("2026-01-08", 11.8, 13, 11.5, 12.5),
			quote("2026-01-12", 12, 14, 11.8, 13.5),
		},
		MarketTradingDates: dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09", "2026-01-12"),
		LatestMarketDate:   date("2026-01-12"),
	})

	require.Equal(t, evaluation.StatusIncomplete, result.Status)
	require.Equal(t, evaluation.ReasonExitQuoteMissing, result.ReasonCode)
	require.Equal(t, "2026-01-09", result.ExitDate.Format(time.DateOnly))
	require.Nil(t, result.ExitClosePrice)
	require.Nil(t, result.DirectionReturnRatio)
}

func TestEvaluateWindowSkipsCalendarDaysThatAreNotMarketTradingDates(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-09-30"),
		Direction:     "LONG",
		WindowDays:    3,
		Quotes: []evaluation.Quote{
			quote("2026-09-30", 10, 10.2, 9.8, 10),
			quote("2026-10-01", 20, 21, 19, 20),
			quote("2026-10-09", 10, 10.5, 9.8, 10.2),
			quote("2026-10-12", 10.2, 10.8, 10, 10.5),
			quote("2026-10-13", 10.5, 11.2, 10.3, 11),
		},
		MarketTradingDates: dates("2026-10-13", "2026-10-09", "2026-09-30", "2026-10-12"),
		LatestMarketDate:   date("2026-10-13"),
	})

	require.Equal(t, evaluation.StatusReady, result.Status)
	require.Equal(t, "2026-10-09", result.EntryDate.Format(time.DateOnly))
	require.Equal(t, "2026-10-13", result.ExitDate.Format(time.DateOnly))
	require.Equal(t, 3, result.ActualQuoteCount)
	require.InDelta(t, 0.1, *result.DirectionReturnRatio, 0.000001)
}

// A post that was public before the opening auction buys that day's open; on
// a day without a session it still waits for the next one.
func TestEvaluateWindowEntersOnTheRecommendDateWhenPublishedBeforeTheOpen(t *testing.T) {
	input := evaluation.Input{
		RecommendDate:      date("2026-01-05"),
		Direction:          "LONG",
		WindowDays:         2,
		Quotes:             longQuotes(),
		MarketTradingDates: dates("2026-01-02", "2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09"),
		LatestMarketDate:   date("2026-01-09"),
	}
	nextOpen := evaluation.EvaluateWindow(input)
	require.Equal(t, "2026-01-06", nextOpen.EntryDate.Format(time.DateOnly))
	require.Equal(t, "2026-01-07", nextOpen.ExitDate.Format(time.DateOnly))

	input.EntryOnRecommendDate = true
	sameDay := evaluation.EvaluateWindow(input)
	require.Equal(t, evaluation.StatusReady, sameDay.Status)
	require.Equal(t, "2026-01-05", sameDay.EntryDate.Format(time.DateOnly))
	require.Equal(t, "2026-01-06", sameDay.ExitDate.Format(time.DateOnly))
	require.InDelta(t, 10, *sameDay.EntryPrice, 0.000001)
	require.InDelta(t, 0.15, *sameDay.DirectionReturnRatio, 0.000001, "10 at the 01-05 open to 11.5 at the 01-06 close")

	input.RecommendDate = date("2026-01-03") // a Saturday
	weekend := evaluation.EvaluateWindow(input)
	require.Equal(t, "2026-01-05", weekend.EntryDate.Format(time.DateOnly), "no session that day: the next one")
}

func TestEvaluateWindowRejectsInvalidOHLC(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    1,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 10, 10, 10, 10),
			quote("2026-01-05", 0, 11, 9, 10),
		},
		MarketTradingDates: dates("2026-01-05"),
		LatestMarketDate:   date("2026-01-05"),
	})

	require.Equal(t, evaluation.StatusFailed, result.Status)
	require.Equal(t, evaluation.ReasonInvalidPrice, result.ReasonCode)
}

// A 10-for-4 bonus issue inside the window used to show up as a 25% loss.
func TestEvaluateWindowAdjustsBonusSharesInsideWindow(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    2,
		Quotes: []evaluation.Quote{
			quoteWithPreClose("2026-01-02", 10, 10, 10, 10, 10),
			quoteWithPreClose("2026-01-05", 10, 10.5, 9.8, 10, 10),
			quoteWithPreClose("2026-01-06", 7.2, 7.6, 7.1, 7.5, 7.14),
		},
		MarketTradingDates: dates("2026-01-05", "2026-01-06"),
		LatestMarketDate:   date("2026-01-06"),
	})

	factor := 10 / 7.14
	require.Equal(t, evaluation.StatusReady, result.Status)
	require.InDelta(t, 7.5, *result.ExitClosePrice, 0.000001, "the stored exit price stays the real market close")
	require.InDelta(t, factor, *result.AdjustmentFactor, 0.000001)
	require.InDelta(t, 7.5*factor/10-1, *result.RawReturnRatio, 0.000001)
	require.InDelta(t, 7.5*factor/10-1, *result.DirectionReturnRatio, 0.000001)
	require.InDelta(t, 7.6*factor/10-1, *result.MaxFavorableReturnRatio, 0.000001)
	require.Equal(t, "2026-01-06", result.BestTradeDate.Format(time.DateOnly))
	require.InDelta(t, -0.02, *result.MaxAdverseReturnRatio, 0.000001)
	require.InDelta(t, 0, *result.MaxDrawdownRatio, 0.000001)
	require.True(t, *result.WinFlag)
	require.Nil(t, result.BenchmarkReturnRatio, "no benchmark was configured")
	require.Nil(t, result.ExcessReturnRatio)
}

func TestEvaluateWindowWithoutCorporateActionKeepsFactorOne(t *testing.T) {
	quotes := longQuotes()
	for index := 1; index < len(quotes); index++ {
		quotes[index].PreClose = quotes[index-1].Close
	}
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate:      date("2026-01-02"),
		Direction:          "LONG",
		WindowDays:         5,
		Quotes:             quotes,
		MarketTradingDates: dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09"),
		LatestMarketDate:   date("2026-01-09"),
	})

	require.Equal(t, evaluation.StatusReady, result.Status)
	require.Equal(t, 1.0, *result.AdjustmentFactor)
	require.InDelta(t, 0.2, *result.DirectionReturnRatio, 0.000001)
}

func TestEvaluateWindowExcessReturnOverBenchmark(t *testing.T) {
	benchmark := evaluation.NewSeries([]evaluation.Quote{
		quoteWithPreClose("2026-01-05", 4, 4.1, 3.9, 4.04, 4),
		quoteWithPreClose("2026-01-06", 4.04, 4.1, 4, 4.08, 4.04),
	})
	long := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "LONG",
		WindowDays:    2,
		Quotes: []evaluation.Quote{
			quoteWithPreClose("2026-01-02", 10, 10, 10, 10, 10),
			quoteWithPreClose("2026-01-05", 10, 10.5, 9.8, 10, 10),
			quoteWithPreClose("2026-01-06", 7.2, 7.6, 7.1, 7.5, 7.14),
		},
		MarketTradingDates: dates("2026-01-05", "2026-01-06"),
		LatestMarketDate:   date("2026-01-06"),
		Benchmark:          benchmark,
	})
	require.InDelta(t, 0.02, *long.BenchmarkReturnRatio, 0.000001)
	require.InDelta(t, 7.5*10/7.14/10-1-0.02, *long.ExcessReturnRatio, 0.000001)

	falling := evaluation.NewSeries([]evaluation.Quote{
		quoteWithPreClose("2026-01-05", 4, 4.1, 3.9, 3.9, 4),
		quoteWithPreClose("2026-01-06", 3.9, 3.9, 3.7, 3.8, 3.9),
	})
	short := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate: date("2026-01-02"),
		Direction:     "SHORT",
		WindowDays:    2,
		Quotes: []evaluation.Quote{
			quote("2026-01-02", 10, 10.4, 9.8, 10),
			quote("2026-01-05", 10, 10.2, 9.2, 9.5),
			quote("2026-01-06", 9.5, 9.7, 8.8, 9),
		},
		MarketTradingDates: dates("2026-01-05", "2026-01-06"),
		LatestMarketDate:   date("2026-01-06"),
		Benchmark:          falling,
	})
	require.InDelta(t, -0.05, *short.BenchmarkReturnRatio, 0.000001, "the benchmark return is reported long-only")
	require.InDelta(t, (10.0/9.0-1)-(1/0.95-1), *short.ExcessReturnRatio, 0.000001, "a short is compared with shorting the benchmark")
}

func TestEvaluateWindowBenchmarkGapLeavesExcessUnavailable(t *testing.T) {
	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate:      date("2026-01-02"),
		Direction:          "LONG",
		WindowDays:         5,
		Quotes:             longQuotes(),
		MarketTradingDates: dates("2026-01-05", "2026-01-06", "2026-01-07", "2026-01-08", "2026-01-09"),
		LatestMarketDate:   date("2026-01-09"),
		Benchmark: evaluation.NewSeries([]evaluation.Quote{
			quote("2026-01-05", 4, 4.1, 3.9, 4),
			quote("2026-01-06", 4, 4.1, 3.9, 4),
			quote("2026-01-08", 4, 4.1, 3.9, 4),
			quote("2026-01-09", 4, 4.1, 3.9, 4),
		}),
	})

	require.Equal(t, evaluation.StatusReady, result.Status, "the recommendation itself is still evaluable")
	require.InDelta(t, 0.2, *result.DirectionReturnRatio, 0.000001)
	require.Nil(t, result.BenchmarkReturnRatio)
	require.Nil(t, result.ExcessReturnRatio)
}

func TestCumulativeAdjustmentReanchorsAtAnySession(t *testing.T) {
	factors := evaluation.CumulativeAdjustment([]evaluation.Quote{
		quoteWithPreClose("2026-01-05", 10, 10, 10, 10, 0),
		quoteWithPreClose("2026-01-06", 10, 10, 10, 10, 10),
		quoteWithPreClose("2026-01-07", 9.5, 9.6, 9.4, 9.5, 9.5),
		quoteWithPreClose("2026-01-08", 9.5, 9.6, 9.4, 9.5, 0),
	})

	require.Equal(t, []float64{1, 1, 10 / 9.5, 10 / 9.5}, factors, "an unknown reference close leaves the session unadjusted")
}

func longQuotes() []evaluation.Quote {
	return []evaluation.Quote{
		quote("2026-01-02", 9.8, 10.2, 9.7, 10),
		quote("2026-01-05", 10, 11, 9, 10.5),
		quote("2026-01-06", 10.5, 12, 10.2, 11.5),
		quote("2026-01-07", 11.5, 11.8, 10.5, 10.8),
		quote("2026-01-08", 10.8, 13, 10.7, 12.5),
		quote("2026-01-09", 12.5, 12.8, 11.5, 12),
	}
}

func quote(day string, open, high, low, close float64) evaluation.Quote {
	return evaluation.Quote{TradeDate: date(day), Open: open, High: high, Low: low, Close: close}
}

func quoteWithPreClose(day string, open, high, low, close, preClose float64) evaluation.Quote {
	result := quote(day, open, high, low, close)
	result.PreClose = preClose
	return result
}

func dates(values ...string) []time.Time {
	result := make([]time.Time, 0, len(values))
	for _, value := range values {
		result = append(result, date(value))
	}
	return result
}

func date(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}
