//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/evaluation"

	"github.com/stretchr/testify/require"
)

// signalFixture extends the page report fixture with the columns the signal
// history reads and a configured default benchmark.
func signalFixture(t *testing.T) *Service {
	t.Helper()
	s := pageReportFixture(t, 0)
	for _, ddl := range []string{
		`ALTER TABLE recommendation_events ADD COLUMN dedupe_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE recommendation_events ADD COLUMN created_at DATETIME`,
	} {
		require.NoError(t, s.db.Exec(ddl).Error)
	}
	performance := &s.runtime.Config().Evaluation.RecommendationPerformance
	performance.BenchmarkTSCode = "510300.SH"
	performance.BenchmarkOptions = []string{"510500.SH"}
	return s
}

func day(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

// The history answers as of a cutoff: an event exists from its creation, so
// a late analysis or a retried failure is invisible before it ran, and an
// outcome whose window has not closed before the cutoff day is pending.
func TestSignalHistoryIsPointInTime(t *testing.T) {
	s := signalFixture(t)
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(1,'甲','甲',''),(2,'乙','乙',''),(3,'丙','丙','')`).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO documents(id,title,file_name,author,institution,status,config_version,created_at,updated_at,raw_content) VALUES
		(1,'a','a','甲','', 'PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00',''),
		(2,'b','b','乙','', 'PLANNED',1,'2026-12-03 10:00:00','2026-12-03 10:00:00',''),
		(3,'c','c','丙','', 'PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00','')`).Error)
	// Event 2 was analysed after the 12-03 push; event 3's document arrived
	// in time but its analysis failed and only a retry on 12-08 produced it.
	require.NoError(t, s.db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,dedupe_key,created_at) VALUES
		(1,1,1,'600001','A_SHARE','SH','LONG',?,'观点甲','ACTIVE',10,0.8,'k1','2026-12-01 20:05:00'),
		(2,2,2,'600001','A_SHARE','SH','LONG',?,'观点乙','ACTIVE',10,0.8,'k2','2026-12-03 10:05:00'),
		(3,3,3,'600001','A_SHARE','SH','LONG',?,'观点丙','ACTIVE',10,0.8,'k3','2026-12-08 20:00:00')`, day("2026-12-01"), day("2026-12-02"), day("2026-12-01")).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO security_master VALUES('600001.SH','一号股份','')`).Error)
	for id, exit := range map[int]string{1: "2026-12-02", 2: "2026-12-03", 3: "2026-12-02"} {
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,direction_return_ratio,win_flag)
			VALUES(?,?,?,1,'600001.SH','600001.SH','一号股份','STOCK','SH','','','LONG',?,1,'READY','','','TUSHARE','v4',?,?,0.02,1)`, id, id, id, day("2026-11-30"), day(exit), day(exit)).Error)
	}
	ctx := context.Background()
	history, err := s.LoadSignalHistory(ctx, day("2026-11-25"), day("2026-12-05"), 1)
	require.NoError(t, err)

	morning := history.AsOf(time.Date(2026, 12, 3, 8, 30, 0, 0, config.ChinaLocation))
	ranking, err := morning.BloggerRankings(ctx, Filter{WindowDays: 1, Direction: "LONG", MinSampleCount: 1, Sort: "win_rate"})
	require.NoError(t, err)
	require.Len(t, ranking.Items, 1, "events 2 and 3 did not exist at 08:30")
	require.Equal(t, int64(1), ranking.Items[0].BloggerID)
	require.Equal(t, 1, ranking.Items[0].EvaluatedCount, "its window closed on 12-02, before the push day")

	candidates, err := morning.ConsensusCandidates(ctx, day("2026-11-30"), day("2026-12-03"), 1)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, 1, candidates[0].BloggerCount)
	require.Equal(t, []string{"600001.SH"}, morning.RecommendedSymbols(day("2026-11-30"), day("2026-12-03")))

	recent, err := morning.RecentRecommendations(ctx, []int64{1, 2, 3}, day("2026-11-30"), "LONG")
	require.NoError(t, err)
	require.Len(t, recent, 1)
	require.Equal(t, "k1", recent[0].DedupeKey)

	next := history.AsOf(time.Date(2026, 12, 4, 8, 30, 0, 0, config.ChinaLocation))
	ranking, err = next.BloggerRankings(ctx, Filter{WindowDays: 1, Direction: "LONG", MinSampleCount: 1, Sort: "win_rate"})
	require.NoError(t, err)
	require.Len(t, ranking.Items, 2, "event 2 now exists and its window closed on 12-03")
	candidates, err = next.ConsensusCandidates(ctx, day("2026-11-30"), day("2026-12-04"), 2)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, 2, candidates[0].BloggerCount, "the retried event 3 still did not exist")

	_, err = next.BloggerRankings(ctx, Filter{WindowDays: 5, Direction: "LONG"})
	require.Error(t, err, "the history holds one window only")
}

func insertQuote(t *testing.T, s *Service, id int, code string, date string, open, close, preClose float64) {
	t.Helper()
	require.NoError(t, s.db.Exec(`INSERT INTO stock_daily_quotes(id,ts_code,source,trade_date,open_price,close_price,high_price,low_price,volume,pct_chg,pre_close_price) VALUES(?,?,?,?,?,?,?,?,0,0,?)`,
		id, code, "TUSHARE", day(date), open, close, close, open, preClose).Error)
}

func TestSignalOutcomesBuyAtTheNextOpen(t *testing.T) {
	s := signalFixture(t)
	sessions := []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-07"}
	id := 100
	for index, date := range sessions {
		base := 4.0 + float64(index)*0.04
		insertQuote(t, s, id, "510300.SH", date, base, base+0.02, base-0.02)
		id++
		price := 10.0 + float64(index)
		insertQuote(t, s, id, "600001.SH", date, price, price+0.5, price-0.5)
		id++
	}
	china := config.ChinaLocation
	positions := []SignalPosition{
		// Sent before the open: bought at 12-02's open.
		{Group: "g", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 8, 30, 0, 0, china), TSCode: "600001.SH", Detail: true},
		// Sent after the open: bought at 12-03's open.
		{Group: "g", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 15, 12, 0, 0, china), TSCode: "600001.SH", Detail: true},
		// Sent on Saturday: bought on Monday 12-07.
		{Group: "g", Day: day("2026-12-05"), SentAt: time.Date(2026, 12, 5, 8, 30, 0, 0, china), TSCode: "600001.SH", Detail: true},
		// No quotes at all.
		{Group: "g", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 8, 30, 0, 0, china), TSCode: "999999.SH", Detail: true},
	}
	report, err := s.SignalOutcomes(context.Background(), positions, []SignalGroup{{Key: "g", Label: "组"}}, []int{1, 2}, 2, "")
	require.NoError(t, err)
	require.Equal(t, "2026-12-07", report.LatestSession)
	require.Equal(t, "510300.SH", report.BenchmarkTSCode)
	group := report.Groups[0]
	one := group.Windows[0]
	require.Equal(t, 3, one.SampleCount)
	require.Equal(t, 1, one.MissingCount)
	require.Zero(t, one.PendingCount)
	two := group.Windows[1]
	require.Equal(t, 2, two.SampleCount)
	require.Equal(t, 1, two.PendingCount, "the Monday entry needs one more session")

	series := evaluation.NewSeries([]evaluation.Quote{
		{TradeDate: day("2026-12-02"), Open: 11, High: 11.5, Low: 11, Close: 11.5, PreClose: 10.5},
		{TradeDate: day("2026-12-03"), Open: 12, High: 12.5, Low: 12, Close: 12.5, PreClose: 11.5},
	})
	want, ok := evaluation.BenchmarkWindowReturn(series, []time.Time{day("2026-12-02"), day("2026-12-03")})
	require.True(t, ok)
	require.Len(t, group.Days, 2)
	first := group.Days[0]
	require.Equal(t, "2026-12-02", first.Date)
	require.Equal(t, "2026-12-02", first.Items[0].EntryDate)
	require.Equal(t, "2026-12-03", first.Items[1].EntryDate)
	require.Equal(t, want, *first.Items[0].ReturnRatio)
	require.Equal(t, SignalOutcomeMissing, first.Items[2].Status)
	require.Equal(t, "2026-12-07", group.Days[1].Items[0].EntryDate)
	require.Equal(t, SignalOutcomePending, group.Days[1].Items[0].Status)

	// The curve starts at the first entry and averages the positions held.
	require.Equal(t, "2026-12-02", group.Curve[0].Date)
	require.Equal(t, 1, group.Curve[0].Positions)
	require.InDelta(t, 11.5/11, group.Curve[0].Equity, 1e-7)
	require.Equal(t, 2, group.Curve[1].Positions, "the 12-02 entry's second day and the 12-03 entry")
	require.InDelta(t, 11.5/11*(1+(12.5/11.5-1+12.5/12-1)/2), group.Curve[1].Equity, 1e-8)
	require.Len(t, report.BenchmarkCurve, len(group.Curve))
}
