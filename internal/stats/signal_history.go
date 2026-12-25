package stats

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/evaluation"
)

// SignalHistory holds, from one load, what the morning digests could have
// seen on any day of a span: long recommendation events and the ranking
// window's metrics, each with the time the event was created. Replays read it
// through AsOf instead of querying the database day by day.
type SignalHistory struct {
	service    *Service
	windowDays int
	rows       []metricRow
	events     []historyEvent
	// holdouts leaves out posts of blogger pool accounts before the digests
	// counted them (candidates, trials, accounts never admitted).
	holdouts *poolHoldouts
	// limitUps holds what LoadLimitUps read for limitUpCodes.
	limitUps     *signalTape
	limitUpCodes map[string]struct{}
}

// historyEvent's AvailableAt follows metricRow.AvailableAt.
type historyEvent struct {
	RecommendationEventID int64
	SourceDocumentID      int64
	BloggerID             int64
	BloggerName           string
	DedupeKey             string
	TSCode                string
	SecurityName          string
	AssetType             string
	RecommendDate         time.Time
	Thesis                string
	Confidence            float64
	ParticipationType     string
	// SourceType is the document's ingestion source; 0 is a manual upload.
	SourceType  int
	AvailableAt time.Time
}

// historyMetricScan reads a metric with its event's creation time.
type historyMetricScan struct {
	Row         metricRow `gorm:"embedded"`
	AvailableAt time.Time
}

// LoadSignalHistory loads long events dated from..to and their metrics of
// one window. An event counts from when it was created, which is when the
// analysis produced it: a document analysed late, or only after a failed run
// was retried, was not visible to the digests before that. Superseded events
// are left out.
func (s *Service) LoadSignalHistory(ctx context.Context, from time.Time, to time.Time, windowDays int) (*SignalHistory, error) {
	history := &SignalHistory{service: s, windowDays: windowDays}
	var scans []historyMetricScan
	err := s.db.WithContext(ctx).
		Table("recommendation_event_window_metrics AS m").
		Select(`m.recommendation_event_id, COALESCE(re.source_document_id, 0) AS source_document_id,
			m.blogger_id, b.name AS blogger_name, b.institution,
			m.security_master_id, m.ts_code, m.symbol, m.security_name, m.asset_type, m.market, m.industry, m.sector_type,
			m.direction, m.recommend_date, m.window_days, m.status, m.direction_return_ratio,
			m.max_favorable_return_ratio, m.max_adverse_return_ratio, m.max_drawdown_ratio, m.win_flag,
			m.excess_return_ratio, m.benchmark_return_ratio, m.entry_date, m.exit_date,
			re.created_at AS available_at`).
		Joins("JOIN bloggers AS b ON b.id = m.blogger_id").
		Joins("JOIN recommendation_events AS re ON re.id = m.recommendation_event_id").
		Where("m.window_days = ?", windowDays).
		Where("m.direction = ?", "LONG").
		Where("m.recommend_date >= ? AND m.recommend_date <= ?", from, to).
		Scan(&scans).Error
	if err != nil {
		return nil, fmt.Errorf("load signal history metrics: %w", err)
	}
	history.rows = make([]metricRow, 0, len(scans))
	for _, scan := range scans {
		row := scan.Row
		row.AvailableAt = scan.AvailableAt
		history.rows = append(history.rows, row)
	}
	err = s.db.WithContext(ctx).
		Table("recommendation_events AS re").
		Select(`re.id AS recommendation_event_id, re.source_document_id, re.blogger_id, b.name AS blogger_name, re.dedupe_key,
			COALESCE(sm.ts_code, re.symbol) AS ts_code, COALESCE(sm.name, '') AS security_name, re.asset_type,
			re.recommend_date, SUBSTR(re.thesis, 1, 64) AS thesis, re.confidence, re.participation_type, `+eventSourceTypeColumn+`,
			re.created_at AS available_at`).
		Joins("JOIN bloggers AS b ON b.id = re.blogger_id").
		Joins(eventSecurityJoin).
		Where("re.status <> ?", "SUPERSEDED").
		Where("re.direction = ?", "LONG").
		Where("re.recommend_date >= ? AND re.recommend_date <= ?", from, to).
		Order("re.recommend_date DESC, re.id DESC").
		Scan(&history.events).Error
	if err != nil {
		return nil, fmt.Errorf("load signal history events: %w", err)
	}
	if history.holdouts, err = s.loadPoolHoldouts(ctx); err != nil {
		return nil, err
	}
	return history, nil
}

// PointInTimeStats answers the digest queries as the data stood at a cutoff:
// only events created by then count, and an outcome counts only when its
// window closed before the cutoff day (the morning evaluation has priced the
// previous session at most).
type PointInTimeStats struct {
	history *SignalHistory
	cutoff  time.Time
	day     time.Time
}

// AsOf fixes the cutoff, given in the digest's time zone.
func (h *SignalHistory) AsOf(cutoff time.Time) *PointInTimeStats {
	return &PointInTimeStats{
		history: h,
		cutoff:  time.Date(cutoff.Year(), cutoff.Month(), cutoff.Day(), cutoff.Hour(), cutoff.Minute(), cutoff.Second(), cutoff.Nanosecond(), time.UTC),
		day:     time.Date(cutoff.Year(), cutoff.Month(), cutoff.Day(), 0, 0, 0, 0, time.UTC),
	}
}

