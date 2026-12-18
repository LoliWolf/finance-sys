package stats

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/evaluation"

	"gorm.io/gorm"
)

type Service struct {
	db      *gorm.DB
	runtime *config.Runtime
}

type metricRow struct {
	RecommendationEventID   int64
	SourceDocumentID        int64
	BloggerID               int64
	BloggerName             string
	Institution             string
	SecurityMasterID        int64
	TSCode                  string
	Symbol                  string
	SecurityName            string
	AssetType               string
	Market                  string
	Industry                string
	SectorType              string
	Direction               string
	RecommendDate           time.Time
	WindowDays              int
	Status                  string
	DirectionReturnRatio    *float64
	MaxFavorableReturnRatio *float64
	MaxAdverseReturnRatio   *float64
	MaxDrawdownRatio        *float64
	WinFlag                 *bool
	ExcessReturnRatio       *float64
	BenchmarkReturnRatio    *float64
	EntryDate               *time.Time
	ExitDate                *time.Time
	// AvailableAt is when the recommendation event was created, as the
	// database keeps it (Asia/Shanghai wall clock labelled UTC); only the signal
	// history sets it.
	AvailableAt time.Time `gorm:"-"`
}

type recommendationLedgerMetricRow struct {
	RecommendationEventID int64
	TSCode                string
	Symbol                string
	SecurityName          string
	AssetType             string
	Market                string
	SectorType            string
	WindowDays            int
	Status                string
	ReasonCode            string
	ReasonMessage         string
	RawReturnRatio        *float64
}

type aggregate struct {
	sampleCount     int
	evaluatedCount  int
	pendingCount    int
	incompleteCount int
	winCount        int
	returns         []float64
	favorableTotal  float64
	adverseTotal    float64
	drawdownTotal   float64
	articles        map[articleKey]*articleTally
	// excess holds READY samples whose benchmark window was complete.
	excess           []float64
	beatCount        int
	benchmarkReturns []float64
}

func NewService(db *gorm.DB, runtime *config.Runtime) *Service {
	return &Service{db: db, runtime: runtime}
}

func (s *Service) BloggerRankings(ctx context.Context, filter Filter) (*BloggerRankingResponse, error) {
	return s.bloggerRankings(ctx, filter, 0)
}

func (s *Service) bloggerRankings(ctx context.Context, filter Filter, exportLimit int) (*BloggerRankingResponse, error) {
	filter = s.normalizeFilter(filter)
	rows, err := s.metricRows(ctx, filter)
	if err != nil {
		return nil, err
	}
	return rankBloggerRows(filter, rows, exportLimit)
}

// rankBloggerRows ranks the metric rows already selected by the normalized
// filter; the point-in-time replay feeds it rows as they stood on one day.
func rankBloggerRows(filter Filter, rows []metricRow, exportLimit int) (*BloggerRankingResponse, error) {
	type bloggerAggregate struct {
		name        string
		institution string
		values      aggregate
	}
	grouped := make(map[int64]*bloggerAggregate)
	overall := aggregate{}
	for _, row := range rows {
		entry := grouped[row.BloggerID]
		if entry == nil {
			entry = &bloggerAggregate{name: row.BloggerName, institution: row.Institution}
			grouped[row.BloggerID] = entry
		}
		addMetric(&entry.values, row)
		addMetric(&overall, row)
	}
	// The priors come from every filtered blogger, including those below the
	// minimum sample count, so the threshold does not move the estimates.
	bloggerIDs := make([]int64, 0, len(grouped))
	for bloggerID := range grouped {
		bloggerIDs = append(bloggerIDs, bloggerID)
	}
	// Summing in a fixed order keeps the floating-point estimates repeatable.
	sort.Slice(bloggerIDs, func(i, j int) bool { return bloggerIDs[i] < bloggerIDs[j] })
	groups := make([]shrinkageGroup, 0, len(grouped))
	for _, bloggerID := range bloggerIDs {
		values := grouped[bloggerID].values
		groups = append(groups, shrinkageGroup{wins: values.winCount, evaluated: values.evaluatedCount, excess: values.excess})
	}
	prior := estimateShrinkage(groups)
	items := make([]BloggerRankingItem, 0, len(grouped))
	for bloggerID, entry := range grouped {
		if entry.values.evaluatedCount < filter.MinSampleCount {
			continue
		}
		item := bloggerRankingItem(bloggerID, entry.name, entry.institution, entry.values)
		if item.EvaluatedArticleCount < filter.MinArticleCount {
			continue
		}
		item.WinRateShrunk = prior.shrunkWinRate(entry.values.winCount, entry.values.evaluatedCount)
		item.AvgExcessReturnShrunk = prior.shrunkExcess(entry.values.excess)
		items = append(items, item)
	}
	sortBloggerRankings(items, filter.Sort)
	for index := range items {
		items[index].Rank = index + 1
	}
	// The name search only narrows the rows; ranks stay those of the full ranking
	// under the same filters, and the overview still covers every blogger.
	if keyword := normalizeSearchText(filter.BloggerName); keyword != "" {
		matched := items[:0]
		for _, item := range items {
			if strings.Contains(normalizeSearchText(item.BloggerName), keyword) {
				matched = append(matched, item)
			}
		}
		items = matched
	}
	if exportLimit > 0 {
		if err := checkPageExportLimit(len(items), exportLimit); err != nil {
			return nil, err
		}
		filter.Limit, filter.Offset = exportLimit, 0
	}
	items = applyRankingLimit(items, filter.Offset, filter.Limit)
	return &BloggerRankingResponse{
		WindowDays: filter.WindowDays,
		DateFrom:   formatOptionalDate(filter.DateFrom),
		DateTo:     formatOptionalDate(filter.DateTo),
		Overview: Overview{
			TotalBloggers:             len(grouped),
			EvaluatedRecommendations:  overall.evaluatedCount,
			PendingRecommendations:    overall.pendingCount,
			IncompleteRecommendations: overall.incompleteCount,
			AverageWinRate:            ratio(overall.winCount, overall.evaluatedCount),
			ArticleWinStats:           articleWinStats(overall),
			AverageReturnRatio:        average(overall.returns),
			BenchmarkStats:            benchmarkStats(overall),
		},
		Shrinkage: prior.summary(),
		Items:     items,
	}, nil
}

