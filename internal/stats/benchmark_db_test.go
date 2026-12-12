//go:build cgo

package stats

import (
	"context"
	"testing"

	"finance-sys/internal/evaluation"

	"github.com/stretchr/testify/require"
)

// Repricing on another benchmark must give exactly what the evaluation would
// have stored had that benchmark been configured, dividends included.
func TestRepricedBenchmarkMatchesEvaluation(t *testing.T) {
	s := pageReportFixture(t, 0)
	performance := &s.runtime.Config().Evaluation.RecommendationPerformance
	performance.BenchmarkTSCode = "510300.SH"
	performance.BenchmarkOptions = []string{"510500.SH"}
	days := persistenceDays(6)
	// 510500.SH pays a dividend on session 3: its reference close is below the
	// previous raw close.
	benchmark := []evaluation.Quote{
		{TradeDate: days[0], Open: 5.0, High: 5.1, Low: 4.9, Close: 5.0, PreClose: 4.95},
		{TradeDate: days[1], Open: 5.02, High: 5.2, Low: 5.0, Close: 5.1, PreClose: 5.0},
		{TradeDate: days[2], Open: 5.1, High: 5.2, Low: 5.05, Close: 5.15, PreClose: 5.1},
		{TradeDate: days[3], Open: 5.0, High: 5.08, Low: 4.98, Close: 5.05, PreClose: 5.0},
		{TradeDate: days[4], Open: 5.06, High: 5.1, Low: 5.0, Close: 5.08, PreClose: 5.05},
	}
	for index, quote := range benchmark {
		require.NoError(t, s.db.Exec(`INSERT INTO stock_daily_quotes(id,ts_code,source,trade_date,open_price,close_price,high_price,low_price,volume,pct_chg,pre_close_price) VALUES(?,?,?,?,?,?,?,?,0,0,?)`,
			100+index, "510500.SH", "TUSHARE", quote.TradeDate, quote.Open, quote.Close, quote.High, quote.Low, quote.PreClose).Error)
	}
	stock := []evaluation.Quote{
		{TradeDate: days[0], Open: 10, High: 10.2, Low: 9.9, Close: 10, PreClose: 9.9},
		{TradeDate: days[1], Open: 10.1, High: 10.6, Low: 10.0, Close: 10.5, PreClose: 10},
		{TradeDate: days[2], Open: 10.5, High: 10.9, Low: 10.4, Close: 10.8, PreClose: 10.5},
		{TradeDate: days[3], Open: 10.8, High: 11.2, Low: 10.7, Close: 11.0, PreClose: 10.8},
	}
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(1,'博主','博主','')`).Error)
	expected := map[string]evaluation.Result{}
	for index, direction := range []string{"LONG", "SHORT"} {
		result := evaluation.EvaluateWindow(evaluation.Input{
			RecommendDate: days[0], Direction: direction, WindowDays: 3, Quotes: stock, MarketTradingDates: days,
			LatestMarketDate: days[5], MinQuoteCoverageRatio: 1, Benchmark: evaluation.NewSeries(benchmark),
		})
		require.Equal(t, evaluation.StatusReady, result.Status)
		require.NotNil(t, result.ExcessReturnRatio)
		expected[direction] = result
		// Stored against the default benchmark, whose values must be replaced.
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,direction_return_ratio,win_flag,benchmark_ts_code,benchmark_return_ratio,excess_return_ratio)
			VALUES(?,?,1,1,'600000.SH','600000.SH','浦发银行','STOCK','SH','银行','',?,?,3,'READY','','','TUSHARE','v4',?,?,?,1,'510300.SH',0.5,0.5)`,
			index+1, index+1, direction, days[0], *result.EntryDate, *result.ExitDate, *result.DirectionReturnRatio).Error)
	}

	ctx := context.Background()
	rows, err := s.metricRows(ctx, Filter{WindowDays: 3, Benchmark: "510500.SH"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, row := range rows {
		want := expected[row.Direction]
		require.Equal(t, *want.BenchmarkReturnRatio, *row.BenchmarkReturnRatio, row.Direction)
		require.Equal(t, *want.ExcessReturnRatio, *row.ExcessReturnRatio, row.Direction)
	}

	stored, err := s.metricRows(ctx, Filter{WindowDays: 3, Benchmark: "510300.SH"})
	require.NoError(t, err)
	require.InDelta(t, 0.5, *stored[0].ExcessReturnRatio, 1e-12, "the default benchmark keeps the stored values")

	_, err = s.metricRows(ctx, Filter{WindowDays: 3, Benchmark: "000300.SH"})
	require.ErrorIs(t, err, ErrInvalidFilter)

	// A benchmark that missed one session of the window has no excess return.
	require.NoError(t, s.db.Exec(`DELETE FROM stock_daily_quotes WHERE ts_code = '510500.SH' AND id = 102`).Error)
	gapped, err := s.metricRows(ctx, Filter{WindowDays: 3, Benchmark: "510500.SH"})
	require.NoError(t, err)
	for _, row := range gapped {
		require.Nil(t, row.ExcessReturnRatio)
		require.Nil(t, row.BenchmarkReturnRatio)
	}
}
