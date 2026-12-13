package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/marketdata"
)

const (
	// hkMaxMarketSessions caps whole-market fetches per run. A longer gap, such
	// as the first run, is filled per stock instead of one call per session.
	hkMaxMarketSessions  = 10
	hkMaxReportedErrors  = 5
	hkBenchmarkAssetType = "INDEX"
)

var (
	hkDailyFields     = []string{"ts_code", "trade_date", "open", "high", "low", "close", "pre_close", "change", "pct_chg", "vol", "amount"}
	hkBenchmarkFields = []string{"ts_code", "trade_date", "open", "high", "low", "close", "pre_close", "change", "pct_chg", "vol", "amount"}
	hkBenchmarkNames  = map[string]string{"HSI": "恒生指数"}
)

type HKDailySyncRequest struct {
	// EndDate is the last day to sync, YYYY-MM-DD. Empty means yesterday in
	// the configured timezone: HK bars are published after the close.
	EndDate string `json:"end_date,omitempty"`
}

type HKDailySyncResponse struct {
	EndDate      string `json:"end_date"`
	TrackedCount int    `json:"tracked_count"`
	// UnknownSymbols are recommended HK symbols missing from the security
	// master, which no quote can be stored for.
	UnknownSymbols  []string `json:"unknown_symbols,omitempty"`
	LatestSession   string   `json:"latest_session,omitempty"`
	MarketSessions  int      `json:"market_sessions"`
	BackfilledCount int      `json:"backfilled_count"`
	UpsertedCount   int      `json:"upserted_count"`
	FailedCount     int      `json:"failed_count"`
	Errors          []string `json:"errors,omitempty"`
}

type hkTrackedStock struct {
	security db_model.SecurityMaster
	// recommended is the stock's first recommendation inside the tracking
	// window; evaluation needs every session from it on.
	recommended time.Time
	// from adds backfill_days before it, but not before the listing day.
	from time.Time
}

// hkSyncRun carries one sync's settings and tallies.
type hkSyncRun struct {
	service       *MarketDataService
	tokens        []config.TushareTokenConfig
	source        string
	configVersion int64
	response      *HKDailySyncResponse
	// attempted and fetchFailures count provider calls; the run fails when
	// every call did.
	attempted     int
	fetchFailures int
}

// SyncHKDaily stores daily bars for every HK stock recommended within
// market_data.hk.track_days, plus the HK benchmark. The benchmark's sessions
// are the HK calendar: bars after its latest session wait for the next run,
// so a stock and the benchmark always enter evaluation together. Sessions
// newer than every stored stock come from whole-market fetches; a stock
// missing the start or the end of its span is fetched on its own. Reruns
// skip what is stored and catch up anything missed.
func (s *MarketDataService) SyncHKDaily(ctx context.Context, request HKDailySyncRequest) (*HKDailySyncResponse, error) {
	cfg, err := s.currentMarketDataConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || !cfg.HK.Enabled {
		return nil, fmt.Errorf("market_data.hk is disabled")
	}
	if s.hkProvider == nil {
		return nil, fmt.Errorf("HK quote provider is not configured")
	}
	tokens := enabledTushareTokens(cfg.Tushare.Tokens)
	if len(tokens) == 0 {
		return nil, fmt.Errorf("no enabled market_data.tushare token")
	}
	end, err := hkSyncEndDate(request.EndDate, s.runtime.Config(), time.Now())
	if err != nil {
		return nil, err
	}
	run := &hkSyncRun{
		service:       s,
		tokens:        tokens,
		source:        strings.ToUpper(strings.TrimSpace(cfg.HK.QuoteSource)),
		configVersion: s.currentConfigVersion(),
		response:      &HKDailySyncResponse{EndDate: end.Format(time.DateOnly)},
	}

	stocks, err := s.trackedHKStocks(ctx, cfg.HK, end, run.response)
	if err != nil {
		return nil, err
	}
	run.response.TrackedCount = len(stocks)
	if len(stocks) == 0 {
		return run.response, nil
	}
	from := stocks[0].from
	for _, stock := range stocks[1:] {
		if stock.from.Before(from) {
			from = stock.from
		}
	}
	// The benchmark starts a week before every tracked stock, whatever
	// backfill_days is: evaluation only prices an HK recommendation once the
	// stored calendar starts on or before its date (no session can be missing
	// after it), and a stock recommended on a weekend still finds the
	// calendar around it.
	from = from.AddDate(0, 0, -7)
	if weekBefore := end.AddDate(0, 0, -7); from.After(weekBefore) {
		from = weekBefore
	}
	sessions, err := run.syncBenchmark(ctx, cfg.HK.BenchmarkTSCode, from, end)
	if err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, fmt.Errorf("benchmark %s has no session from %s to %s", cfg.HK.BenchmarkTSCode, from.Format(time.DateOnly), end.Format(time.DateOnly))
	}
	run.response.LatestSession = sessions[len(sessions)-1].Format(time.DateOnly)
	if err := run.syncMarketSessions(ctx, stocks, sessions); err != nil {
		return nil, err
	}
	if err := run.syncStockGaps(ctx, stocks, sessions); err != nil {
		return nil, err
	}
	if run.attempted > 0 && run.fetchFailures == run.attempted {
		return nil, fmt.Errorf("every HK quote fetch failed: %s", strings.Join(run.response.Errors, "; "))
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "HK daily sync finished", "end_date", run.response.EndDate, "tracked", run.response.TrackedCount,
			"latest_session", run.response.LatestSession, "market_sessions", run.response.MarketSessions, "backfilled", run.response.BackfilledCount,
			"upserted", run.response.UpsertedCount, "failed", run.response.FailedCount)
	}
	return run.response, nil
}