func (p *PointInTimeStats) available(at time.Time) bool {
	return !at.After(p.cutoff)
}

// counted reports whether a digest at the cutoff saw the post: it existed and
// its pool account (if any) was admitted to the digests by then.
func (p *PointInTimeStats) counted(at time.Time, sourceDocumentID int64) bool {
	return p.available(at) && !p.history.holdouts.heldOut(sourceDocumentID, p.cutoff)
}

// BloggerRankings ranks the history's metrics as of the cutoff. It supports
// the filters the top-blogger digest uses and rejects any other.
func (p *PointInTimeStats) BloggerRankings(_ context.Context, filter Filter) (*BloggerRankingResponse, error) {
	if filter.WindowDays != p.history.windowDays || strings.ToUpper(filter.Direction) != "LONG" {
		return nil, fmt.Errorf("signal history holds LONG window %d metrics, not %s window %d", p.history.windowDays, filter.Direction, filter.WindowDays)
	}
	if filter.Market != "" || filter.AssetType != "" || filter.Status != "" || filter.BloggerID != 0 || filter.BloggerName != "" ||
		filter.TSCode != "" || filter.Symbol != "" || filter.Benchmark != "" || filter.Source != "" {
		return nil, fmt.Errorf("signal history rankings support only date, sample and sort filters")
	}
	filter = p.history.service.normalizeFilter(filter)
	rows := make([]metricRow, 0, len(p.history.rows))
	for _, entry := range p.history.rows {
		date := dateOnlyUTC(entry.RecommendDate)
		if (filter.DateFrom != nil && date.Before(*filter.DateFrom)) || (filter.DateTo != nil && date.After(*filter.DateTo)) || !p.counted(entry.AvailableAt, entry.SourceDocumentID) {
			continue
		}
		row := entry
		if evaluation.Status(row.Status) == evaluation.StatusReady && (row.ExitDate == nil || !dateOnlyUTC(*row.ExitDate).Before(p.day)) {
			row.Status = string(evaluation.StatusPending)
			row.WinFlag, row.DirectionReturnRatio, row.ExcessReturnRatio, row.BenchmarkReturnRatio = nil, nil, nil, nil
			row.MaxFavorableReturnRatio, row.MaxAdverseReturnRatio, row.MaxDrawdownRatio = nil, nil, nil
		}
		rows = append(rows, row)
	}
	return rankBloggerRows(filter, rows, 0)
}

// ConsensusCandidates groups the long events dated from..to that existed.
func (p *PointInTimeStats) ConsensusCandidates(_ context.Context, from time.Time, to time.Time, minBloggers int) ([]ConsensusCandidate, error) {
	rows := make([]consensusEventRow, 0)
	for _, event := range p.history.events {
		date := dateOnlyUTC(event.RecommendDate)
		if date.Before(from) || date.After(to) || !p.counted(event.AvailableAt, event.SourceDocumentID) {
			continue
		}
		rows = append(rows, consensusEventRow{TSCode: event.TSCode, SecurityName: event.SecurityName, AssetType: event.AssetType,
			BloggerID: event.BloggerID, BloggerName: event.BloggerName, RecommendDate: event.RecommendDate})
	}
	return groupConsensusRows(rows, minBloggers), nil
}

// RecentRecommendations lists the bloggers' long events dated from the given
// day up to the cutoff day that existed, newest first, one per key.
func (p *PointInTimeStats) RecentRecommendations(_ context.Context, bloggerIDs []int64, from time.Time, direction string) ([]RecentRecommendation, error) {
	if strings.ToUpper(direction) != "LONG" {
		return nil, fmt.Errorf("signal history holds LONG events only, not %s", direction)
	}
	wanted := make(map[int64]struct{}, len(bloggerIDs))
	for _, bloggerID := range bloggerIDs {
		wanted[bloggerID] = struct{}{}
	}
	rows := make([]RecentRecommendation, 0)
	for _, event := range p.history.events {
		date := dateOnlyUTC(event.RecommendDate)
		if _, ok := wanted[event.BloggerID]; !ok || date.Before(from) || date.After(p.day) || !p.counted(event.AvailableAt, event.SourceDocumentID) {
			continue
		}
		rows = append(rows, RecentRecommendation{RecommendationEventID: event.RecommendationEventID, BloggerID: event.BloggerID,
			DedupeKey: event.DedupeKey, TSCode: event.TSCode, SecurityName: event.SecurityName, AssetType: event.AssetType,
			RecommendDate: event.RecommendDate, Thesis: event.Thesis, Confidence: event.Confidence})
	}
	return dedupeRecentRecommendations(rows), nil
}

// RecommendedSymbols lists, sorted, every symbol long-recommended from..to
// by an existing event: the pool a digest picks from that day.
func (p *PointInTimeStats) RecommendedSymbols(from time.Time, to time.Time) []string {
	seen := make(map[string]struct{})
	for _, event := range p.history.events {
		date := dateOnlyUTC(event.RecommendDate)
		if date.Before(from) || date.After(to) || !p.counted(event.AvailableAt, event.SourceDocumentID) {
			continue
		}
		seen[strings.ToUpper(event.TSCode)] = struct{}{}
	}
	symbols := make([]string, 0, len(seen))
	for symbol := range seen {
		symbols = append(symbols, symbol)
	}
	sort.Strings(symbols)
	return symbols
}
