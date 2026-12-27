package service

import (
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/evaluation"
	"finance-sys/internal/marketdata"

	"github.com/stretchr/testify/require"
)

func hkRow(values map[string]any) marketdata.ProviderRow {
	return marketdata.ProviderRow{Values: values}
}

func TestHKSecurityMastersFromRowsSkipsRMBCounters(t *testing.T) {
	asOf := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	models := hkSecurityMastersFromRows([]marketdata.ProviderRow{
		hkRow(map[string]any{"ts_code": "00700.HK", "name": "腾讯控股", "fullname": "腾讯控股有限公司", "list_status": "L", "list_date": "20040616"}),
		hkRow(map[string]any{"ts_code": "80700.HK", "name": "腾讯控股-R", "fullname": "腾讯控股有限公司", "list_status": "L"}),
		hkRow(map[string]any{"ts_code": "03690.HK", "name": "美团-W", "fullname": "美团", "list_status": "L"}),
		hkRow(map[string]any{"ts_code": "09999.HK", "name": "网易-SWR", "list_status": "L"}),
	}, asOf)

	require.Len(t, models, 2)
	tencent := models[0]
	require.Equal(t, "00700.HK", tencent.TSCode)
	require.Equal(t, "00700", tencent.Symbol)
	require.Equal(t, "HK", tencent.Market)
	require.Equal(t, "HKEX", tencent.Exchange)
	require.Equal(t, securityAssetTypeHKStock, tencent.AssetType)
	require.Equal(t, SecurityMasterSourceTushareHK, tencent.Source)
	require.True(t, tencent.IsActive)
	require.Equal(t, "03690.HK", models[1].TSCode)
}

func TestHKAliasCandidatesYieldToDomesticNamesAndShareNothing(t *testing.T) {
	hk := func(code string, name string, fullName string) db_model.SecurityMaster {
		return db_model.SecurityMaster{TSCode: code, Name: name, FullName: fullName, AssetType: securityAssetTypeHKStock, IsActive: true}
	}
	models := []db_model.SecurityMaster{
		hk("03690.HK", "美团-W", "美团"),
		hk("01211.HK", "比亚迪股份", "比亚迪股份有限公司"),
		hk("02318.HK", "中国平安", "中国平安保险(集团)股份有限公司"),
		hk("00001.HK", "长和", "长江和记实业有限公司"),
		hk("01111.HK", "示例科技-B", "示例甲"),
		hk("02222.HK", "示例科技-W", "示例乙"),
		hk("00005.HK", "HSBC HOLDINGS", "HSBC Holdings plc"),
	}
	taken := map[string]struct{}{
		securityTermKey("中国平安"):             {},
		securityTermKey("中国平安保险(集团)股份有限公司"): {},
		securityTermKey("比亚迪"):              {},
	}
	aliasesOf := map[string][]string{}
	for _, candidate := range hkAliasCandidates(models, taken) {
		aliasesOf[candidate.TSCode] = append(aliasesOf[candidate.TSCode], candidate.AliasType+":"+candidate.Alias)
	}

	require.ElementsMatch(t, []string{"FULL_NAME:美团", "HK_SHORT_NAME:美团H股", "HK_SHORT_NAME:美团H"}, aliasesOf["03690.HK"])
	require.ElementsMatch(t, []string{"FULL_NAME:比亚迪股份有限公司", "HK_SHORT_NAME:比亚迪股份H股", "HK_SHORT_NAME:比亚迪股份H", "HK_SHORT_NAME:比亚迪H股", "HK_SHORT_NAME:比亚迪H"}, aliasesOf["01211.HK"])
	require.ElementsMatch(t, []string{"HK_SHORT_NAME:中国平安H股", "HK_SHORT_NAME:中国平安H"}, aliasesOf["02318.HK"], "the A-share keeps the shared names")
	for _, alias := range append(aliasesOf["01111.HK"], aliasesOf["02222.HK"]...) {
		require.NotContains(t, alias, ":示例科技", "two HK stocks share the stripped name, so neither takes it")
	}
	require.NotContains(t, aliasesOf["00005.HK"], "HK_SHORT_NAME:HSBC HOLDINGSH股", "H-share forms need a Chinese name")
}