func hkSyncEndDate(raw string, cfg *config.Config, now time.Time) (time.Time, error) {
	location := time.Local
	if cfg != nil && strings.TrimSpace(cfg.Meta.Timezone) != "" {
		loaded, err := time.LoadLocation(cfg.Meta.Timezone)
		if err != nil {
			return time.Time{}, fmt.Errorf("load timezone %q: %w", cfg.Meta.Timezone, err)
		}
		location = loaded
	}
	today := dateOnlyUTC(now.In(location))
	if strings.TrimSpace(raw) == "" {
		return today.AddDate(0, 0, -1), nil
	}
	parsed, err := time.Parse(time.DateOnly, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid end_date %q, expected YYYY-MM-DD", raw)
	}
	if parsed.After(today) {
		return time.Time{}, fmt.Errorf("end_date %s is in the future", raw)
	}
	return dateOnlyUTC(parsed), nil
}

// trackedHKStocks lists the HK stocks with a recommendation within track_days
// of end, each from backfill_days before its first such recommendation (or
// its listing day, when later).
func (s *MarketDataService) trackedHKStocks(ctx context.Context, cfg config.HKMarketDataConfig, end time.Time, response *HKDailySyncResponse) ([]hkTrackedStock, error) {
	tracked, err := dal.RecommendationEvents.QueryTrackedSymbols(ctx, s.db, string(domain.AssetTypeHKStock), end.AddDate(0, 0, -cfg.TrackDays))
	if err != nil {
		return nil, fmt.Errorf("list recommended HK stocks: %w", err)
	}
	codes := make([]string, 0, len(tracked))
	for _, item := range tracked {
		codes = append(codes, strings.ToUpper(strings.TrimSpace(item.Symbol)))
	}
	securities, err := dal.SecurityMasters.QueryByTSCodes(ctx, s.db, codes)
	if err != nil {
		return nil, fmt.Errorf("load recommended HK stocks: %w", err)
	}
	byCode := make(map[string]db_model.SecurityMaster, len(securities))
	for _, security := range securities {
		byCode[security.TSCode] = security
	}
	stocks := make([]hkTrackedStock, 0, len(tracked))
	for index, item := range tracked {
		security, ok := byCode[codes[index]]
		if !ok || security.AssetType != securityAssetTypeHKStock {
			response.UnknownSymbols = append(response.UnknownSymbols, codes[index])
			continue
		}
		recommended := dateOnlyUTC(item.FirstRecommendDate)
		from := recommended.AddDate(0, 0, -cfg.BackfillDays)
		if security.ListDate != nil && security.ListDate.After(from) {
			from = dateOnlyUTC(*security.ListDate)
		}
		stocks = append(stocks, hkTrackedStock{security: security, recommended: recommended, from: from})
	}
	return stocks, nil
}

// syncBenchmark stores the benchmark bars from..end that are not stored yet
// and returns its sessions in that range.
func (r *hkSyncRun) syncBenchmark(ctx context.Context, tsCode string, from time.Time, end time.Time) ([]time.Time, error) {
	benchmark, err := r.service.hkBenchmarkSecurity(ctx, tsCode)
	if err != nil {
		return nil, err
	}
	bounds, err := dal.StockDailyQuotes.QueryDateBounds(ctx, r.service.db, []string{benchmark.TSCode}, r.source)
	if err != nil {
		return nil, fmt.Errorf("load stored benchmark sessions: %w", err)
	}
	fetchFrom := from
	if stored, ok := bounds[benchmark.TSCode]; ok && !stored.FirstDate.After(from) {
		fetchFrom = dateOnlyUTC(stored.LastDate).AddDate(0, 0, 1)
	}
	if !fetchFrom.After(end) {
		rows, _, err := fetchSecurityMasterRowsWithTokens(ctx, r.tokens, func(ctx context.Context, token string) ([]marketdata.ProviderRow, error) {
			return r.service.hkProvider.FetchIndexGlobal(ctx, token, benchmark.TSCode, fetchFrom, end, hkBenchmarkFields)
		})
		if err != nil {
			return nil, fmt.Errorf("fetch index_global %s: %w", benchmark.TSCode, err)
		}
		quotes, invalid := hkQuotesFromRows(*benchmark, rows, r.source, r.configVersion, end)
		if len(invalid) > 0 {
			return nil, fmt.Errorf("index_global %s returned invalid rows: %s", benchmark.TSCode, strings.Join(invalid, "; "))
		}
		if err := r.upsert(ctx, quotes); err != nil {
			return nil, err
		}
	}
	bars, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, r.service.db, benchmark.TSCode, r.source, from, end)
	if err != nil {
		return nil, fmt.Errorf("load benchmark sessions: %w", err)
	}
	sessions := make([]time.Time, 0, len(bars))
	for _, bar := range bars {
		sessions = append(sessions, dateOnlyUTC(bar.TradeDate))
	}
	return sessions, nil
}