func (s *Service) BloggerSummary(ctx context.Context, bloggerID int64, filter Filter) (*BloggerSummaryResponse, error) {
	blogger, err := dal.Bloggers.QueryByID(ctx, s.db, bloggerID)
	if err != nil {
		return nil, err
	}
	filter.BloggerID = bloggerID
	filter.WindowDays = 0
	filter.MinSampleCount = 0
	rows, err := s.metricRows(ctx, filter)
	if err != nil {
		return nil, err
	}
	grouped := make(map[int]*aggregate)
	for _, row := range rows {
		entry := grouped[row.WindowDays]
		if entry == nil {
			entry = &aggregate{}
			grouped[row.WindowDays] = entry
		}
		addMetric(entry, row)
	}
	windows := configuredWindows(s.runtime)
	items := make([]BloggerWindowSummary, 0, len(windows))
	for _, window := range windows {
		values := aggregate{}
		if existing := grouped[window]; existing != nil {
			values = *existing
		}
		items = append(items, BloggerWindowSummary{
			WindowSummary:   windowSummary(window, values),
			ArticleWinStats: articleWinStats(values),
		})
	}
	return &BloggerSummaryResponse{
		BloggerID:   blogger.ID,
		BloggerName: blogger.Name,
		Institution: blogger.Institution,
		Windows:     items,
	}, nil
}

func (s *Service) BloggerTimeseries(ctx context.Context, bloggerID int64, filter Filter) (*BloggerTimeseriesResponse, error) {
	if _, err := dal.Bloggers.QueryByID(ctx, s.db, bloggerID); err != nil {
		return nil, err
	}
	filter = s.normalizeFilter(filter)
	filter.BloggerID = bloggerID
	rows, err := s.metricRows(ctx, filter)
	if err != nil {
		return nil, err
	}
	grouped := make(map[string]*aggregate)
	for _, row := range rows {
		period := row.RecommendDate.Format("2006-01")
		entry := grouped[period]
		if entry == nil {
			entry = &aggregate{}
			grouped[period] = entry
		}
		addMetric(entry, row)
	}
	periods := make([]string, 0, len(grouped))
	for period := range grouped {
		periods = append(periods, period)
	}
	sort.Strings(periods)
	items := make([]TimeseriesPoint, 0, len(periods))
	for _, period := range periods {
		values := grouped[period]
		items = append(items, TimeseriesPoint{
			Period:          period,
			WindowDays:      filter.WindowDays,
			SampleCount:     values.sampleCount,
			EvaluatedCount:  values.evaluatedCount,
			PendingCount:    values.pendingCount,
			WinCount:        values.winCount,
			WinRate:         ratio(values.winCount, values.evaluatedCount),
			ArticleWinStats: articleWinStats(*values),
			AvgReturnRatio:  average(values.returns),
			BenchmarkStats:  benchmarkStats(*values),
		})
	}
	return &BloggerTimeseriesResponse{BloggerID: bloggerID, WindowDays: filter.WindowDays, Items: items}, nil
}

func (s *Service) RecommendationPerformanceList(ctx context.Context, filter Filter) (*RecommendationPerformanceList, error) {
	return s.recommendationPerformanceList(ctx, filter, 0)
}

func (s *Service) recommendationPerformanceList(ctx context.Context, filter Filter, exportLimit int) (*RecommendationPerformanceList, error) {
	filter = s.normalizeFilter(filter)
	tx := s.db.WithContext(ctx).
		Table("recommendation_event_window_metrics AS m").
		Joins("JOIN recommendation_events AS re ON re.id = m.recommendation_event_id").
		Joins("JOIN bloggers AS b ON b.id = m.blogger_id")
	tx = applyMetricFilters(tx, filter)
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, err
	}
	if exportLimit > 0 {
		if err := checkPageExportLimit(int(total), exportLimit); err != nil {
			return nil, err
		}
		filter.Limit, filter.Offset = exportLimit, 0
	}
	var items []RecommendationPerformanceItem
	selectSQL := `
		m.recommendation_event_id, m.blogger_id, b.name AS blogger_name, b.institution,
			re.source_document_id, m.ts_code, m.symbol, m.security_name, m.asset_type, m.market, m.industry, m.sector_type,
		m.direction, m.recommend_date, re.participation_type, re.thesis, m.window_days, m.status, m.reason_code, m.reason_message,
		m.entry_date, m.entry_price, m.exit_date, m.exit_close_price, m.adjustment_factor, m.direction_return_ratio,
		m.benchmark_return_ratio, m.excess_return_ratio,
		m.max_favorable_return_ratio, m.max_adverse_return_ratio, m.max_drawdown_ratio, m.win_flag`
	query := tx.Select(selectSQL).
		Order("m.recommend_date DESC, m.recommendation_event_id DESC").
		Limit(filter.Limit).
		Offset(filter.Offset)
	if err := query.Scan(&items).Error; err != nil {
		return nil, err
	}
	if err := s.repricePerformanceItems(ctx, filter, items); err != nil {
		return nil, err
	}
	return &RecommendationPerformanceList{Total: total, WindowDays: filter.WindowDays, Items: items}, nil
}

// RecommendationLedger returns one row per recommendation event and attaches
// every configured evaluation window to that row. The event table is the
// pagination source so a missing or not-yet-created metric never removes the
// underlying recommendation from the ledger.
func (s *Service) RecommendationLedger(ctx context.Context, filter Filter) (*RecommendationLedgerList, error) {
	return s.recommendationLedger(ctx, normalizePagination(filter), 0)
}

