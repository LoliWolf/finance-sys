package service

import (
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

// The opening price is out of reach once the opening auction closes: 09:25
// for A shares, order input ending at 09:15 in Hong Kong. Only a post of the
// recommend date itself counts.
func TestPublishedBeforeOpenUsesTheOpeningAuction(t *testing.T) {
	monday := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	at := func(day, hour, minute, second int) time.Time {
		return time.Date(2026, 12, day, hour, minute, second, 0, config.ChinaLocation)
	}
	for _, check := range []struct {
		published time.Time
		assetType string
		want      bool
	}{
		{at(21, 0, 30, 0), "STOCK", true},
		{at(21, 9, 24, 59), "STOCK", true},
		{at(21, 9, 25, 0), "STOCK", false},
		{at(21, 13, 0, 0), "ETF", false},
		{at(20, 23, 0, 0), "STOCK", false},
		{at(21, 9, 14, 59), securityAssetTypeHKStock, true},
		{at(21, 9, 15, 0), securityAssetTypeHKStock, false},
		// Stored as a UTC instant: 00:30 UTC is 08:30 in Shanghai.
		{time.Date(2026, 12, 21, 0, 30, 0, 0, time.UTC), "SECTOR", true},
	} {
		require.Equal(t, check.want, publishedBeforeOpen(check.published, monday, check.assetType, config.ChinaLocation), "%s %s", check.published, check.assetType)
	}
}

func TestEvaluationEntryRuleNeedsAKnownPublishTime(t *testing.T) {
	event := db_model.RecommendationEvent{SourceDocumentID: 7, RecommendDate: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)}
	stock := &db_model.SecurityMaster{AssetType: "STOCK"}
	rule := evaluationEntryRule{publishTimes: map[int64]time.Time{7: time.Date(2026, 12, 21, 8, 0, 0, 0, config.ChinaLocation)}, location: config.ChinaLocation}
	require.True(t, rule.onRecommendDate(event, stock))
	require.False(t, rule.onRecommendDate(event, nil), "an unresolved security is never priced")
	other := event
	other.SourceDocumentID = 8
	require.False(t, rule.onRecommendDate(other, stock), "no publish time: the next session")
	require.False(t, evaluationEntryRule{}.onRecommendDate(event, stock), "NEXT_TRADE_OPEN loads nothing and never buys the same day")
}