// syncMarketSessions fetches the whole market for each session newer than
// every stored stock bar, when there are few enough of them.
func (r *hkSyncRun) syncMarketSessions(ctx context.Context, stocks []hkTrackedStock, sessions []time.Time) error {
	bounds, err := r.stockBounds(ctx, stocks)
	if err != nil {
		return err
	}
	var latest time.Time
	for _, stored := range bounds {
		if stored.LastDate.After(latest) {
			latest = dateOnlyUTC(stored.LastDate)
		}
	}
	if latest.IsZero() {
		return nil
	}
	pending := make([]time.Time, 0, hkMaxMarketSessions)
	for _, session := range sessions {
		if session.After(latest) {
			pending = append(pending, session)
		}
	}
	if len(pending) == 0 || len(pending) > hkMaxMarketSessions {
		return nil
	}
	byCode := make(map[string]db_model.SecurityMaster, len(stocks))
	for _, stock := range stocks {
		byCode[stock.security.TSCode] = stock.security
	}
	for _, session := range pending {
		r.attempted++
		rows, _, err := fetchSecurityMasterRowsWithTokens(ctx, r.tokens, func(ctx context.Context, token string) ([]marketdata.ProviderRow, error) {
			return r.service.hkProvider.FetchHKDailyByDate(ctx, token, session, hkDailyFields)
		})
		if err != nil {
			r.fetchFailed(fmt.Sprintf("hk_daily %s: %v", session.Format(time.DateOnly), err))
			continue
		}
		var quotes []db_model.StockDailyQuote
		for _, row := range rows {
			security, ok := byCode[strings.ToUpper(providerString(row, "ts_code"))]
			if !ok {
				continue
			}
			if providerString(row, "trade_date") != session.Format("20060102") {
				r.fail(fmt.Sprintf("hk_daily %s returned %s for %s", session.Format(time.DateOnly), providerString(row, "trade_date"), security.TSCode))
				continue
			}
			converted, invalid := hkQuotesFromRows(security, []marketdata.ProviderRow{row}, r.source, r.configVersion, session)
			if len(invalid) > 0 {
				r.fail(fmt.Sprintf("hk_daily %s: %s", session.Format(time.DateOnly), invalid[0]))
				continue
			}
			quotes = append(quotes, converted...)
		}
		if err := r.upsert(ctx, quotes); err != nil {
			return err
		}
		r.response.MarketSessions++
	}
	return nil
}

// syncStockGaps fetches each stock without a bar on its first recommended
// session, or missing sessions after its last stored bar. A suspended stock is
// asked again on every run; the provider simply returns nothing for it.
func (r *hkSyncRun) syncStockGaps(ctx context.Context, stocks []hkTrackedStock, sessions []time.Time) error {
	bounds, err := r.stockBounds(ctx, stocks)
	if err != nil {
		return err
	}
	last := sessions[len(sessions)-1]
	for _, stock := range stocks {
		var fetchFrom time.Time
		stored, ok := bounds[stock.security.TSCode]
		need := firstSessionOnOrAfter(sessions, stock.recommended)
		switch {
		case !ok, !need.IsZero() && dateOnlyUTC(stored.FirstDate).After(need):
			fetchFrom = stock.from
		case dateOnlyUTC(stored.LastDate).Before(last):
			fetchFrom = dateOnlyUTC(stored.LastDate).AddDate(0, 0, 1)
		}
		if fetchFrom.IsZero() || fetchFrom.After(last) {
			continue
		}
		r.attempted++
		code := stock.security.TSCode
		rows, _, err := fetchSecurityMasterRowsWithTokens(ctx, r.tokens, func(ctx context.Context, token string) ([]marketdata.ProviderRow, error) {
			return r.service.hkProvider.FetchHKDailyRange(ctx, token, code, fetchFrom, last, hkDailyFields)
		})
		if err != nil {
			r.fetchFailed(fmt.Sprintf("hk_daily %s: %v", code, err))
			continue
		}
		quotes, invalid := hkQuotesFromRows(stock.security, rows, r.source, r.configVersion, last)
		if len(invalid) > 0 {
			r.fail(fmt.Sprintf("hk_daily %s: %s", code, invalid[0]))
		}
		if err := r.upsert(ctx, quotes); err != nil {
			return err
		}
		r.response.BackfilledCount++
	}
	return nil
}

