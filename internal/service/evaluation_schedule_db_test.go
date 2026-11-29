//go:build cgo

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

func TestDailyEvaluationSelectsUnfinishedWindowsInsteadOfADateRange(t *testing.T) {
	scheduler, tasks, cfg, at := openListScheduleFixture(t)
	cfg.Scheduler.OpenListDocumentIngestion.Enabled = false
	cfg.Scheduler.RecommendationEvaluationRecent = config.DailyTaskScheduleConfig{Enabled: true, Hour: 4}
	ctx := context.Background()
	fourAM := time.Date(at.Year(), at.Month(), at.Day(), 4, 0, 0, 0, config.ChinaLocation)

	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, fourAM.Add(-time.Second)))
	for _, offset := range []time.Duration{0, time.Hour} {
		require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, fourAM.Add(offset)))
	}

	var rows []db_model.ScheduledTaskRun
	require.NoError(t, tasks.db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.EqualValues(t, domain.ScheduledTaskTypeEvaluationRecent, rows[0].TaskType)
	require.Equal(t, fourAM.Format(time.DateOnly), rows[0].TaskKey)
	var request RecommendationEvaluationRequest
	require.NoError(t, json.Unmarshal(rows[0].InputJSON, &request))
	require.True(t, request.OnlyUnfinished)
	require.Empty(t, request.DateFrom, "no recommend-date lookback bounds the daily run")
	require.Empty(t, request.DateTo)
	require.NotNil(t, request.OnlyActive)
	require.False(t, *request.OnlyActive)
	require.False(t, request.ForceRebuild)
}
