package stats

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// eventSecurityMatch resolves events that stored a bare symbol plus market.
const eventSecurityMatch = "sm.ts_code = CASE WHEN re.symbol LIKE '%.%' THEN re.symbol ELSE CONCAT(re.symbol, '.', re.market) END"

// eventSecurityJoin keeps events whose symbol is not in the security master;
// eventSecurityInnerJoin drops them.
const (
	eventSecurityJoin      = "LEFT JOIN security_master AS sm ON " + eventSecurityMatch
	eventSecurityInnerJoin = "JOIN security_master AS sm ON " + eventSecurityMatch
)

// ConsensusCandidate is a symbol that several distinct bloggers recommended
// long inside the requested recommendation-date range.
type ConsensusCandidate struct {
	TSCode              string
	SecurityName        string
	AssetType           string
	BloggerCount        int
	BloggerNames        []string
	RecommendationCount int
	LatestRecommendDate time.Time
}

type consensusEventRow struct {
	TSCode        string
	SecurityName  string
	AssetType     string
	BloggerID     int64
	BloggerName   string
	RecommendDate time.Time
}

// ConsensusCandidates groups long recommendations dated from..to by symbol and
// keeps symbols with at least minBloggers distinct bloggers, most bloggers
// first. Blogger names are ordered by their latest recommendation. Posts of
// pool accounts not yet admitted to the digests (candidates, trials) do not
// count.
func (s *Service) ConsensusCandidates(ctx context.Context, from time.Time, to time.Time, minBloggers int) ([]ConsensusCandidate, error) {
	heldOut, err := s.heldOutPoolDocuments(ctx, from.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}
	var rows []consensusEventRow
	err = excludeHeldOut(s.db.WithContext(ctx), heldOut).
		Table("recommendation_events AS re").
		Select(`COALESCE(sm.ts_code, re.symbol) AS ts_code, COALESCE(sm.name, '') AS security_name, re.asset_type,
			re.blogger_id, b.name AS blogger_name, re.recommend_date`).
		Joins("JOIN bloggers AS b ON b.id = re.blogger_id").
		Joins(eventSecurityJoin).
		Where("re.status <> ?", "SUPERSEDED").
		Where("re.direction = ?", "LONG").
		Where("re.recommend_date >= ? AND re.recommend_date <= ?", from, to).
		Order("re.recommend_date DESC, re.id DESC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return groupConsensusRows(rows, minBloggers), nil
}

// groupConsensusRows groups long events, newest first, by symbol and keeps
// symbols with at least minBloggers distinct bloggers.
func groupConsensusRows(rows []consensusEventRow, minBloggers int) []ConsensusCandidate {
	type builder struct {
		candidate ConsensusCandidate
		bloggers  map[int64]struct{}
	}
	grouped := make(map[string]*builder)
	for _, row := range rows {
		key := strings.ToUpper(row.TSCode)
		entry := grouped[key]
		if entry == nil {
			entry = &builder{
				candidate: ConsensusCandidate{TSCode: key, SecurityName: row.SecurityName, AssetType: row.AssetType, LatestRecommendDate: row.RecommendDate},
				bloggers:  make(map[int64]struct{}),
			}
			grouped[key] = entry
		}
		entry.candidate.RecommendationCount++
		if _, seen := entry.bloggers[row.BloggerID]; !seen {
			entry.bloggers[row.BloggerID] = struct{}{}
			entry.candidate.BloggerNames = append(entry.candidate.BloggerNames, row.BloggerName)
		}
	}
	result := make([]ConsensusCandidate, 0, len(grouped))
	for _, entry := range grouped {
		entry.candidate.BloggerCount = len(entry.bloggers)
		if entry.candidate.BloggerCount >= minBloggers {
			result = append(result, entry.candidate)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].BloggerCount != result[j].BloggerCount {
			return result[i].BloggerCount > result[j].BloggerCount
		}
		if !result[i].LatestRecommendDate.Equal(result[j].LatestRecommendDate) {
			return result[i].LatestRecommendDate.After(result[j].LatestRecommendDate)
		}
		return result[i].TSCode < result[j].TSCode
	})
	return result
}

// RecentRecommendation is one recommendation of a tracked blogger. DedupeKey
// is the business key that survives re-analysis of the source document.
type RecentRecommendation struct {
	RecommendationEventID int64
	BloggerID             int64
	DedupeKey             string
	TSCode                string
	SecurityName          string
	AssetType             string
	RecommendDate         time.Time
	Thesis                string
	Confidence            float64
}

// RecentRecommendations lists non-superseded recommendations of the bloggers
// in one direction dated on or after from, newest first, one per dedupe key,
// leaving out posts of pool accounts not yet admitted to the digests.
func (s *Service) RecentRecommendations(ctx context.Context, bloggerIDs []int64, from time.Time, direction string) ([]RecentRecommendation, error) {
	if len(bloggerIDs) == 0 {
		return []RecentRecommendation{}, nil
	}
	heldOut, err := s.heldOutPoolDocuments(ctx, from.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}
	var rows []RecentRecommendation
	err = excludeHeldOut(s.db.WithContext(ctx), heldOut).
		Table("recommendation_events AS re").
		Select(`re.id AS recommendation_event_id, re.blogger_id, re.dedupe_key, COALESCE(sm.ts_code, re.symbol) AS ts_code,
			COALESCE(sm.name, '') AS security_name, re.asset_type, re.recommend_date, re.thesis, re.confidence`).
		Joins(eventSecurityJoin).
		Where("re.blogger_id IN ?", bloggerIDs).
		Where("re.status <> ?", "SUPERSEDED").
		Where("re.direction = ?", strings.ToUpper(direction)).
		Where("re.recommend_date >= ?", from).
		Order("re.recommend_date DESC, re.id DESC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return dedupeRecentRecommendations(rows), nil
}

// dedupeRecentRecommendations keeps the newest row of each dedupe key; rows
// arrive newest first.
func dedupeRecentRecommendations(rows []RecentRecommendation) []RecentRecommendation {
	seen := make(map[string]struct{}, len(rows))
	result := make([]RecentRecommendation, 0, len(rows))
	for _, row := range rows {
		if row.DedupeKey == "" {
			row.DedupeKey = fmt.Sprintf("event:%d", row.RecommendationEventID)
		}
		if _, duplicated := seen[row.DedupeKey]; duplicated {
			continue
		}
		seen[row.DedupeKey] = struct{}{}
		result = append(result, row)
	}
	return result
}
