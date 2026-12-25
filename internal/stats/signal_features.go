package stats

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/domain"
	"finance-sys/internal/evaluation"
)

// SignalFeatureAssetTypes are the markets the feature report buckets one at a
// time: each keeps its own benchmark, calendar and turnover units.
var SignalFeatureAssetTypes = []string{"A_SHARE", "ETF", "SECTOR", "HK_STOCK"}

// eventSourceTypeColumn reads the ingestion source of an event's document
// (joined as re); 0 is a manual upload.
const eventSourceTypeColumn = "COALESCE((SELECT MIN(src.source_type) FROM external_document_ingestions AS src WHERE src.document_id = re.source_document_id), 0) AS source_type"

// SignalFeatureFilter picks the recommendations the feature report buckets
// and fixes the spans its features look back over.
type SignalFeatureFilter struct {
	// DateFrom and DateTo bound the recommend dates.
	DateFrom   time.Time
	DateTo     time.Time
	WindowDays int
	// AssetType is one of SignalFeatureAssetTypes.
	AssetType string
	// ConsensusLookbackDays counts a symbol's bloggers as the consensus
	// digest does.
	ConsensusLookbackDays int
	// FirstMentionDays is the span before that look-back in which nobody may
	// have recommended the symbol for it to count as a first mention.
	FirstMentionDays int
	// RankingWindowDays and RankingLookbackDays rate bloggers as the
	// top-blogger digest ranks them.
	RankingWindowDays   int
	RankingLookbackDays int
}

type SignalFeatureReport struct {
	DateFrom              string `json:"date_from"`
	DateTo                string `json:"date_to"`
	WindowDays            int    `json:"window_days"`
	AssetType             string `json:"asset_type"`
	BenchmarkTSCode       string `json:"benchmark_ts_code"`
	ConsensusLookbackDays int    `json:"consensus_lookback_days"`
	FirstMentionDays      int    `json:"first_mention_days"`
	RankingWindowDays     int    `json:"ranking_window_days"`
	RankingLookbackDays   int    `json:"ranking_lookback_days"`
	// SplitDate is the first entry session of the second half; the halves
	// show whether a difference holds over time.
	SplitDate string              `json:"split_date"`
	Overall   SignalFeatureBucket `json:"overall"`
	Features  []SignalFeature     `json:"features"`
}

// SignalFeature is one feature's buckets. Multi features can put a signal in
// several buckets (a symbol recommended through two sources, say).
type SignalFeature struct {
	Key         string                `json:"key"`
	Label       string                `json:"label"`
	Description string                `json:"description"`
	Multi       bool                  `json:"multi"`
	Buckets     []SignalFeatureBucket `json:"buckets"`
}

// SignalFeatureBucket compares one bucket's signals with every signal.
// AvgReturnRatio and AvgExcessReturnRatio pool the bucket's signals, so they
// also reflect which days the bucket happened to fall on. SameDayDiff
// averages, over the entry sessions the bucket has signals on, its mean
// return minus the mean of every signal that session: the gain from picking
// within a day. Signals of one session share the exit and the benchmark, so
// the return difference is also the excess return difference.
type SignalFeatureBucket struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Lower and Upper bound a numeric bucket: Lower <= value < Upper.
	Lower                *float64 `json:"lower,omitempty"`
	Upper                *float64 `json:"upper,omitempty"`
	SignalCount          int      `json:"signal_count"`
	DayCount             int      `json:"day_count"`
	WinCount             int      `json:"win_count"`
	WinRate              *float64 `json:"win_rate"`
	WinRateLower         *float64 `json:"win_rate_lower"`
	WinRateUpper         *float64 `json:"win_rate_upper"`
	AvgReturnRatio       *float64 `json:"avg_return_ratio"`
	AvgExcessReturnRatio *float64 `json:"avg_excess_return_ratio"`
	SameDayDiff          *float64 `json:"same_day_diff"`
	SameDayDiffLower     *float64 `json:"same_day_diff_lower"`
	SameDayDiffUpper     *float64 `json:"same_day_diff_upper"`
	FirstHalfDiff        *float64 `json:"first_half_diff"`
	SecondHalfDiff       *float64 `json:"second_half_diff"`
	// Stable marks a same-day difference whose 95% interval excludes zero,
	// that both halves show with the same sign, over at least
	// signalStableMinSignals signals.
	Stable bool `json:"stable"`
}

// signalStableMinSignals keeps a handful of odd signals (new listings, say)
// from passing as a stable difference.
const signalStableMinSignals = 30