func TestFindEmbeddedHKCode(t *testing.T) {
	cases := []struct {
		raw, symbol, tsCode, residual string
	}{
		{"腾讯控股(00700.HK)", "00700", "00700.HK", "腾讯控股"},
		{"HK00700腾讯", "00700", "00700.HK", "腾讯"},
		{foldSecurityName("腾讯控股（００７００）"), "00700", "", "腾讯控股"},
		{"浦发银行(600000)目标10000", "600000", "", "浦发银行目标10000"},
	}
	for _, tc := range cases {
		code, residual, ok := findEmbeddedSecurityCode(tc.raw)
		require.True(t, ok, tc.raw)
		require.Equal(t, tc.symbol, code.symbol, tc.raw)
		require.Equal(t, tc.tsCode, code.tsCode, tc.raw)
		require.Equal(t, tc.residual, residual, tc.raw)
	}
	for _, raw := range []string{"BK10361", "SZ00700", "00700.SH"} {
		code, _, ok := findEmbeddedSecurityCode(raw)
		require.False(t, ok && code.tsCode != "" && code.tsCode != "00700.HK", raw)
	}
	_, _, ok := findEmbeddedSecurityCode("BK10361")
	require.False(t, ok)
}

func TestPreferDomesticOverHK(t *testing.T) {
	aShare := domain.InstrumentResolutionCandidate{TSCode: "601318.SH", AssetType: domain.AssetTypeAShare}
	hShare := domain.InstrumentResolutionCandidate{TSCode: "02318.HK", AssetType: domain.AssetTypeHKStock}
	other := domain.InstrumentResolutionCandidate{TSCode: "03690.HK", AssetType: domain.AssetTypeHKStock}

	require.Equal(t, []domain.InstrumentResolutionCandidate{aShare}, preferDomesticOverHK([]domain.InstrumentResolutionCandidate{aShare, hShare}))
	require.Equal(t, []domain.InstrumentResolutionCandidate{hShare}, preferDomesticOverHK([]domain.InstrumentResolutionCandidate{hShare}))
	require.Len(t, preferDomesticOverHK([]domain.InstrumentResolutionCandidate{hShare, other}), 2, "two HK stocks stay ambiguous")
}

func TestBuildEvaluationMetricPricesHKOnItsOwnMarket(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	cfg := config.RecommendationPerformanceConfig{QuoteSource: "TUSHARE", BenchmarkTSCode: "510300.SH", CalcVersion: "v1", MinQuoteCoverageRatio: 1}
	security := &db_model.SecurityMaster{ID: 5, TSCode: "00700.HK", Symbol: "00700", Name: "腾讯控股", AssetType: securityAssetTypeHKStock, Market: "HK"}
	event := db_model.RecommendationEvent{ID: 9, Symbol: "00700.HK", AssetType: "HK_STOCK", Market: "HK", Direction: "LONG", RecommendDate: day(1)}
	quotes := []evaluation.Quote{
		{TradeDate: day(1), Open: 100, High: 100, Low: 100, Close: 100, PreClose: 100},
		{TradeDate: day(2), Open: 101, High: 103, Low: 100, Close: 102, PreClose: 100},
		{TradeDate: day(3), Open: 102, High: 106, Low: 101, Close: 105, PreClose: 102},
	}
	benchmark := evaluation.NewSeries([]evaluation.Quote{
		{TradeDate: day(1), Open: 20000, High: 20000, Low: 20000, Close: 20000, PreClose: 20000},
		{TradeDate: day(2), Open: 20000, High: 20200, Low: 19900, Close: 20100, PreClose: 20000},
		{TradeDate: day(3), Open: 20100, High: 20300, Low: 20000, Close: 20200, PreClose: 20100},
	})
	market := &evaluationMarket{quoteSource: "TUSHARE_HK", latestMarketDate: day(3), tradingDates: []time.Time{day(1), day(2), day(3)}, benchmark: benchmark, benchmarkTSCode: "HSI",
		calendarPartial: true, calendarFrom: day(1)}

	metric := buildEvaluationMetric(event, security, 2, 1, cfg, 104, quotes, market, false)
	require.Equal(t, string(evaluation.StatusReady), metric.Status, metric.ReasonMessage)
	require.Equal(t, "TUSHARE", metric.QuoteSource, "statistics select HK metrics with the configured source")
	require.Equal(t, "HSI", metric.BenchmarkTSCode)
	require.NotNil(t, metric.ExcessReturnRatio)
	require.Equal(t, day(2), *metric.EntryDate)

	// Published before the open, it buys that session's open instead.
	sameDay := buildEvaluationMetric(event, security, 2, 1, cfg, 104, quotes, market, true)
	require.Equal(t, day(1), *sameDay.EntryDate)
	require.Equal(t, day(2), *sameDay.ExitDate)
	require.InDelta(t, 0.02, *sameDay.DirectionReturnRatio, 1e-9, "100 at the 12-01 open to 102 at the 12-02 close")

	// A recommendation older than the stored calendar waits for the sync
	// instead of opening its window on the first stored session.
	early := event
	early.RecommendDate = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	waiting := buildEvaluationMetric(early, security, 2, 1, cfg, 104, quotes, market, false)
	require.Equal(t, string(evaluation.StatusPending), waiting.Status)
	require.Equal(t, "QUOTES_NOT_SYNCED", waiting.ReasonCode)
	unsynced := buildEvaluationMetric(event, security, 2, 1, cfg, 104, nil, &evaluationMarket{quoteSource: "TUSHARE_HK", calendarPartial: true}, false)
	require.Equal(t, "QUOTES_NOT_SYNCED", unsynced.ReasonCode)

	off := buildEvaluationMetric(event, security, 2, 1, cfg, 104, nil, &evaluationMarket{unavailable: "market_data.hk is disabled"}, false)
	require.Equal(t, string(evaluation.StatusUnsupported), off.Status)
	require.Equal(t, "MARKET_UNAVAILABLE", off.ReasonCode)
}