func (s *Service) recommendationLedger(ctx context.Context, filter Filter, exportLimit int) (*RecommendationLedgerList, error) {
	filter.AssetType = normalizeAssetTypeFilter(filter.AssetType)
	quoteSource := configuredQuoteSource(s.runtime)
	base := s.db.WithContext(ctx).
		Table("recommendation_events AS re").
		Joins("JOIN bloggers AS b ON b.id = re.blogger_id").
		Joins("LEFT JOIN security_master AS sm ON sm.ts_code = CASE WHEN re.symbol LIKE '%.%' THEN re.symbol ELSE CONCAT(re.symbol, '.', re.market) END")
	base = applyRecommendationLedgerFilters(base, filter, quoteSource)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, err
	}
	if exportLimit > 0 {
		if total > int64(exportLimit) {
			return nil, &RecommendationExportLimitError{Total: total, Limit: exportLimit}
		}
		filter.Limit, filter.Offset = exportLimit, 0
	}

	items := make([]RecommendationLedgerItem, 0, filter.Limit)
	selectSQL := `
		re.id AS recommendation_event_id, re.blogger_id, b.name AS blogger_name, b.institution,
		COALESCE(sm.ts_code, '') AS ts_code, re.symbol, COALESCE(sm.name, '') AS security_name,
			re.asset_type, re.market, COALESCE(sm.sector_type, '') AS sector_type, re.direction, re.recommend_date, re.participation_type, re.thesis`
	if err := base.Select(selectSQL).
		Order("re.recommend_date DESC, re.id DESC").
		Limit(filter.Limit).
		Offset(filter.Offset).
		Scan(&items).Error; err != nil {
		return nil, err
	}

	windows := configuredWindows(s.runtime)
	if len(items) > 0 {
		eventIDs := make([]int64, 0, len(items))
		for _, item := range items {
			eventIDs = append(eventIDs, item.RecommendationEventID)
		}
		var metrics []recommendationLedgerMetricRow
		err := s.db.WithContext(ctx).
			Table("recommendation_event_window_metrics AS m").
			Select(`m.recommendation_event_id, m.ts_code, m.symbol, m.security_name, m.asset_type, m.market, m.sector_type,
				m.window_days, m.status, m.reason_code, m.reason_message, m.raw_return_ratio`).
			Where("m.recommendation_event_id IN ?", eventIDs).
			Where("m.window_days IN ?", windows).
			Where("m.quote_source = ?", quoteSource).
			Order("m.recommendation_event_id ASC, m.window_days ASC").
			Scan(&metrics).Error
		if err != nil {
			return nil, err
		}
		mergeRecommendationLedgerMetrics(items, metrics, windows)
	}

	page, totalPages := paginationMetadata(total, filter.Offset, filter.Limit)
	return &RecommendationLedgerList{
		Total:      total,
		Page:       page,
		PageSize:   filter.Limit,
		TotalPages: totalPages,
		Items:      items,
	}, nil
}