// signalUnit is one symbol bought at one entry session.
type signalUnit struct {
	tsCode string
	entry  time.Time
	// anchor is the latest recommend date of the unit's recommendations.
	anchor     time.Time
	ret        float64
	excess     *float64
	win        bool
	bloggers   map[int64]struct{}
	confidence float64
	sources    map[string]struct{}
	stances    map[string]struct{}
	// participations holds the recommendations' participation types; "" is
	// unlabelled.
	participations map[string]struct{}
	price          signalPriceFeatures
	consensus      int
	firstMention   bool
	// bloggerRecord is the best shrunk win rate among the unit's bloggers;
	// nil when none of them had a closed window yet.
	bloggerRecord *float64
	// industryRank is the heat rank of the unit's industry over the
	// look-back (0: nobody recommended it, or no industry is known). The
	// crowding test also fills industryBloggers and industryHeat, the
	// industry's share against its baseline share (nil for a newcomer or an
	// unknown baseline, which industryBaselineKnown tells apart).
	industryRank          int
	industryBloggers      int
	industryHeat          *float64
	industryBaselineKnown bool
}

type signalUnitKey struct {
	code  string
	entry time.Time
}

type signalFeatureMetricScan struct {
	RecommendationEventID int64
	BloggerID             int64
	TSCode                string
	RecommendDate         time.Time
	EntryDate             *time.Time
	DirectionReturnRatio  *float64
	ExcessReturnRatio     *float64
	WinFlag               *bool
	Confidence            float64
	Thesis                string
	ParticipationType     string
	SourceType            int
}

// signalMention is one long recommendation of a symbol by a blogger.
type signalMention struct {
	TSCode        string
	BloggerID     int64
	RecommendDate time.Time
	// Industry and AssetType come from the security master; empty when the
	// symbol is not in it.
	Industry  string
	AssetType string
}

// signalRecord is one closed window of a blogger's record.
type signalRecord struct {
	BloggerID     int64
	RecommendDate time.Time
	ExitDate      *time.Time
	WinFlag       *bool
}

