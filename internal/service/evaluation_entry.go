package service

import (
	"context"
	"fmt"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
)

// The opening price is set when the opening auction closes: 09:25 on the
// A-share exchanges. A Hong Kong order has to be in by 09:15, when
// pre-opening order input ends.
const (
	aShareOpeningAuctionCutoff = 9*time.Hour + 25*time.Minute
	hkOpeningAuctionCutoff     = 9*time.Hour + 15*time.Minute
)

// evaluationEntryRule tells, per event, whether the configured entry rule
// buys at the recommend date's open. Only FIRST_OPEN_AFTER_PUBLISH does, for
// a post whose publish time is known and fell before that day's opening
// auction closed; the zero rule never does.
type evaluationEntryRule struct {
	publishTimes map[int64]time.Time
	location     *time.Location
}

// newEvaluationEntryRule loads what the configured rule reads for the events:
// their posts' publish times in the configured timezone.
func (s *RecommendationEvaluationService) newEvaluationEntryRule(ctx context.Context, rule string, events []db_model.RecommendationEvent) (evaluationEntryRule, error) {
	if rule != config.EntryPriceRuleFirstOpenAfterPublish {
		return evaluationEntryRule{}, nil
	}
	cfg := s.runtime.Config()
	if cfg == nil {
		return evaluationEntryRule{}, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return evaluationEntryRule{}, fmt.Errorf("load evaluation timezone %q: %w", cfg.Meta.Timezone, err)
	}
	seen := make(map[int64]struct{}, len(events))
	documentIDs := make([]int64, 0, len(events))
	for _, event := range events {
		if _, ok := seen[event.SourceDocumentID]; ok || event.SourceDocumentID <= 0 {
			continue
		}
		seen[event.SourceDocumentID] = struct{}{}
		documentIDs = append(documentIDs, event.SourceDocumentID)
	}
	publishTimes, err := dal.ExternalDocumentIngestions.QueryPublishTimes(ctx, s.db, documentIDs, domain.PublishTimeSourceTypes())
	if err != nil {
		return evaluationEntryRule{}, fmt.Errorf("load post publish times: %w", err)
	}
	return evaluationEntryRule{publishTimes: publishTimes, location: location}, nil
}

func (r evaluationEntryRule) onRecommendDate(event db_model.RecommendationEvent, security *db_model.SecurityMaster) bool {
	publishedAt, ok := r.publishTimes[event.SourceDocumentID]
	if !ok || security == nil {
		return false
	}
	return publishedBeforeOpen(publishedAt, event.RecommendDate, security.AssetType, r.location)
}

// publishedBeforeOpen reports whether a post published at publishedAt could
// still be bought at its recommend date's opening price: it went out on that
// local date before the market's opening auction closed.
func publishedBeforeOpen(publishedAt time.Time, recommendDate time.Time, assetType string, location *time.Location) bool {
	local := publishedAt.In(location)
	year, month, day := recommendDate.Date()
	if local.Year() != year || local.Month() != month || local.Day() != day {
		return false
	}
	cutoff := aShareOpeningAuctionCutoff
	if assetType == securityAssetTypeHKStock {
		cutoff = hkOpeningAuctionCutoff
	}
	midnight := time.Date(year, month, day, 0, 0, 0, 0, location)
	return local.Sub(midnight) < cutoff
}