func (s *Service) RecommendationDetail(ctx context.Context, eventID int64) (*RecommendationDetail, error) {
	var item RecommendationContext
	err := s.db.WithContext(ctx).
		Table("recommendation_events AS re").
		Select(`re.id AS recommendation_event_id, re.blogger_id, b.name AS blogger_name, b.institution,
			re.source_document_id, COALESCE(d.title, '') AS document_title, COALESCE(d.file_name, '') AS document_file_name,
			re.symbol, re.asset_type, re.market, COALESCE(sm.sector_type, '') AS sector_type, re.direction, re.recommend_date, re.reference_price,
			re.confidence, re.status AS recommendation_status, re.participation_type, re.thesis`).
		Joins("JOIN bloggers AS b ON b.id = re.blogger_id").
		Joins("LEFT JOIN documents AS d ON d.id = re.source_document_id").
		Joins("LEFT JOIN security_master AS sm ON sm.ts_code = CASE WHEN re.symbol LIKE '%.%' THEN re.symbol ELSE CONCAT(re.symbol, '.', re.market) END").
		Where("re.id = ?", eventID).
		Take(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, dal.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	evidences, err := dal.RecommendationEventEvidences.QueryByEventID(ctx, s.db, eventID)
	if err != nil {
		return nil, err
	}
	item.Evidence = make([]Evidence, 0, len(evidences))
	for _, evidence := range evidences {
		item.Evidence = append(item.Evidence, Evidence{ChunkIndex: int(evidence.ChunkIndex), Text: evidence.EvidenceText})
	}
	metrics, err := dal.RecommendationEventWindowMetrics.QueryByEventID(ctx, s.db, eventID)
	if err != nil {
		return nil, err
	}
	return &RecommendationDetail{Recommendation: item, Metrics: metrics}, nil
}

func (s *Service) PriceSeries(ctx context.Context, eventID int64, daysBefore int, daysAfter int) (*PriceSeriesResponse, error) {
	detail, err := s.RecommendationDetail(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if daysBefore < 0 {
		daysBefore = 0
	}
	if daysBefore > 60 {
		daysBefore = 60
	}
	if daysAfter <= 0 {
		daysAfter = 90
	}
	if daysAfter > 250 {
		daysAfter = 250
	}
	metrics := detail.Metrics
	tsCode := strings.ToUpper(strings.TrimSpace(detail.Recommendation.Symbol))
	securityName := ""
	for _, metric := range metrics {
		if metric.TSCode != "" {
			tsCode = metric.TSCode
			securityName = metric.SecurityName
			break
		}
	}
	if !strings.Contains(tsCode, ".") {
		market := strings.ToUpper(strings.TrimSpace(detail.Recommendation.Market))
		if market != "" {
			tsCode += "." + market
		}
	}
	quoteSource := "TUSHARE"
	if cfg := s.runtime.Config(); cfg != nil && cfg.Evaluation.RecommendationPerformance.QuoteSource != "" {
		quoteSource = cfg.Evaluation.RecommendationPerformance.QuoteSource
	}
	if isHKTSCode(tsCode) {
		if hkSource, ok := configuredHKQuoteSource(s.runtime); ok {
			quoteSource = hkSource
		}
	}
	quotes, err := dal.StockDailyQuotes.QueryByTSCodeRange(ctx, s.db, tsCode, quoteSource, time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{})
	if err != nil {
		return nil, err
	}
	anchor := 0
	for index, quote := range quotes {
		anchor = index
		if !quote.TradeDate.Before(detail.Recommendation.RecommendDate) {
			break
		}
	}
	// Re-anchor the ex-rights adjustment at the entry session (the first one
	// after the recommendation date) so the path matches the window metrics.
	entryIndex := len(quotes) - 1
	for index, quote := range quotes {
		if quote.TradeDate.After(detail.Recommendation.RecommendDate) {
			entryIndex = index
			break
		}
	}
	factors := evaluation.CumulativeAdjustment(adjustmentQuotes(quotes))
	var anchorDate *time.Time
	if entryIndex >= 0 {
		value := quotes[entryIndex].TradeDate
		anchorDate = &value
	}
	start := anchor - daysBefore
	if start < 0 {
		start = 0
	}
	end := anchor + daysAfter + 1
	if end > len(quotes) {
		end = len(quotes)
	}
	points := make([]PricePoint, 0, maxInt(end-start, 0))
	if start < end {
		for offset, quote := range quotes[start:end] {
			scale := factors[start+offset] / factors[entryIndex]
			points = append(points, PricePoint{
				TradeDate:  quote.TradeDate,
				OpenPrice:  round(quote.OpenPrice*scale, 4),
				HighPrice:  round(quote.HighPrice*scale, 4),
				LowPrice:   round(quote.LowPrice*scale, 4),
				ClosePrice: round(quote.ClosePrice*scale, 4),
				Volume:     quote.Volume,
				PctChg:     quote.PctChg,
			})
		}
	}
	recommendDate := detail.Recommendation.RecommendDate
	markers := []PriceMarker{{Type: "recommend", Label: "推荐日", TradeDate: &recommendDate}}
	for _, metric := range metrics {
		if metric.EntryDate != nil {
			markers = append(markers, PriceMarker{Type: "entry", Label: "T+1 入场", TradeDate: metric.EntryDate, WindowDays: int(metric.WindowDays)})
		}
		if metric.ExitDate != nil {
			markers = append(markers, PriceMarker{Type: "exit", Label: fmt.Sprintf("%d 日退出", metric.WindowDays), TradeDate: metric.ExitDate, WindowDays: int(metric.WindowDays)})
		}
		if metric.BestTradeDate != nil {
			markers = append(markers, PriceMarker{Type: "best", Label: fmt.Sprintf("%d 日最佳点", metric.WindowDays), TradeDate: metric.BestTradeDate, WindowDays: int(metric.WindowDays)})
		}
		if metric.WorstTradeDate != nil {
			markers = append(markers, PriceMarker{Type: "worst", Label: fmt.Sprintf("%d 日最不利点", metric.WindowDays), TradeDate: metric.WorstTradeDate, WindowDays: int(metric.WindowDays)})
		}
	}
	return &PriceSeriesResponse{
		RecommendationEventID: eventID,
		TSCode:                tsCode,
		SecurityName:          securityName,
		RecommendDate:         recommendDate,
		PriceAdjustment:       "EX_RIGHTS_ENTRY_ANCHORED",
		AdjustmentAnchorDate:  anchorDate,
		Items:                 points,
		Markers:               markers,
	}, nil
}

func adjustmentQuotes(quotes []db_model.StockDailyQuote) []evaluation.Quote {
	result := make([]evaluation.Quote, 0, len(quotes))
	for _, quote := range quotes {
		result = append(result, evaluation.Quote{TradeDate: quote.TradeDate, Close: quote.ClosePrice, PreClose: quote.PreClosePrice})
	}
	return result
}

func (s *Service) SecurityRankings(ctx context.Context, filter Filter) (*SecurityRankingResponse, error) {
	return s.securityRankings(ctx, filter, 0, "")
}

func (s *Service) securityRankings(ctx context.Context, filter Filter, exportLimit int, search string) (*SecurityRankingResponse, error) {
	filter = s.normalizeFilter(filter)
	rows, err := s.metricRows(ctx, filter)
	if err != nil {
		return nil, err
	}
	type securityAggregate struct {
		securityMasterID int64
		symbol           string
		name             string
		assetType        string
		market           string
		industry         string
		sectorType       string
		bloggers         map[int64]struct{}
		values           aggregate
	}
	grouped := make(map[string]*securityAggregate)
	for _, row := range rows {
		key := row.TSCode
		if key == "" {
			key = row.Symbol
		}
		entry := grouped[key]
		if entry == nil {
			entry = &securityAggregate{
				securityMasterID: row.SecurityMasterID,
				symbol:           row.Symbol,
				name:             row.SecurityName,
				assetType:        row.AssetType,
				market:           row.Market,
				industry:         row.Industry,
				sectorType:       row.SectorType,
				bloggers:         make(map[int64]struct{}),
			}
			grouped[key] = entry
		}
		entry.bloggers[row.BloggerID] = struct{}{}
		addMetric(&entry.values, row)
	}
	items := make([]SecurityRankingItem, 0, len(grouped))
	for tsCode, entry := range grouped {
		if entry.values.evaluatedCount < filter.MinSampleCount {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(strings.Join([]string{entry.name, tsCode, entry.industry, entry.sectorType}, " ")), strings.ToLower(strings.TrimSpace(search))) {
			continue
		}
		items = append(items, SecurityRankingItem{
			SecurityMasterID:    entry.securityMasterID,
			TSCode:              tsCode,
			Symbol:              entry.symbol,
			SecurityName:        entry.name,
			AssetType:           entry.assetType,
			Market:              entry.market,
			Industry:            entry.industry,
			SectorType:          entry.sectorType,
			RecommendationCount: entry.values.sampleCount,
			BloggerCount:        len(entry.bloggers),
			EvaluatedCount:      entry.values.evaluatedCount,
			PendingCount:        entry.values.pendingCount,
			WinCount:            entry.values.winCount,
			WinRate:             ratio(entry.values.winCount, entry.values.evaluatedCount),
			WinRateInterval:     winRateInterval(entry.values),
			AvgReturnRatio:      average(entry.values.returns),
			MedianReturnRatio:   median(entry.values.returns),
			BestReturnRatio:     maxFloat(entry.values.returns),
			WorstReturnRatio:    minFloat(entry.values.returns),
			BenchmarkStats:      benchmarkStats(entry.values),
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		switch filter.Sort {
		case "avg_return":
			if items[i].AvgReturnRatio != items[j].AvgReturnRatio {
				return items[i].AvgReturnRatio > items[j].AvgReturnRatio
			}
		case "excess_return":
			if left, right := excessSortKey(items[i].BenchmarkStats), excessSortKey(items[j].BenchmarkStats); left != right {
				return left > right
			}
		case "win_rate_lower":
			if left, right := boundSortKey(items[i].WinRateLower), boundSortKey(items[j].WinRateLower); left != right {
				return left > right
			}
		case "sample_count":
			if items[i].EvaluatedCount != items[j].EvaluatedCount {
				return items[i].EvaluatedCount > items[j].EvaluatedCount
			}
		default:
			if items[i].WinRate != items[j].WinRate {
				return items[i].WinRate > items[j].WinRate
			}
		}
		if items[i].EvaluatedCount != items[j].EvaluatedCount {
			return items[i].EvaluatedCount > items[j].EvaluatedCount
		}
		return items[i].TSCode < items[j].TSCode
	})
	if exportLimit > 0 {
		if err := checkPageExportLimit(len(items), exportLimit); err != nil {
			return nil, err
		}
		filter.Limit, filter.Offset = exportLimit, 0
	}
	items = applySecurityRankingLimit(items, filter.Offset, filter.Limit)
	for index := range items {
		items[index].Rank = filter.Offset + index + 1
	}
	return &SecurityRankingResponse{WindowDays: filter.WindowDays, Items: items}, nil
}

func (s *Service) SecuritySummary(ctx context.Context, tsCode string, filter Filter) (*SecurityRankingItem, error) {
	filter.TSCode = strings.ToUpper(strings.TrimSpace(tsCode))
	filter.MinSampleCount = -1
	filter.Limit = 1
	response, err := s.SecurityRankings(ctx, filter)
	if err != nil {
		return nil, err
	}
	if len(response.Items) == 0 {
		return nil, dal.ErrNotFound
	}
	return &response.Items[0], nil
}

func (s *Service) metricRows(ctx context.Context, filter Filter) ([]metricRow, error) {
	var rows []metricRow
	// The LEFT JOIN only adds the source document for article statistics and
	// must not drop any metric from the existing recommendation-level counts.
	tx := s.db.WithContext(ctx).
		Table("recommendation_event_window_metrics AS m").
		Select(`m.recommendation_event_id, COALESCE(re.source_document_id, 0) AS source_document_id,
			m.blogger_id, b.name AS blogger_name, b.institution,
			m.security_master_id, m.ts_code, m.symbol, m.security_name, m.asset_type, m.market, m.industry, m.sector_type,
			m.direction, m.recommend_date, m.window_days, m.status, m.direction_return_ratio,
			m.max_favorable_return_ratio, m.max_adverse_return_ratio, m.max_drawdown_ratio, m.win_flag,
			m.excess_return_ratio, m.benchmark_return_ratio, m.entry_date, m.exit_date`).
		Joins("JOIN bloggers AS b ON b.id = m.blogger_id").
		Joins("LEFT JOIN recommendation_events AS re ON re.id = m.recommendation_event_id")
	tx = applyMetricFilters(tx, filter)
	if filter.PushEligibleOnly {
		var since time.Time
		if filter.DateFrom != nil {
			since = filter.DateFrom.AddDate(0, 0, -1)
		}
		heldOut, err := s.heldOutPoolDocuments(ctx, since)
		if err != nil {
			return nil, err
		}
		tx = excludeHeldOut(tx, heldOut)
	}
	if err := tx.Scan(&rows).Error; err != nil {
		return nil, err
	}
	if err := s.repriceMetricRows(ctx, filter, rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func applyMetricFilters(tx *gorm.DB, filter Filter) *gorm.DB {
	if filter.WindowDays > 0 {
		tx = tx.Where("m.window_days = ?", filter.WindowDays)
	}
	if filter.DateFrom != nil {
		tx = tx.Where("m.recommend_date >= ?", *filter.DateFrom)
	}
	if filter.DateTo != nil {
		tx = tx.Where("m.recommend_date <= ?", *filter.DateTo)
	}
	if filter.Market != "" {
		tx = tx.Where("m.market = ?", strings.ToUpper(filter.Market))
	}
	if filter.AssetType != "" {
		assetType := strings.ToUpper(filter.AssetType)
		if assetType == "A_SHARE" {
			// Metrics copy the security master type STOCK, while recommendation
			// events (and older metrics) say A_SHARE.
			tx = tx.Where("m.asset_type IN ?", []string{"STOCK", "A_SHARE"})
		} else {
			tx = tx.Where("m.asset_type = ?", assetType)
		}
	}
	if filter.Direction != "" {
		tx = tx.Where("m.direction = ?", strings.ToUpper(filter.Direction))
	}
	if filter.Status != "" {
		tx = tx.Where("m.status = ?", strings.ToUpper(filter.Status))
	}
	if filter.BloggerID > 0 {
		tx = tx.Where("m.blogger_id = ?", filter.BloggerID)
	}
	if filter.TSCode != "" {
		tx = tx.Where("m.ts_code = ?", strings.ToUpper(filter.TSCode))
	}
	if filter.Symbol != "" {
		value := strings.ToUpper(filter.Symbol)
		tx = tx.Where("m.symbol = ? OR m.ts_code = ?", value, value)
	}
	// Callers join recommendation_events as re; validateSource checked the key.
	if source, ok := metricSourceByKey(filter.Source); ok {
		if source.manual {
			tx = tx.Where("NOT EXISTS (SELECT 1 FROM external_document_ingestions AS src WHERE src.document_id = re.source_document_id)")
		} else {
			tx = tx.Where("EXISTS (SELECT 1 FROM external_document_ingestions AS src WHERE src.document_id = re.source_document_id AND src.source_type = ?)", int(source.sourceType))
		}
	}
	return tx
}

func applyRecommendationLedgerFilters(tx *gorm.DB, filter Filter, quoteSource string) *gorm.DB {
	if filter.DateFrom != nil {
		tx = tx.Where("re.recommend_date >= ?", *filter.DateFrom)
	}
	if filter.DateTo != nil {
		tx = tx.Where("re.recommend_date <= ?", *filter.DateTo)
	}
	if filter.Market != "" {
		tx = tx.Where("re.market = ?", strings.ToUpper(filter.Market))
	}
	if filter.AssetType != "" {
		tx = tx.Where("re.asset_type = ?", strings.ToUpper(filter.AssetType))
	}
	if filter.Direction != "" {
		tx = tx.Where("re.direction = ?", strings.ToUpper(filter.Direction))
	}
	if filter.BloggerID > 0 {
		tx = tx.Where("re.blogger_id = ?", filter.BloggerID)
	}
	if filter.BloggerName != "" {
		search := "%" + filter.BloggerName + "%"
		tx = tx.Where("b.name LIKE ? OR b.normalized_name LIKE ?", search, search)
	}
	if filter.Status != "" {
		tx = tx.Where(`EXISTS (
			SELECT 1 FROM recommendation_event_window_metrics AS fm
			WHERE fm.recommendation_event_id = re.id AND fm.quote_source = ? AND fm.status = ?
		)`, quoteSource, strings.ToUpper(filter.Status))
	}
	if filter.TSCode != "" {
		tx = tx.Where(`EXISTS (
			SELECT 1 FROM recommendation_event_window_metrics AS fm
			WHERE fm.recommendation_event_id = re.id AND fm.quote_source = ? AND fm.ts_code = ?
		)`, quoteSource, strings.ToUpper(filter.TSCode))
	}
	if filter.Symbol != "" {
		value := strings.ToUpper(filter.Symbol)
		tx = tx.Where(`re.symbol = ? OR EXISTS (
			SELECT 1 FROM recommendation_event_window_metrics AS fm
			WHERE fm.recommendation_event_id = re.id AND fm.quote_source = ?
				AND (fm.symbol = ? OR fm.ts_code = ?)
		)`, value, quoteSource, value, value)
	}
	return tx
}

func (s *Service) normalizeFilter(filter Filter) Filter {
	cfg := s.runtime.Config()
	filter.AssetType = normalizeAssetTypeFilter(filter.AssetType)
	if filter.WindowDays <= 0 {
		filter.WindowDays = 30
		if cfg != nil && cfg.Evaluation.RecommendationPerformance.Ranking.DefaultWindowDays > 0 {
			filter.WindowDays = cfg.Evaluation.RecommendationPerformance.Ranking.DefaultWindowDays
		}
	}
	if filter.MinSampleCount < 0 {
		filter.MinSampleCount = 0
	} else if filter.MinSampleCount == 0 && cfg != nil {
		filter.MinSampleCount = cfg.Evaluation.RecommendationPerformance.Ranking.DefaultMinSampleCount
	}
	if filter.Sort == "" {
		filter.Sort = "win_rate"
		if cfg != nil && cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort != "" {
			filter.Sort = cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort
		}
	}
	return normalizePagination(filter)
}

func normalizeAssetTypeFilter(value string) string {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "STOCK", "ASHARE", "A_SHARE":
		return "A_SHARE"
	case "ETF":
		return "ETF"
	case "SECTOR":
		return "SECTOR"
	case "HK_STOCK", "HK":
		return "HK_STOCK"
	default:
		return strings.ToUpper(strings.TrimSpace(value))
	}
}

func normalizePagination(filter Filter) Filter {
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return filter
}

func addMetric(values *aggregate, row metricRow) {
	values.sampleCount++
	addArticleMetric(values, row)
	switch evaluation.Status(row.Status) {
	case evaluation.StatusReady:
		values.evaluatedCount++
		if row.WinFlag != nil && *row.WinFlag {
			values.winCount++
		}
		if row.DirectionReturnRatio != nil {
			values.returns = append(values.returns, *row.DirectionReturnRatio)
		}
		if row.MaxFavorableReturnRatio != nil {
			values.favorableTotal += *row.MaxFavorableReturnRatio
		}
		if row.MaxAdverseReturnRatio != nil {
			values.adverseTotal += *row.MaxAdverseReturnRatio
		}
		if row.MaxDrawdownRatio != nil {
			values.drawdownTotal += *row.MaxDrawdownRatio
		}
		addExcess(values, row.ExcessReturnRatio, row.BenchmarkReturnRatio)
	case evaluation.StatusPending:
		values.pendingCount++
	default:
		values.incompleteCount++
	}
}

func bloggerRankingItem(bloggerID int64, name string, institution string, values aggregate) BloggerRankingItem {
	articles := articleWinStats(values)
	articleLower, articleUpper := wilsonInterval(articles.ArticleWinCount, articles.EvaluatedArticleCount)
	return BloggerRankingItem{
		BloggerID:                  bloggerID,
		BloggerName:                name,
		Institution:                institution,
		SampleCount:                values.sampleCount,
		EvaluatedCount:             values.evaluatedCount,
		PendingCount:               values.pendingCount,
		IncompleteCount:            values.incompleteCount,
		WinCount:                   values.winCount,
		WinRate:                    ratio(values.winCount, values.evaluatedCount),
		WinRateInterval:            winRateInterval(values),
		ArticleWinStats:            articles,
		ArticleWinRateInterval:     ArticleWinRateInterval{ArticleWinRateLower: articleLower, ArticleWinRateUpper: articleUpper},
		AvgReturnRatio:             average(values.returns),
		MedianReturnRatio:          median(values.returns),
		BestReturnRatio:            maxFloat(values.returns),
		WorstReturnRatio:           minFloat(values.returns),
		AvgMaxFavorableReturnRatio: safeDivide(values.favorableTotal, values.evaluatedCount),
		AvgMaxAdverseReturnRatio:   safeDivide(values.adverseTotal, values.evaluatedCount),
		AvgMaxDrawdownRatio:        safeDivide(values.drawdownTotal, values.evaluatedCount),
		PerformanceScore:           performanceScore(values),
		BenchmarkStats:             benchmarkStats(values),
	}
}

func windowSummary(window int, values aggregate) WindowSummary {
	return WindowSummary{
		WindowDays:                 window,
		SampleCount:                values.sampleCount,
		EvaluatedCount:             values.evaluatedCount,
		PendingCount:               values.pendingCount,
		IncompleteCount:            values.incompleteCount,
		WinCount:                   values.winCount,
		WinRate:                    ratio(values.winCount, values.evaluatedCount),
		WinRateInterval:            winRateInterval(values),
		AvgReturnRatio:             average(values.returns),
		MedianReturnRatio:          median(values.returns),
		BestReturnRatio:            maxFloat(values.returns),
		WorstReturnRatio:           minFloat(values.returns),
		AvgMaxFavorableReturnRatio: safeDivide(values.favorableTotal, values.evaluatedCount),
		AvgMaxAdverseReturnRatio:   safeDivide(values.adverseTotal, values.evaluatedCount),
		AvgMaxDrawdownRatio:        safeDivide(values.drawdownTotal, values.evaluatedCount),
		BenchmarkStats:             benchmarkStats(values),
	}
}

// addExcess counts one READY sample against the benchmark; samples whose
// benchmark window was incomplete carry no excess return and are skipped.
func addExcess(values *aggregate, excess *float64, benchmark *float64) {
	if excess == nil {
		return
	}
	values.excess = append(values.excess, *excess)
	if *excess > 0 {
		values.beatCount++
	}
	if benchmark != nil {
		values.benchmarkReturns = append(values.benchmarkReturns, *benchmark)
	}
}

func winRateInterval(values aggregate) WinRateInterval {
	lower, upper := wilsonInterval(values.winCount, values.evaluatedCount)
	return WinRateInterval{WinRateLower: lower, WinRateUpper: upper}
}

func benchmarkStats(values aggregate) BenchmarkStats {
	n := len(values.excess)
	beatLower, beatUpper := wilsonInterval(values.beatCount, n)
	excessLower, excessUpper := meanInterval(values.excess)
	return BenchmarkStats{
		ExcessSampleCount:       n,
		BeatCount:               values.beatCount,
		BeatRate:                ratio(values.beatCount, n),
		BeatRateLower:           beatLower,
		BeatRateUpper:           beatUpper,
		AvgExcessReturnRatio:    average(values.excess),
		MedianExcessReturnRatio: median(values.excess),
		AvgExcessReturnLower:    excessLower,
		AvgExcessReturnUpper:    excessUpper,
		AvgBenchmarkReturnRatio: average(values.benchmarkReturns),
	}
}

// boundSortKey sorts missing interval bounds after every real one.
func boundSortKey(value *float64) float64 {
	if value == nil {
		return -1
	}
	return *value
}

func excessSortKey(values BenchmarkStats) float64 {
	if values.ExcessSampleCount == 0 {
		return math.Inf(-1)
	}
	return values.AvgExcessReturnRatio
}

func beatRateSortKey(values BenchmarkStats) float64 {
	if values.ExcessSampleCount == 0 {
		return -1
	}
	return values.BeatRate
}

func shrunkExcessSortKey(value *float64) float64 {
	if value == nil {
		return math.Inf(-1)
	}
	return *value
}

// The score is intentionally deterministic and transparent: 60% win rate,
// 30% average directional return normalized to [-10%, +10%], and 10% sample
// reliability saturated at 20 evaluated recommendations.
func performanceScore(values aggregate) float64 {
	winComponent := clamp(ratio(values.winCount, values.evaluatedCount), 0, 1) * 60
	returnComponent := clamp((average(values.returns)+0.1)/0.2, 0, 1) * 30
	reliabilityComponent := clamp(float64(values.evaluatedCount)/20, 0, 1) * 10
	return round(winComponent+returnComponent+reliabilityComponent, 4)
}

func sortBloggerRankings(items []BloggerRankingItem, field string) {
	sort.SliceStable(items, func(i, j int) bool {
		switch field {
		case "avg_return":
			if items[i].AvgReturnRatio != items[j].AvgReturnRatio {
				return items[i].AvgReturnRatio > items[j].AvgReturnRatio
			}
		case "sample_count":
			if items[i].EvaluatedCount != items[j].EvaluatedCount {
				return items[i].EvaluatedCount > items[j].EvaluatedCount
			}
		case "performance_score":
			if items[i].PerformanceScore != items[j].PerformanceScore {
				return items[i].PerformanceScore > items[j].PerformanceScore
			}
		case "win_rate_lower":
			if left, right := boundSortKey(items[i].WinRateLower), boundSortKey(items[j].WinRateLower); left != right {
				return left > right
			}
		case "beat_rate":
			if left, right := beatRateSortKey(items[i].BenchmarkStats), beatRateSortKey(items[j].BenchmarkStats); left != right {
				return left > right
			}
		case "beat_rate_lower":
			if left, right := boundSortKey(items[i].BeatRateLower), boundSortKey(items[j].BeatRateLower); left != right {
				return left > right
			}
		case "excess_return":
			if left, right := excessSortKey(items[i].BenchmarkStats), excessSortKey(items[j].BenchmarkStats); left != right {
				return left > right
			}
		case "article_win_rate":
			if items[i].ArticleWinRate != items[j].ArticleWinRate {
				return items[i].ArticleWinRate > items[j].ArticleWinRate
			}
			if items[i].EvaluatedArticleCount != items[j].EvaluatedArticleCount {
				return items[i].EvaluatedArticleCount > items[j].EvaluatedArticleCount
			}
		case "article_win_rate_lower":
			if left, right := boundSortKey(items[i].ArticleWinRateLower), boundSortKey(items[j].ArticleWinRateLower); left != right {
				return left > right
			}
			if items[i].EvaluatedArticleCount != items[j].EvaluatedArticleCount {
				return items[i].EvaluatedArticleCount > items[j].EvaluatedArticleCount
			}
		case "win_rate_shrunk":
			if items[i].WinRateShrunk != items[j].WinRateShrunk {
				return items[i].WinRateShrunk > items[j].WinRateShrunk
			}
		case "excess_return_shrunk":
			if left, right := shrunkExcessSortKey(items[i].AvgExcessReturnShrunk), shrunkExcessSortKey(items[j].AvgExcessReturnShrunk); left != right {
				return left > right
			}
		default:
			if items[i].WinRate != items[j].WinRate {
				return items[i].WinRate > items[j].WinRate
			}
		}
		if items[i].EvaluatedCount != items[j].EvaluatedCount {
			return items[i].EvaluatedCount > items[j].EvaluatedCount
		}
		return items[i].BloggerID < items[j].BloggerID
	})
}

func configuredWindows(runtime *config.Runtime) []int {
	if runtime != nil {
		if cfg := runtime.Config(); cfg != nil && len(cfg.Evaluation.RecommendationPerformance.Windows) > 0 {
			result := append([]int(nil), cfg.Evaluation.RecommendationPerformance.Windows...)
			sort.Ints(result)
			return result
		}
	}
	return []int{5, 10, 30, 90}
}

func configuredQuoteSource(runtime *config.Runtime) string {
	if runtime != nil {
		if cfg := runtime.Config(); cfg != nil {
			if value := strings.TrimSpace(cfg.Evaluation.RecommendationPerformance.QuoteSource); value != "" {
				return strings.ToUpper(value)
			}
		}
	}
	return "TUSHARE"
}

// configuredHKQuoteSource is the source HK bars are stored under, when HK
// tracking is on. HK metrics still carry configuredQuoteSource.
func configuredHKQuoteSource(runtime *config.Runtime) (string, bool) {
	if runtime == nil {
		return "", false
	}
	cfg := runtime.Config()
	if cfg == nil || !cfg.MarketData.Enabled || !cfg.MarketData.HK.Enabled {
		return "", false
	}
	return strings.ToUpper(strings.TrimSpace(cfg.MarketData.HK.QuoteSource)), true
}

func isHKTSCode(tsCode string) bool {
	return strings.HasSuffix(strings.ToUpper(strings.TrimSpace(tsCode)), ".HK")
}

func mergeRecommendationLedgerMetrics(items []RecommendationLedgerItem, metrics []recommendationLedgerMetricRow, windows []int) {
	metricsByEvent := make(map[int64]map[int]recommendationLedgerMetricRow, len(items))
	for _, metric := range metrics {
		byWindow := metricsByEvent[metric.RecommendationEventID]
		if byWindow == nil {
			byWindow = make(map[int]recommendationLedgerMetricRow, len(windows))
			metricsByEvent[metric.RecommendationEventID] = byWindow
		}
		byWindow[metric.WindowDays] = metric
	}

	for index := range items {
		item := &items[index]
		byWindow := metricsByEvent[item.RecommendationEventID]
		item.Windows = make([]RecommendationWindowReturn, 0, len(windows))
		for _, window := range windows {
			metric, ok := byWindow[window]
			if !ok {
				item.Windows = append(item.Windows, RecommendationWindowReturn{WindowDays: window})
				continue
			}
			if item.TSCode == "" && metric.TSCode != "" {
				item.TSCode = metric.TSCode
			}
			if item.SecurityName == "" && metric.SecurityName != "" {
				item.SecurityName = metric.SecurityName
			}
			if item.AssetType == "" && metric.AssetType != "" {
				item.AssetType = metric.AssetType
			}
			if item.Market == "" && metric.Market != "" {
				item.Market = metric.Market
			}
			if item.SectorType == "" && metric.SectorType != "" {
				item.SectorType = metric.SectorType
			}
			if item.Symbol == "" && metric.Symbol != "" {
				item.Symbol = metric.Symbol
			}
			item.Windows = append(item.Windows, RecommendationWindowReturn{
				WindowDays:    window,
				Status:        metric.Status,
				ReasonCode:    metric.ReasonCode,
				ReasonMessage: metric.ReasonMessage,
				ReturnRatio:   metric.RawReturnRatio,
			})
		}
	}
}

func paginationMetadata(total int64, offset int, limit int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	totalPages := 0
	if total > 0 {
		totalPages = int((total + int64(limit) - 1) / int64(limit))
	}
	return offset/limit + 1, totalPages
}

func applyRankingLimit(items []BloggerRankingItem, offset int, limit int) []BloggerRankingItem {
	if offset >= len(items) {
		return []BloggerRankingItem{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}

func normalizeSearchText(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func applySecurityRankingLimit(items []SecurityRankingItem, offset int, limit int) []SecurityRankingItem {
	if offset >= len(items) {
		return []SecurityRankingItem{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}

func ratio(numerator int, denominator int) float64 {
	return safeDivide(float64(numerator), denominator)
}

func safeDivide(numerator float64, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return round(numerator/float64(denominator), 8)
}

func average(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	total := 0.0
	for _, value := range values {
		total += value
	}
	return round(total/float64(len(values)), 8)
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	copyValues := append([]float64(nil), values...)
	sort.Float64s(copyValues)
	middle := len(copyValues) / 2
	if len(copyValues)%2 == 1 {
		return round(copyValues[middle], 8)
	}
	return round((copyValues[middle-1]+copyValues[middle])/2, 8)
}

func maxFloat(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	result := values[0]
	for _, value := range values[1:] {
		if value > result {
			result = value
		}
	}
	return result
}

func minFloat(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	result := values[0]
	for _, value := range values[1:] {
		if value < result {
			result = value
		}
	}
	return result
}

func clamp(value, lower, upper float64) float64 {
	return math.Max(lower, math.Min(upper, value))
}

func round(value float64, precision int) float64 {
	power := math.Pow10(precision)
	return math.Round(value*power) / power
}

func formatOptionalDate(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format(time.DateOnly)
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}