// SignalFeatures buckets signals by what was known before their entry
// session and compares each bucket's returns over the window with those of
// every signal. A signal is one symbol bought at one entry session: it
// gathers the symbol's long recommendations whose window starts there, so a
// stock several bloggers recommended counts once, as the backtest pool counts
// it.
//
// Bloggers, first mentions and sources come from the recommendations as
// analysed now; only blogger records are cut at the entry, because an outcome
// is unknown before its window closes. A rule built on the report is checked
// point in time by the backtest replay.
func (s *Service) SignalFeatures(ctx context.Context, filter SignalFeatureFilter) (*SignalFeatureReport, error) {
	assetTypes, err := signalFeatureAssetTypes(filter.AssetType)
	if err != nil {
		return nil, err
	}
	switch {
	case filter.WindowDays < 1:
		return nil, fmt.Errorf("%w: window_days must be positive", ErrInvalidFilter)
	case filter.DateTo.Before(filter.DateFrom):
		return nil, fmt.Errorf("%w: date_from must not be after date_to", ErrInvalidFilter)
	case filter.ConsensusLookbackDays < 1 || filter.FirstMentionDays < 1 || filter.RankingWindowDays < 1 || filter.RankingLookbackDays < 1:
		return nil, fmt.Errorf("signal features need positive consensus look-back, first-mention span and ranking window and look-back")
	}
	from, to := dateOnlyUTC(filter.DateFrom), dateOnlyUTC(filter.DateTo)
	report := &SignalFeatureReport{
		DateFrom: from.Format(time.DateOnly), DateTo: to.Format(time.DateOnly), WindowDays: filter.WindowDays, AssetType: strings.ToUpper(filter.AssetType),
		BenchmarkTSCode: s.signalFeatureBenchmark(filter.AssetType), ConsensusLookbackDays: filter.ConsensusLookbackDays, FirstMentionDays: filter.FirstMentionDays,
		RankingWindowDays: filter.RankingWindowDays, RankingLookbackDays: filter.RankingLookbackDays, Features: []SignalFeature{},
	}

	var scans []signalFeatureMetricScan
	err = s.db.WithContext(ctx).
		Table("recommendation_event_window_metrics AS m").
		Select(`m.recommendation_event_id, re.blogger_id, m.ts_code, m.recommend_date, m.entry_date, m.direction_return_ratio,
			m.excess_return_ratio, m.win_flag, re.confidence, SUBSTR(re.thesis, 1, 200) AS thesis, re.participation_type, `+eventSourceTypeColumn).
		Joins("JOIN recommendation_events AS re ON re.id = m.recommendation_event_id").
		Where("m.window_days = ? AND m.direction = ? AND m.status = ?", filter.WindowDays, "LONG", string(evaluation.StatusReady)).
		Where("m.recommend_date >= ? AND m.recommend_date <= ?", from, to).
		Where("m.asset_type IN ?", assetTypes).
		Where("re.status <> ?", "SUPERSEDED").
		Order("m.recommendation_event_id ASC").
		Scan(&scans).Error
	if err != nil {
		return nil, fmt.Errorf("load signal feature metrics: %w", err)
	}
	units := make(map[signalUnitKey]*signalUnit)
	keys := make([]signalUnitKey, 0)
	for _, scan := range scans {
		if scan.EntryDate == nil || scan.DirectionReturnRatio == nil {
			continue
		}
		key := signalUnitKey{code: strings.ToUpper(scan.TSCode), entry: dateOnlyUTC(*scan.EntryDate)}
		unit := units[key]
		if unit == nil {
			// The symbol's windows from one entry share the exit, so the first
			// recommendation's outcome is the signal's.
			unit = &signalUnit{tsCode: key.code, entry: key.entry, ret: *scan.DirectionReturnRatio, excess: scan.ExcessReturnRatio,
				win: scan.WinFlag != nil && *scan.WinFlag, bloggers: map[int64]struct{}{}, sources: map[string]struct{}{}, stances: map[string]struct{}{},
				participations: map[string]struct{}{}}
			units[key] = unit
			keys = append(keys, key)
		}
		if date := dateOnlyUTC(scan.RecommendDate); date.After(unit.anchor) {
			unit.anchor = date
		}
		unit.bloggers[scan.BloggerID] = struct{}{}
		unit.confidence = max(unit.confidence, scan.Confidence)
		unit.sources[signalSourceKey(scan.SourceType)] = struct{}{}
		unit.stances[signalStance(scan.Thesis)] = struct{}{}
		unit.participations[scan.ParticipationType] = struct{}{}
	}
	if len(keys) == 0 {
		report.Overall = SignalFeatureBucket{Key: "all", Label: "全部信号"}
		return report, nil
	}
	sort.Slice(keys, func(i, j int) bool {
		if !keys[i].entry.Equal(keys[j].entry) {
			return keys[i].entry.Before(keys[j].entry)
		}
		return keys[i].code < keys[j].code
	})
	list := make([]*signalUnit, 0, len(keys))
	codes := make([]string, 0)
	seenCodes := map[string]struct{}{}
	firstEntry, lastEntry := keys[0].entry, keys[len(keys)-1].entry
	for _, key := range keys {
		list = append(list, units[key])
		if _, ok := seenCodes[key.code]; !ok {
			seenCodes[key.code] = struct{}{}
			codes = append(codes, key.code)
		}
	}

	var mentions []signalMention
	err = s.db.WithContext(ctx).
		Table("recommendation_events AS re").
		Select("COALESCE(sm.ts_code, re.symbol) AS ts_code, re.blogger_id, re.recommend_date, COALESCE(sm.industry, '') AS industry, COALESCE(sm.asset_type, '') AS asset_type").
		Joins(eventSecurityJoin).
		Where("re.status <> ? AND re.direction = ?", "SUPERSEDED", "LONG").
		Where("re.recommend_date >= ? AND re.recommend_date <= ?", from.AddDate(0, 0, -(filter.ConsensusLookbackDays+filter.FirstMentionDays)), to).
		Scan(&mentions).Error
	if err != nil {
		return nil, fmt.Errorf("load signal feature mentions: %w", err)
	}
	mentionsByCode := make(map[string][]signalMention)
	var stockMentions []sentimentMention
	industries := map[string]string{}
	for _, mention := range mentions {
		code := strings.ToUpper(mention.TSCode)
		mention.RecommendDate = dateOnlyUTC(mention.RecommendDate)
		if mention.AssetType == "STOCK" && mention.Industry != "" {
			stockMentions = append(stockMentions, sentimentMention{RecommendDate: mention.RecommendDate, BloggerID: mention.BloggerID, TSCode: code, Industry: mention.Industry})
			industries[code] = mention.Industry
		}
		if _, ok := seenCodes[code]; ok {
			mentionsByCode[code] = append(mentionsByCode[code], mention)
		}
	}
	crowd := newIndustryCrowd(stockMentions)
	ranksByAnchor := map[time.Time]map[string]int{}

	var records []signalRecord
	err = s.db.WithContext(ctx).
		Table("recommendation_event_window_metrics AS m").
		Select("m.blogger_id, m.recommend_date, m.exit_date, m.win_flag").
		Joins("JOIN recommendation_events AS re ON re.id = m.recommendation_event_id").
		Where("m.window_days = ? AND m.direction = ? AND m.status = ?", filter.RankingWindowDays, "LONG", string(evaluation.StatusReady)).
		Where("m.recommend_date >= ? AND m.recommend_date <= ?", firstEntry.AddDate(0, 0, -filter.RankingLookbackDays), lastEntry).
		Where("re.status <> ?", "SUPERSEDED").
		Scan(&records).Error
	if err != nil {
		return nil, fmt.Errorf("load signal feature blogger records: %w", err)
	}

	tape, err := s.loadSignalTape(ctx, codes, firstEntry.AddDate(0, 0, -signalTapeLeadDays), lastEntry.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}
	ratesByEntry := map[time.Time]map[int64]float64{}
	for _, unit := range list {
		unit.price = tape.before(unit.tsCode, unit.entry)
		unit.consensus, unit.firstMention = mentionFeatures(mentionsByCode[unit.tsCode], unit.anchor, filter.ConsensusLookbackDays, filter.FirstMentionDays)
		if industry, ok := industries[unit.tsCode]; ok {
			ranks, cached := ranksByAnchor[unit.anchor]
			if !cached {
				counts, _ := crowd.over(unit.anchor.AddDate(0, 0, -(filter.ConsensusLookbackDays-1)), unit.anchor)
				ranks = industryRanks(counts)
				ranksByAnchor[unit.anchor] = ranks
			}
			unit.industryRank = ranks[industry]
		}
		rates, ok := ratesByEntry[unit.entry]
		if !ok {
			rates = bloggerRatesAsOf(records, unit.entry, filter.RankingLookbackDays)
			ratesByEntry[unit.entry] = rates
		}
		for bloggerID := range unit.bloggers {
			if rate, ok := rates[bloggerID]; ok && (unit.bloggerRecord == nil || rate > *unit.bloggerRecord) {
				value := rate
				unit.bloggerRecord = &value
			}
		}
	}

	dayMeans := map[time.Time]float64{}
	byDay := map[time.Time][]float64{}
	for _, unit := range list {
		byDay[unit.entry] = append(byDay[unit.entry], unit.ret)
	}
	days := make([]time.Time, 0, len(byDay))
	for day, values := range byDay {
		dayMeans[day] = rawMean(values)
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	split := days[len(days)/2]
	report.SplitDate = split.Format(time.DateOnly)
	report.Overall = signalBucketStats(signalBucketDef{key: "all", label: "全部信号", match: func(*signalUnit) bool { return true }}, list, dayMeans, split)
	report.Overall.SameDayDiff, report.Overall.SameDayDiffLower, report.Overall.SameDayDiffUpper = nil, nil, nil
	report.Overall.FirstHalfDiff, report.Overall.SecondHalfDiff = nil, nil
	for _, feature := range signalFeatureDefs(filter, list) {
		result := SignalFeature{Key: feature.key, Label: feature.label, Description: feature.description, Multi: feature.multi, Buckets: []SignalFeatureBucket{}}
		for _, bucket := range feature.buckets {
			if stats := signalBucketStats(bucket, list, dayMeans, split); stats.SignalCount > 0 {
				result.Buckets = append(result.Buckets, stats)
			}
		}
		report.Features = append(report.Features, result)
	}
	return report, nil
}

func signalFeatureAssetTypes(assetType string) ([]string, error) {
	switch value := strings.ToUpper(strings.TrimSpace(assetType)); value {
	case "A_SHARE":
		// Metrics copy the security master type STOCK; older ones say A_SHARE.
		return []string{"STOCK", "A_SHARE"}, nil
	case "ETF", "SECTOR", "HK_STOCK":
		return []string{value}, nil
	}
	return nil, fmt.Errorf("%w: asset_type must be one of %s", ErrInvalidFilter, strings.Join(SignalFeatureAssetTypes, ", "))
}

// signalFeatureBenchmark is the benchmark the stored excess returns compare with.
func (s *Service) signalFeatureBenchmark(assetType string) string {
	if s.runtime == nil || s.runtime.Config() == nil {
		return ""
	}
	cfg := s.runtime.Config()
	if strings.EqualFold(assetType, "HK_STOCK") {
		return cfg.MarketData.HK.BenchmarkTSCode
	}
	return cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode
}

// mentionFeatures counts the distinct bloggers who recommended the symbol in
// the look-back ending on the anchor day, and tells whether nobody had in the
// first-mention span before that look-back.
func mentionFeatures(mentions []signalMention, anchor time.Time, lookbackDays int, firstMentionDays int) (int, bool) {
	windowFrom := anchor.AddDate(0, 0, -(lookbackDays - 1))
	priorFrom := windowFrom.AddDate(0, 0, -firstMentionDays)
	bloggers := map[int64]struct{}{}
	first := true
	for _, mention := range mentions {
		date := mention.RecommendDate
		switch {
		case !date.Before(windowFrom) && !date.After(anchor):
			bloggers[mention.BloggerID] = struct{}{}
		case !date.Before(priorFrom) && date.Before(windowFrom):
			first = false
		}
	}
	return len(bloggers), first
}

// bloggerRatesAsOf rates each blogger as the morning of the entry would rank
// them: shrunk win rates over the recommendations of the ranking look-back
// whose windows closed before that session.
func bloggerRatesAsOf(records []signalRecord, entry time.Time, lookbackDays int) map[int64]float64 {
	from := entry.AddDate(0, 0, -(lookbackDays - 1))
	type tally struct{ wins, evaluated int }
	tallies := map[int64]*tally{}
	for _, record := range records {
		date := dateOnlyUTC(record.RecommendDate)
		if date.Before(from) || date.After(entry) || record.ExitDate == nil || record.WinFlag == nil || !dateOnlyUTC(*record.ExitDate).Before(entry) {
			continue
		}
		current := tallies[record.BloggerID]
		if current == nil {
			current = &tally{}
			tallies[record.BloggerID] = current
		}
		current.evaluated++
		if *record.WinFlag {
			current.wins++
		}
	}
	bloggerIDs := make([]int64, 0, len(tallies))
	for bloggerID := range tallies {
		bloggerIDs = append(bloggerIDs, bloggerID)
	}
	sort.Slice(bloggerIDs, func(i, j int) bool { return bloggerIDs[i] < bloggerIDs[j] })
	groups := make([]shrinkageGroup, 0, len(bloggerIDs))
	for _, bloggerID := range bloggerIDs {
		groups = append(groups, shrinkageGroup{wins: tallies[bloggerID].wins, evaluated: tallies[bloggerID].evaluated})
	}
	prior := estimateShrinkage(groups)
	rates := make(map[int64]float64, len(bloggerIDs))
	for _, bloggerID := range bloggerIDs {
		rates[bloggerID] = prior.shrunkWinRate(tallies[bloggerID].wins, tallies[bloggerID].evaluated)
	}
	return rates
}

type signalBucketDef struct {
	key          string
	label        string
	lower, upper *float64
	match        func(*signalUnit) bool
}

type signalFeatureDef struct {
	key, label, description string
	multi                   bool
	buckets                 []signalBucketDef
}

func signalFeatureDefs(filter SignalFeatureFilter, units []*signalUnit) []signalFeatureDef {
	price := func(get func(signalPriceFeatures) *float64) func(*signalUnit) *float64 {
		return func(unit *signalUnit) *float64 { return get(unit.price) }
	}
	consensus := func(unit *signalUnit) *float64 {
		value := float64(unit.consensus)
		return &value
	}
	confidence := func(unit *signalUnit) *float64 { return &unit.confidence }
	record := func(unit *signalUnit) *float64 { return unit.bloggerRecord }
	amount := price(func(p signalPriceFeatures) *float64 { return p.AvgAmount })

	amountEdges := quantileEdges(units, amount, 5)
	amountDescription := "按买入前 20 个交易日的平均成交额五等分，近似市值和流动性（库里没有市值）。"
	if assetType := strings.ToUpper(filter.AssetType); (assetType == "A_SHARE" || assetType == "ETF") && len(amountEdges) == 4 {
		// Tushare reports A-share and ETF turnover in thousands of yuan.
		cuts := make([]string, 0, len(amountEdges))
		for _, edge := range amountEdges {
			cuts = append(cuts, fmt.Sprintf("%.1f", edge/1e5))
		}
		amountDescription += "分档线 " + strings.Join(cuts, " / ") + " 亿元。"
	}
	recordEdges := quantileEdges(units, record, 3)
	recordDescription := fmt.Sprintf("推荐它的博主里，近 %d 天的推荐在买入前已出 %d 日结果的收缩胜率最高者；收缩按全体博主估计，样本少的会被拉向平均。", filter.RankingLookbackDays, filter.RankingWindowDays)
	recordBuckets := []signalBucketDef{{key: "none", label: "无记录", match: func(unit *signalUnit) bool { return unit.bloggerRecord == nil }}}
	if len(recordEdges) == 2 {
		recordDescription += fmt.Sprintf("三等分线 %.1f%% / %.1f%%。", recordEdges[0]*100, recordEdges[1]*100)
		ranged := rangeBuckets(recordEdges, []string{"偏低", "居中", "偏高"}, record)
		// rangeBuckets ends with 数据不足, which here is 无记录.
		recordBuckets = append(recordBuckets, ranged[:len(ranged)-1]...)
	} else {
		recordBuckets = append(recordBuckets, signalBucketDef{key: "some", label: "有记录（太少不分档）", match: func(unit *signalUnit) bool { return unit.bloggerRecord != nil }})
	}

	present := map[string]struct{}{}
	for _, unit := range units {
		for key := range unit.sources {
			present[key] = struct{}{}
		}
	}
	ordered := make([]string, 0, len(present))
	for _, source := range metricSources {
		if _, ok := present[source.key]; ok {
			ordered = append(ordered, source.key)
			delete(present, source.key)
		}
	}
	unknown := make([]string, 0, len(present))
	for key := range present {
		unknown = append(unknown, key)
	}
	sort.Strings(unknown)
	sourceBuckets := make([]signalBucketDef, 0, len(ordered)+len(unknown))
	for _, key := range append(ordered, unknown...) {
		key := key
		sourceBuckets = append(sourceBuckets, signalBucketDef{key: key, label: signalSourceLabel(key), match: func(unit *signalUnit) bool {
			_, ok := unit.sources[key]
			return ok
		}})
	}
	participationBuckets := make([]signalBucketDef, 0, len(signalParticipations))
	for _, participation := range signalParticipations {
		value := participation.value
		participationBuckets = append(participationBuckets, signalBucketDef{key: participation.key, label: participation.label, match: func(unit *signalUnit) bool {
			_, ok := unit.participations[value]
			return ok
		}})
	}
	stanceBuckets := make([]signalBucketDef, 0, len(signalStances))
	for _, stance := range signalStances {
		key := stance.key
		stanceBuckets = append(stanceBuckets, signalBucketDef{key: key, label: stance.label, match: func(unit *signalUnit) bool {
			_, ok := unit.stances[key]
			return ok
		}})
	}

	defs := []signalFeatureDef{
		{key: "pre_return_5d", label: "买入前 5 日涨幅", description: "买入前最后 5 个交易日的复权涨幅。",
			buckets: rangeBuckets([]float64{-0.05, 0, 0.05, 0.10, 0.20, 0.35}, []string{"跌超 5%", "跌 0~5%", "涨 0~5%", "涨 5~10%", "涨 10~20%", "涨 20~35%", "涨超 35%"}, price(func(p signalPriceFeatures) *float64 { return p.PreReturn5 }))},
		{key: "pre_return_20d", label: "买入前 20 日涨幅", description: "买入前最后 20 个交易日的复权涨幅。",
			buckets: rangeBuckets([]float64{-0.10, 0, 0.10, 0.25, 0.50}, []string{"跌超 10%", "跌 0~10%", "涨 0~10%", "涨 10~25%", "涨 25~50%", "涨超 50%"}, price(func(p signalPriceFeatures) *float64 { return p.PreReturn20 }))},
		{key: "prev_return", label: "买入前一日涨跌", description: "买入前最后一个交易日的涨跌幅；主板涨停约 10%。",
			buckets: rangeBuckets([]float64{-0.03, 0, 0.03, 0.07, 0.095}, []string{"跌超 3%", "跌 0~3%", "涨 0~3%", "涨 3~7%", "涨 7~9.5%", "涨超 9.5%"}, price(func(p signalPriceFeatures) *float64 { return p.PrevReturn }))},
		{key: "limit_up", label: "买入前一日涨停", description: "买入前最后一个交易日：收盘封住涨停，或盘中摸到涨停、收盘没封住（炸板）。涨停价是昨收 ×（1+涨跌幅限制）四舍五入到分：创业板、科创板 20%，北交所 30%，其余 10%（主板 ST 也是 10%）。新股不设涨跌幅的头几天、当天停牌或缺行情的算无法判断；只对 A 股有意义。",
			buckets: []signalBucketDef{
				{key: "closed", label: "收盘涨停", match: func(unit *signalUnit) bool { return unit.price.LimitUp == LimitUpClosed }},
				{key: "touched", label: "炸板", match: func(unit *signalUnit) bool { return unit.price.LimitUp == LimitUpTouched }},
				{key: "none", label: "未涨停", match: func(unit *signalUnit) bool { return unit.price.LimitUp == LimitUpNone }},
				{key: "unknown", label: "无法判断", match: func(unit *signalUnit) bool { return unit.price.LimitUp == LimitUpUnknown }},
			}},
		{key: "volume_ratio", label: "放量倍数", description: "买入前最后一个交易日的成交额 ÷ 再之前 20 个交易日的平均成交额；低于 1 是缩量，越高越热。",
			buckets: rangeBuckets([]float64{0.8, 1.2, 2, 3}, []string{"低于 0.8 倍", "0.8~1.2 倍", "1.2~2 倍", "2~3 倍", "3 倍以上"}, price(func(p signalPriceFeatures) *float64 { return p.VolumeRatio }))},
		{key: "avg_amount", label: "成交额规模", description: amountDescription,
			buckets: quantileBuckets(amountEdges, []string{"最小 1/5", "第 2 档", "第 3 档", "第 4 档", "最大 1/5"}, amount)},
		{key: "consensus", label: "推荐人数", description: fmt.Sprintf("近 %d 天（截至最近一次推荐）看多它的不同博主数，与多人共识推送同口径。", filter.ConsensusLookbackDays),
			buckets: rangeBuckets([]float64{2, 3, 5, 10, 20}, []string{"1 位", "2 位", "3~4 位", "5~9 位", "10~19 位", "20 位以上"}, consensus)},
		{key: "first_mention", label: "首次提及", description: fmt.Sprintf("这 %d 天之前的 %d 天里没有博主推荐过它。", filter.ConsensusLookbackDays, filter.FirstMentionDays),
			buckets: []signalBucketDef{
				{key: "first", label: "首次提及", match: func(unit *signalUnit) bool { return unit.firstMention }},
				{key: "repeat", label: "此前有人推荐过", match: func(unit *signalUnit) bool { return !unit.firstMention }},
			}},
		{key: "source", label: "来源", description: "推荐来自哪个订阅台；多个来源都推荐时各算一次。", multi: true, buckets: sourceBuckets},
		{key: "industry_heat", label: "所在行业热度", description: fmt.Sprintf("股票所在行业近 %d 天（截至最近一次推荐）看多的不同博主数在全部行业里的名次，与市场情绪页同口径；只对 A 股有意义。", filter.ConsensusLookbackDays),
			buckets: industryRankBuckets("")},
		{key: "confidence", label: "模型置信度", description: "推荐里模型给出的置信度，多条推荐取最高。",
			buckets: rangeBuckets([]float64{0.7, 0.8, 0.9}, []string{"低于 0.7", "0.7~0.8", "0.8~0.9", "0.9 以上"}, confidence)},
		{key: "participation", label: "参与类型", description: "抽取模型按作者的参与方式标注：本人买入、继续持有、明确推荐、观察或附条件、研报及资讯清单。这个字段上线前分析的推荐为未标注；多条推荐类型不同时各算一次。", multi: true, buckets: participationBuckets},
		{key: "stance", label: "论点类型", description: "按论点用词关键字粗分（实际买入、持有、关注等），不是模型判断，会有错分；多条推荐类型不同时各算一次。", multi: true, buckets: stanceBuckets},
		{key: "blogger_record", label: "博主近期胜率", description: recordDescription, buckets: recordBuckets},
	}
	if strings.ToUpper(filter.AssetType) == "A_SHARE" {
		return defs
	}
	// Only A shares carry an industry and a price limit.
	kept := defs[:0]
	for _, def := range defs {
		if def.key != "industry_heat" && def.key != "limit_up" {
			kept = append(kept, def)
		}
	}
	return kept
}

// rangeBuckets splits a numeric feature at the edges: bucket i holds values
// in [edges[i-1], edges[i]), and signals the bars cannot price (new
// listings, long suspensions) go to 数据不足.
func rangeBuckets(edges []float64, labels []string, value func(*signalUnit) *float64) []signalBucketDef {
	buckets := make([]signalBucketDef, 0, len(labels)+1)
	for index, label := range labels {
		var lower, upper *float64
		if index > 0 {
			edge := edges[index-1]
			lower = &edge
		}
		if index < len(edges) {
			edge := edges[index]
			upper = &edge
		}
		buckets = append(buckets, signalBucketDef{key: fmt.Sprintf("b%d", index), label: label, lower: lower, upper: upper, match: func(unit *signalUnit) bool {
			v := value(unit)
			return v != nil && (lower == nil || *v >= *lower) && (upper == nil || *v < *upper)
		}})
	}
	return append(buckets, signalBucketDef{key: "unknown", label: "数据不足", match: func(unit *signalUnit) bool { return value(unit) == nil }})
}

// quantileBuckets is rangeBuckets at data-driven edges; without enough
// values to cut, the known ones stay in one bucket.
func quantileBuckets(edges []float64, labels []string, value func(*signalUnit) *float64) []signalBucketDef {
	if len(edges) != len(labels)-1 {
		return []signalBucketDef{
			{key: "all", label: "太少不分档", match: func(unit *signalUnit) bool { return value(unit) != nil }},
			{key: "unknown", label: "数据不足", match: func(unit *signalUnit) bool { return value(unit) == nil }},
		}
	}
	return rangeBuckets(edges, labels, value)
}

// quantileEdges cuts the known values into parts of equal count by nearest
// rank; nil with fewer values than parts.
func quantileEdges(units []*signalUnit, value func(*signalUnit) *float64, parts int) []float64 {
	values := make([]float64, 0, len(units))
	for _, unit := range units {
		if v := value(unit); v != nil {
			values = append(values, *v)
		}
	}
	if len(values) < parts {
		return nil
	}
	sort.Float64s(values)
	edges := make([]float64, 0, parts-1)
	for part := 1; part < parts; part++ {
		edges = append(edges, values[part*len(values)/parts])
	}
	return edges
}

// signalBucketStats compares the bucket's signals with every signal; the
// halves split the entry sessions at split.
func signalBucketStats(def signalBucketDef, units []*signalUnit, dayMeans map[time.Time]float64, split time.Time) SignalFeatureBucket {
	bucket := SignalFeatureBucket{Key: def.key, Label: def.label, Lower: def.lower, Upper: def.upper}
	var returns, excess []float64
	byDay := map[time.Time][]float64{}
	for _, unit := range units {
		if !def.match(unit) {
			continue
		}
		bucket.SignalCount++
		returns = append(returns, unit.ret)
		if unit.win {
			bucket.WinCount++
		}
		if unit.excess != nil {
			excess = append(excess, *unit.excess)
		}
		byDay[unit.entry] = append(byDay[unit.entry], unit.ret)
	}
	if bucket.SignalCount == 0 {
		return bucket
	}
	winRate, mean := ratio(bucket.WinCount, bucket.SignalCount), average(returns)
	bucket.WinRate, bucket.AvgReturnRatio = &winRate, &mean
	bucket.WinRateLower, bucket.WinRateUpper = wilsonInterval(bucket.WinCount, bucket.SignalCount)
	if len(excess) > 0 {
		value := average(excess)
		bucket.AvgExcessReturnRatio = &value
	}
	days := make([]time.Time, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	bucket.DayCount = len(days)
	diffs := make([]float64, 0, len(days))
	var first, second []float64
	for _, day := range days {
		diff := rawMean(byDay[day]) - dayMeans[day]
		diffs = append(diffs, diff)
		if day.Before(split) {
			first = append(first, diff)
		} else {
			second = append(second, diff)
		}
	}
	bucket.SameDayDiff = roundedPointer(rawMean(diffs))
	bucket.SameDayDiffLower, bucket.SameDayDiffUpper = meanInterval(diffs)
	if len(first) > 0 {
		bucket.FirstHalfDiff = roundedPointer(rawMean(first))
	}
	if len(second) > 0 {
		bucket.SecondHalfDiff = roundedPointer(rawMean(second))
	}
	if bucket.SameDayDiffLower != nil && bucket.FirstHalfDiff != nil && bucket.SecondHalfDiff != nil {
		positive := *bucket.SameDayDiffLower > 0 && *bucket.FirstHalfDiff > 0 && *bucket.SecondHalfDiff > 0
		negative := *bucket.SameDayDiffUpper < 0 && *bucket.FirstHalfDiff < 0 && *bucket.SecondHalfDiff < 0
		bucket.Stable = bucket.SignalCount >= signalStableMinSignals && (positive || negative)
	}
	return bucket
}

// signalParticipations are the participation feature's buckets: key is the
// bucket key, value the stored participation_type.
var signalParticipations = []struct{ key, value, label string }{
	{"BUY", string(domain.ParticipationTypeBuy), "本人买入"},
	{"HOLD", string(domain.ParticipationTypeHold), "继续持有"},
	{"RECOMMEND", string(domain.ParticipationTypeRecommend), "明确推荐"},
	{"WATCH", string(domain.ParticipationTypeWatch), "观察/附条件"},
	{"REPORT", string(domain.ParticipationTypeReport), "研报/资讯清单"},
	{"unlabelled", string(domain.ParticipationTypeUnlabelled), "未标注"},
}

// Thesis stances, in the order signalStance checks them.
const (
	signalStanceBought      = "bought"
	signalStanceHolding     = "holding"
	signalStanceReport      = "report"
	signalStanceConditional = "conditional"
	signalStanceWatch       = "watch"
	signalStanceOther       = "other"
)

var signalStances = []struct{ key, label string }{
	{signalStanceBought, "实盘买入/加仓"},
	{signalStanceHolding, "持有中"},
	{signalStanceReport, "研报转述"},
	{signalStanceConditional, "条件性参与"},
	{signalStanceWatch, "关注/观察"},
	{signalStanceOther, "其他看多"},
}

var (
	signalBoughtWords      = []string{"实际买入", "当日买入", "新进", "建仓", "加仓", "买入了", "已买入", "实盘买入", "上车", "抄底了"}
	signalHoldingNegations = []string{"不持有", "未持有", "没有持有", "并未持有"}
	signalWatchWords       = []string{"关注", "观察", "留意", "跟踪", "备选"}
)

// signalStance sorts a thesis by the stance its wording states. The analysis
// writes theses in a steady register ("实际买入", "继续持有", "属于关注"), so
// keywords bucket them well enough for statistics; it is no model judgement
// and some theses are misfiled.
func signalStance(thesis string) string {
	switch {
	case containsAnyText(thesis, signalBoughtWords):
		return signalStanceBought
	case strings.Contains(thesis, "持有") && !containsAnyText(thesis, signalHoldingNegations):
		return signalStanceHolding
	case strings.Contains(thesis, "研报"):
		return signalStanceReport
	case strings.Contains(strings.ReplaceAll(thesis, "无条件", ""), "条件"):
		return signalStanceConditional
	case containsAnyText(thesis, signalWatchWords):
		return signalStanceWatch
	}
	return signalStanceOther
}

func containsAnyText(text string, words []string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

// signalSourceKey names an ingestion source type by its performance filter
// key; 0 is a manual upload.
func signalSourceKey(sourceType int) string {
	for _, source := range metricSources {
		if (source.manual && sourceType == 0) || (!source.manual && int(source.sourceType) == sourceType) {
			return source.key
		}
	}
	return fmt.Sprintf("source_%d", sourceType)
}

func signalSourceLabel(key string) string {
	if source, ok := metricSourceByKey(key); ok {
		return source.label
	}
	return key
}