func (r *hkSyncRun) stockBounds(ctx context.Context, stocks []hkTrackedStock) (map[string]dal.QuoteDateBounds, error) {
	codes := make([]string, 0, len(stocks))
	for _, stock := range stocks {
		codes = append(codes, stock.security.TSCode)
	}
	bounds, err := dal.StockDailyQuotes.QueryDateBounds(ctx, r.service.db, codes, r.source)
	if err != nil {
		return nil, fmt.Errorf("load stored HK sessions: %w", err)
	}
	return bounds, nil
}

func (r *hkSyncRun) upsert(ctx context.Context, quotes []db_model.StockDailyQuote) error {
	if len(quotes) == 0 {
		return nil
	}
	sort.Slice(quotes, func(i, j int) bool {
		if quotes[i].TSCode != quotes[j].TSCode {
			return quotes[i].TSCode < quotes[j].TSCode
		}
		return quotes[i].TradeDate.Before(quotes[j].TradeDate)
	})
	if err := retryRetryableDBError(ctx, 20, r.service.logger, func() error {
		return dal.StockDailyQuotes.UpsertBatch(ctx, r.service.db, quotes)
	}); err != nil {
		return fmt.Errorf("store HK quotes: %w", err)
	}
	r.response.UpsertedCount += len(quotes)
	return nil
}

func (r *hkSyncRun) fail(message string) {
	r.response.FailedCount++
	if len(r.response.Errors) < hkMaxReportedErrors {
		r.response.Errors = append(r.response.Errors, truncateRunes(message, 300))
	}
}

func (r *hkSyncRun) fetchFailed(message string) {
	r.fetchFailures++
	r.fail(message)
}

// hkQuotesFromRows converts provider rows of one security, keeping sessions
// up to through. Rows that do not carry the security's code and a date are
// reported instead.
func hkQuotesFromRows(security db_model.SecurityMaster, rows []marketdata.ProviderRow, source string, configVersion int64, through time.Time) ([]db_model.StockDailyQuote, []string) {
	quotes := make([]db_model.StockDailyQuote, 0, len(rows))
	var invalid []string
	for _, row := range rows {
		tradeDate := parseProviderDate(providerString(row, "trade_date"))
		if tradeDate == nil {
			invalid = append(invalid, fmt.Sprintf("%s row without a trade_date", security.TSCode))
			continue
		}
		if tradeDate.After(through) {
			continue
		}
		quote, err := stockDailyQuoteFromProviderRow(security, *tradeDate, row, configVersion)
		if err != nil {
			invalid = append(invalid, err.Error())
			continue
		}
		quote.Source = source
		quotes = append(quotes, *quote)
	}
	return quotes, invalid
}

func firstSessionOnOrAfter(sessions []time.Time, day time.Time) time.Time {
	index := sort.Search(len(sessions), func(i int) bool { return !sessions[i].Before(day) })
	if index == len(sessions) {
		return time.Time{}
	}
	return sessions[index]
}

// hkBenchmarkSecurity keeps a security master row for the benchmark index so
// its bars have an owner. The row stays inactive: no name ever resolves to it.
func (s *MarketDataService) hkBenchmarkSecurity(ctx context.Context, tsCode string) (*db_model.SecurityMaster, error) {
	tsCode = strings.ToUpper(strings.TrimSpace(tsCode))
	name := hkBenchmarkNames[tsCode]
	if name == "" {
		name = tsCode
	}
	model := db_model.SecurityMaster{
		TSCode: tsCode, Symbol: tsCode, Name: name, FullName: name, Exchange: "HKEX", Market: string(domain.MarketHK),
		AssetType: hkBenchmarkAssetType, ListStatus: "L", IsActive: false, Source: SecurityMasterSourceTushareHK, RawJSON: []byte("{}"),
	}
	if err := dal.SecurityMasters.UpsertBatch(ctx, s.db, []db_model.SecurityMaster{model}, 1); err != nil {
		return nil, fmt.Errorf("store HK benchmark %s: %w", tsCode, err)
	}
	stored, err := dal.SecurityMasters.QueryByTSCode(ctx, s.db, tsCode)
	if err != nil {
		return nil, fmt.Errorf("load HK benchmark %s: %w", tsCode, err)
	}
	return stored, nil
}