func TestHKSyncEndDate(t *testing.T) {
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	now := time.Date(2026, 12, 13, 16, 40, 0, 0, time.UTC) // 00:40 on the 14th in Shanghai
	end, err := hkSyncEndDate("", cfg, now)
	require.NoError(t, err)
	require.Equal(t, "2026-12-13", end.Format(time.DateOnly))
	end, err = hkSyncEndDate("2026-12-11", cfg, now)
	require.NoError(t, err)
	require.Equal(t, "2026-12-11", end.Format(time.DateOnly))
	_, err = hkSyncEndDate("2026-12-15", cfg, now)
	require.Error(t, err)
	_, err = hkSyncEndDate("12/11", cfg, now)
	require.Error(t, err)
}

func TestHKQuotesFromRowsKeepsSourceAndSessionsThroughLimit(t *testing.T) {
	security := db_model.SecurityMaster{ID: 3, TSCode: "00700.HK", Symbol: "00700", Name: "腾讯控股", AssetType: securityAssetTypeHKStock, Market: "HK"}
	quotes, invalid := hkQuotesFromRows(security, []marketdata.ProviderRow{
		hkRow(map[string]any{"ts_code": "00700.HK", "trade_date": "20261210", "open": 600.0, "close": 605.0, "pre_close": 598.0}),
		hkRow(map[string]any{"ts_code": "00700.HK", "trade_date": "20261211", "open": 606.0, "close": 610.0, "pre_close": 605.0}),
		hkRow(map[string]any{"ts_code": "09988.HK", "trade_date": "20261210", "open": 80.0, "close": 81.0}),
		hkRow(map[string]any{"ts_code": "00700.HK"}),
	}, "TUSHARE_HK", 104, time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))

	require.Len(t, quotes, 1, "the session after the limit waits for the benchmark")
	require.Equal(t, "TUSHARE_HK", quotes[0].Source)
	require.Equal(t, 605.0, quotes[0].ClosePrice)
	require.Equal(t, 598.0, quotes[0].PreClosePrice)
	require.Len(t, invalid, 2, "another code and a row without a date are reported")
}

func TestFirstSessionOnOrAfter(t *testing.T) {
	sessions := []time.Time{time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)}
	require.Equal(t, sessions[1], firstSessionOnOrAfter(sessions, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)))
	require.Equal(t, sessions[0], firstSessionOnOrAfter(sessions, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)))
	require.True(t, firstSessionOnOrAfter(sessions, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)).IsZero())
}
