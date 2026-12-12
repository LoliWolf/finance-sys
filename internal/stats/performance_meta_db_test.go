//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// persistenceDays returns n consecutive weekdays from 2026-03-02.
func persistenceDays(n int) []time.Time {
	days := make([]time.Time, 0, n)
	for day := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC); len(days) < n; day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			days = append(days, day)
		}
	}
	return days
}

// insertWindowMetric adds one READY 1-day metric entering and exiting on day.
func insertWindowMetric(t *testing.T, s *Service, id int, bloggerID int, day time.Time, win bool, excess float64) {
	t.Helper()
	ret, flag := -0.02, 0
	if win {
		ret, flag = 0.03, 1
	}
	recommend := day.AddDate(0, 0, -1)
	require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,raw_return_ratio,direction_return_ratio,win_flag,benchmark_ts_code,benchmark_return_ratio,excess_return_ratio)
		VALUES(?,?,?,1,'600000.SH','600000.SH','浦发银行','STOCK','SH','银行','','LONG',?,1,'READY','','','TUSHARE','v4',?,?,?,?,?,'510300.SH',0,?)`,
		id, id, bloggerID, recommend, day, day, ret, ret, flag, excess).Error)
}

// Three bloggers keep their order all month: every fold ranks them the same
// way in the ranking and test periods.
func TestRankingPersistenceRollsFoldsWithoutLookahead(t *testing.T) {
	s := pageReportFixture(t, 0)
	days := persistenceDays(22)
	id := 1
	for bloggerID, winEvery := range map[int]int{1: 1, 2: 2, 3: 0} {
		require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(?,?,?,'')`, bloggerID, "博主", "博主").Error)
		for index, day := range days {
			win := winEvery == 1 || (winEvery == 2 && index%2 == 0)
			insertWindowMetric(t, s, id, bloggerID, day, win, float64(3-bloggerID)/100+float64(index)/10000)
			id++
		}
	}

	response, err := s.RankingPersistence(context.Background(), Filter{WindowDays: 1, MinSampleCount: 2}, RankingPersistenceParams{RankDays: 5, TestDays: 5, StepDays: 5})
	require.NoError(t, err)
	require.Len(t, response.Folds, 3, "folds start at sessions 7, 12 and 17, aligned to the latest complete test")
	last := response.Folds[2]
	require.Equal(t, days[12].Format(time.DateOnly), last.RankFrom)
	require.Equal(t, days[16].Format(time.DateOnly), last.RankTo, "ranking ends the session before the test")
	require.Equal(t, days[17].Format(time.DateOnly), last.TestFrom)
	require.Equal(t, days[21].Format(time.DateOnly), last.TestTo)
	for _, fold := range response.Folds {
		require.Len(t, fold.Metrics, len(persistenceMetrics))
		for _, metric := range fold.Metrics {
			require.Equal(t, 3, metric.BloggerCount, metric.Metric)
			require.InDelta(t, 1, *metric.RankCorrelation, 1e-9, metric.Metric)
		}
		require.InDelta(t, 1, *fold.Metrics[0].TopThirdAfter, 1e-9, "the leader keeps winning")
		require.InDelta(t, 0, *fold.Metrics[0].BottomThirdAfter, 1e-9)
	}
	require.Len(t, response.Summaries, len(persistenceMetrics))
	for _, summary := range response.Summaries {
		require.Equal(t, 3, summary.FoldCount, summary.Metric)
		require.InDelta(t, 1, *summary.MeanCorrelation, 1e-9, summary.Metric)
		require.InDelta(t, 1, *summary.PositiveShare, 1e-9)
		require.Zero(t, summary.SignificantPositive, "three bloggers can never clear the threshold")
		require.Nil(t, summary.CorrelationT, "identical correlations have no spread")
	}
}

// A 3-session window is only known once it closes: the latest test period
// must leave room for its windows, and ranking uses exits, not entries.
func TestRankingPersistenceWaitsForWindowsToClose(t *testing.T) {
	s := pageReportFixture(t, 0)
	days := persistenceDays(12)
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(1,'博主','博主','')`).Error)
	for index := 0; index+2 < len(days); index++ {
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,direction_return_ratio,win_flag)
			VALUES(?,?,1,1,'600000.SH','600000.SH','浦发银行','STOCK','SH','银行','','LONG',?,3,'READY','','','TUSHARE','v4',?,?,0.01,1)`,
			index+1, index+1, days[index].AddDate(0, 0, -1), days[index], days[index+2]).Error)
	}
	response, err := s.RankingPersistence(context.Background(), Filter{WindowDays: 3, MinSampleCount: 1}, RankingPersistenceParams{RankDays: 3, TestDays: 2, StepDays: 2})
	require.NoError(t, err)
	require.NotEmpty(t, response.Folds)
	last := response.Folds[len(response.Folds)-1]
	// The latest exit is session 11; a test entering at session 8 closes at 10
	// and one entering at 9 closes at 11, so the last test covers sessions 8-9.
	require.Equal(t, days[8].Format(time.DateOnly), last.TestFrom)
	require.Equal(t, days[9].Format(time.DateOnly), last.TestTo)
	require.Equal(t, days[5].Format(time.DateOnly), last.RankFrom, "ranking counts outcomes that closed in sessions 5-7")
	require.Equal(t, 1, last.Metrics[0].BloggerCount)
	require.Nil(t, last.Metrics[0].RankCorrelation, "one blogger cannot be ranked")
}

func TestRankingPersistenceRejectsBadPeriods(t *testing.T) {
	s := pageReportFixture(t, 0)
	_, err := s.RankingPersistence(context.Background(), Filter{WindowDays: 1}, RankingPersistenceParams{RankDays: 0, TestDays: 5, StepDays: 5})
	require.ErrorIs(t, err, ErrInvalidFilter)
}
