package stats

import (
	"context"
	"fmt"
	"time"

	"finance-sys/internal/utils"

	"gorm.io/gorm"
)

// PoolLegacyEligibleFrom is the push_eligible_from of accounts that were
// subscribed before the blogger pool existed: always eligible.
var PoolLegacyEligibleFrom = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// heldOutPoolDocuments lists the desk documents (articles dated since
// "since", or all for a zero time) of pool accounts the digests leave out
// today: candidates, trials, rejected and dropped accounts, whose
// push_eligible_from is NULL. Posts outside the pool always count.
func (s *Service) heldOutPoolDocuments(ctx context.Context, since time.Time) ([]int64, error) {
	var accounts []poolHoldoutAccount
	err := s.db.WithContext(ctx).
		Table("blogger_pool_accounts").
		Select("source_type, user_id, push_eligible_from").
		Where("push_eligible_from IS NULL").
		Scan(&accounts).Error
	if err != nil {
		return nil, fmt.Errorf("load pool accounts held out of the digests: %w", err)
	}
	if len(accounts) == 0 {
		return nil, nil
	}
	held := make(map[PoolAccountKey]struct{}, len(accounts))
	for _, account := range accounts {
		held[PoolAccountKey{SourceType: account.SourceType, UserID: account.UserID}] = struct{}{}
	}
	documents, err := s.deskDocuments(ctx, since)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, document := range documents {
		if key, ok := PoolAccountOfFile(document.SourceType, document.FileName); ok {
			if _, isHeld := held[key]; isHeld {
				ids = append(ids, document.DocumentID)
			}
		}
	}
	return ids, nil
}

// deskDocuments lists the stored desk documents with their file names.
func (s *Service) deskDocuments(ctx context.Context, since time.Time) ([]poolHoldoutDocument, error) {
	var documents []poolHoldoutDocument
	query := s.db.WithContext(ctx).
		Table("external_document_ingestions").
		Select("document_id, source_type, file_name").
		Where("source_type IN ? AND document_id IS NOT NULL", []int{2, 3, 4})
	if !since.IsZero() {
		query = query.Where("article_date >= ?", since)
	}
	if err := query.Scan(&documents).Error; err != nil {
		return nil, fmt.Errorf("load desk documents of pool accounts: %w", err)
	}
	return documents, nil
}

// excludeHeldOut drops events whose source document is held out; callers
// alias recommendation_events as re.
func excludeHeldOut(tx *gorm.DB, documentIDs []int64) *gorm.DB {
	if len(documentIDs) == 0 {
		return tx
	}
	return tx.Where("(re.source_document_id IS NULL OR re.source_document_id NOT IN ?)", documentIDs)
}

// poolHoldouts maps the documents of every pool account that was not always
// eligible to the time it became eligible, for replays: the far future while
// the account is still held out. Times follow the replay convention (the
// digest time zone's wall clock labelled UTC).
type poolHoldouts struct {
	eligibleFrom map[int64]time.Time
}

var poolNeverEligible = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

type poolHoldoutAccount struct {
	SourceType       int
	UserID           int64
	PushEligibleFrom *time.Time
}

type poolHoldoutDocument struct {
	DocumentID int64
	SourceType int
	FileName   string
}

// loadPoolHoldouts reads the accounts that joined the digests late or not
// at all, then their documents. Without such accounts nothing is held out.
func (s *Service) loadPoolHoldouts(ctx context.Context) (*poolHoldouts, error) {
	holdouts := &poolHoldouts{eligibleFrom: map[int64]time.Time{}}
	var accounts []poolHoldoutAccount
	err := s.db.WithContext(ctx).
		Table("blogger_pool_accounts").
		Select("source_type, user_id, push_eligible_from").
		Where("push_eligible_from IS NULL OR push_eligible_from > ?", PoolLegacyEligibleFrom.AddDate(0, 0, 1)).
		Scan(&accounts).Error
	if err != nil {
		return nil, fmt.Errorf("load pool accounts held out of the digests: %w", err)
	}
	if len(accounts) == 0 {
		return holdouts, nil
	}
	location := utils.MustLocation("Asia/Shanghai")
	if cfg := s.runtime.Config(); cfg != nil && cfg.Meta.Timezone != "" {
		location = utils.MustLocation(cfg.Meta.Timezone)
	}
	eligible := make(map[PoolAccountKey]time.Time, len(accounts))
	for _, account := range accounts {
		from := poolNeverEligible
		if account.PushEligibleFrom != nil {
			local := account.PushEligibleFrom.In(location)
			from = time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), time.UTC)
		}
		eligible[PoolAccountKey{SourceType: account.SourceType, UserID: account.UserID}] = from
	}
	documents, err := s.deskDocuments(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	for _, document := range documents {
		key, ok := PoolAccountOfFile(document.SourceType, document.FileName)
		if !ok {
			continue
		}
		if from, held := eligible[key]; held {
			holdouts.eligibleFrom[document.DocumentID] = from
		}
	}
	return holdouts, nil
}

// heldOut reports whether a digest at cutoff (replay convention) leaves the
// document's recommendations out.
func (h *poolHoldouts) heldOut(documentID int64, cutoff time.Time) bool {
	if h == nil || documentID <= 0 {
		return false
	}
	from, ok := h.eligibleFrom[documentID]
	return ok && from.After(cutoff)
}
