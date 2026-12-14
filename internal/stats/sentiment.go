package stats

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The sentiment board reads every blogger's long A-share recommendations as
// one crowd: which industries it piles into, how that compares with its own
// recent past, and whether the crowded industries then beat or trail the
// rest of the market. An industry is the security master's industry of each
// stock; boards named directly are listed by name, since their constituents
// are not stored.

const (
	// sentimentMinBloggers: a look-back or baseline with fewer active
	// bloggers cannot tell a crowd from noise.
	sentimentMinBloggers = 20
	// sentimentTimelineDays is how far back the daily crowd series reaches.
	sentimentTimelineDays = 30
	sentimentTopStocks    = 30
	sentimentTopSectors   = 15
	// sentimentIndustryTopStocks are the most recommended stocks shown per
	// industry.
	sentimentIndustryTopStocks = 3
	// sentimentConcentrationTop is how many industries the concentration
	// measure adds up.
	sentimentConcentrationTop = 5
	// An industry return needs this many priced constituents every session.
	// Stocks listed less than sentimentListingDays before the span are left
	// out, so first-day pops do not stand in for their industry.
	sentimentMinConstituents = 5
	sentimentListingDays     = 60
	// sentimentPreReturnSessions is the run-up shown beside each industry.
	sentimentPreReturnSessions = 5
	// sentimentUnlabelled keys recommendations without a participation type.
	sentimentUnlabelled = "unlabelled"
)

// SentimentFilter fixes the day the board describes and the spans it counts.
type SentimentFilter struct {
	// Date is the last recommend date of the look-back.
	Date time.Time
	// LookbackDays are the calendar days ending on Date the crowd is counted
	// over; BaselineDays the calendar days just before them it is compared
	// with.
	LookbackDays int
	BaselineDays int
}

type SentimentReport struct {
	Date         string `json:"date"`
	LookbackDays int    `json:"lookback_days"`
	BaselineDays int    `json:"baseline_days"`
	WindowFrom   string `json:"window_from"`
	BaselineFrom string `json:"baseline_from"`
	BaselineTo   string `json:"baseline_to"`
	// ActiveBloggers recommended at least one A-share long in the look-back;
	// BaselineBloggers is the mean over the baseline's look-back windows.
	ActiveBloggers   int `json:"active_bloggers"`
	BaselineBloggers int `json:"baseline_bloggers"`
	// Pairs counts the distinct blogger-stock recommendations of the
	// look-back; Concentration is the share of them in the five industries
	// with the most.
	Pairs                 int                 `json:"pairs"`
	Concentration         *float64            `json:"concentration"`
	BaselineConcentration *float64            `json:"baseline_concentration"`
	Industries            []SentimentIndustry `json:"industries"`
	Stocks                []SentimentStock    `json:"stocks"`
	Sectors               []SentimentSector   `json:"sectors"`
	Timeline              []SentimentDay      `json:"timeline"`
}

type SentimentIndustry struct {
	Industry string `json:"industry"`
	Rank     int    `json:"rank"`
	Bloggers int    `json:"bloggers"`
	// Share is the fraction of active bloggers long on the industry's stocks.
	// BaselineShare averages that fraction over the look-back windows ending
	// on each baseline day; nil when none had enough active bloggers.
	// HeatRatio (share over baseline share) is also nil when the industry was
	// not recommended in the baseline at all.
	Share         float64             `json:"share"`
	BaselineShare *float64            `json:"baseline_share"`
	HeatRatio     *float64            `json:"heat_ratio"`
	StockCount    int                 `json:"stock_count"`
	TopStocks     []SentimentStockRef `json:"top_stocks"`
	// PreReturn5D is the industry's equal-weight return over the last five
	// sessions up to the date.
	PreReturn5D *float64 `json:"pre_return_5d"`
}

type SentimentStockRef struct {
	TSCode   string `json:"ts_code"`
	Name     string `json:"name"`
	Bloggers int    `json:"bloggers"`
}

type SentimentStock struct {
	TSCode           string   `json:"ts_code"`
	Name             string   `json:"name"`
	Industry         string   `json:"industry"`
	Bloggers         int      `json:"bloggers"`
	BaselineBloggers int      `json:"baseline_bloggers"`
	Sources          []string `json:"sources"`
	// Participation counts the bloggers by participation type, unlabelled
	// ones under "unlabelled".
	Participation map[string]int `json:"participation"`
	PreReturn5D   *float64       `json:"pre_return_5d"`
	VolumeRatio   *float64       `json:"volume_ratio"`
}

// SentimentSector is a board the bloggers named themselves.
type SentimentSector struct {
	TSCode           string `json:"ts_code"`
	Name             string `json:"name"`
	SectorType       string `json:"sector_type"`
	Bloggers         int    `json:"bloggers"`
	BaselineBloggers int    `json:"baseline_bloggers"`
}

// SentimentDay is one recommend date of the crowd, not a look-back window.
type SentimentDay struct {
	Date          string   `json:"date"`
	Bloggers      int      `json:"bloggers"`
	Pairs         int      `json:"pairs"`
	Concentration *float64 `json:"concentration"`
}

// sentimentMention is one long recommendation of a stock or board.
type sentimentMention struct {
	RecommendDate     time.Time
	BloggerID         int64
	TSCode            string
	Name              string
	Industry          string
	SectorType        string
	ParticipationType string
	SourceType        int
}

// loadCrowdMentions reads the long recommendations of one asset type dated
// from..to; stocks without an industry are left out.
func (s *Service) loadCrowdMentions(ctx context.Context, from time.Time, to time.Time, assetType string, withSources bool) ([]sentimentMention, error) {
	var mentions []sentimentMention
	if to.Before(from) {
		return mentions, nil
	}
	columns := "re.recommend_date, re.blogger_id, sm.ts_code, sm.name, sm.industry, sm.sector_type, re.participation_type"
	if withSources {
		columns += ", " + eventSourceTypeColumn
	}
	query := s.db.WithContext(ctx).
		Table("recommendation_events AS re").
		Select(columns).
		Joins(eventSecurityInnerJoin).
		Where("sm.asset_type = ?", assetType).
		Where("re.status <> ? AND re.direction = ?", "SUPERSEDED", "LONG").
		Where("re.recommend_date >= ? AND re.recommend_date <= ?", from, to)
	if assetType == "STOCK" {
		query = query.Where("sm.industry <> ''")
	}
	if err := query.Scan(&mentions).Error; err != nil {
		return nil, fmt.Errorf("load %s crowd mentions: %w", strings.ToLower(assetType), err)
	}
	for index := range mentions {
		mentions[index].RecommendDate = dateOnlyUTC(mentions[index].RecommendDate)
		mentions[index].TSCode = strings.ToUpper(mentions[index].TSCode)
	}
	return mentions, nil
}

// industryCrowd holds, per recommend date, the distinct bloggers long on each
// industry's stocks and every blogger long on any of them.
type industryCrowd struct {
	byDay  map[time.Time]map[string]map[int64]struct{}
	active map[time.Time]map[int64]struct{}
}

func newIndustryCrowd(mentions []sentimentMention) *industryCrowd {
	crowd := &industryCrowd{byDay: map[time.Time]map[string]map[int64]struct{}{}, active: map[time.Time]map[int64]struct{}{}}
	for _, mention := range mentions {
		industries := crowd.byDay[mention.RecommendDate]
		if industries == nil {
			industries = map[string]map[int64]struct{}{}
			crowd.byDay[mention.RecommendDate] = industries
			crowd.active[mention.RecommendDate] = map[int64]struct{}{}
		}
		bloggers := industries[mention.Industry]
		if bloggers == nil {
			bloggers = map[int64]struct{}{}
			industries[mention.Industry] = bloggers
		}
		bloggers[mention.BloggerID] = struct{}{}
		crowd.active[mention.RecommendDate][mention.BloggerID] = struct{}{}
	}
	return crowd
}

// over counts, across the days from..to, each industry's distinct bloggers
// and every distinct active blogger.
func (c *industryCrowd) over(from time.Time, to time.Time) (map[string]int, int) {
	industries := map[string]map[int64]struct{}{}
	active := map[int64]struct{}{}
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		for industry, bloggers := range c.byDay[day] {
			union := industries[industry]
			if union == nil {
				union = map[int64]struct{}{}
				industries[industry] = union
			}
			for blogger := range bloggers {
				union[blogger] = struct{}{}
			}
		}
		for blogger := range c.active[day] {
			active[blogger] = struct{}{}
		}
	}
	counts := make(map[string]int, len(industries))
	for industry, bloggers := range industries {
		counts[industry] = len(bloggers)
	}
	return counts, len(active)
}

// industryRanks orders the recommended industries by bloggers, most first;
// ties go by name so the order is stable.
func industryRanks(counts map[string]int) map[string]int {
	names := make([]string, 0, len(counts))
	for name, count := range counts {
		if count > 0 {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	ranks := make(map[string]int, len(names))
	for index, name := range names {
		ranks[name] = index + 1
	}
	return ranks
}

// crowdWindow is one look-back window: each industry's distinct bloggers and
// all active bloggers.
type crowdWindow struct {
	counts map[string]int
	active int
}

// crowdWindows serves the look-back windows of one length by their last day.
type crowdWindows struct {
	crowd    *industryCrowd
	lookback int
	cache    map[time.Time]crowdWindow
}

func newCrowdWindows(crowd *industryCrowd, lookback int) *crowdWindows {
	return &crowdWindows{crowd: crowd, lookback: lookback, cache: map[time.Time]crowdWindow{}}
}

func (w *crowdWindows) at(end time.Time) crowdWindow {
	if window, ok := w.cache[end]; ok {
		return window
	}
	counts, active := w.crowd.over(end.AddDate(0, 0, -(w.lookback-1)), end)
	window := crowdWindow{counts: counts, active: active}
	w.cache[end] = window
	return window
}

// baseline averages each industry's share of active bloggers over the
// windows ending on each day from..to, so it compares with one window of the
// same length; windows with too few active bloggers are skipped. Industries
// absent from the map had no blogger; false means no window counted.
func (w *crowdWindows) baseline(from time.Time, to time.Time) (map[string]float64, float64, bool) {
	sums := map[string]float64{}
	windows, active := 0, 0
	for end := from; !end.After(to); end = end.AddDate(0, 0, 1) {
		window := w.at(end)
		if window.active < sentimentMinBloggers {
			continue
		}
		windows++
		active += window.active
		for industry, count := range window.counts {
			sums[industry] += float64(count) / float64(window.active)
		}
	}
	if windows == 0 {
		return nil, 0, false
	}
	for industry := range sums {
		sums[industry] /= float64(windows)
	}
	return sums, float64(active) / float64(windows), true
}

// heatRatio compares a share with its baseline share; nil when the baseline
// is unknown or zero (a newcomer).
func heatRatio(share float64, baseline float64, known bool) *float64 {
	if !known || baseline <= 0 {
		return nil
	}
	return roundedPointer(share / baseline)
}

// concentration is the share of all counts held by the top few.
func concentration(counts map[string]int) *float64 {
	values := make([]int, 0, len(counts))
	total := 0
	for _, count := range counts {
		values = append(values, count)
		total += count
	}
	if total == 0 {
		return nil
	}
	sort.Sort(sort.Reverse(sort.IntSlice(values)))
	top := 0
	for index := 0; index < len(values) && index < sentimentConcentrationTop; index++ {
		top += values[index]
	}
	return roundedPointer(float64(top) / float64(total))
}

// industrySession is one industry's equal-weight returns on one session: open
// to close, and close over the ex-rights reference close.
type industrySession struct {
	Industry   string
	TradeDate  time.Time
	OpenClose  float64
	CloseClose float64
	Stocks     int
}

// loadIndustrySessions averages each industry's stocks session by session,
// and lists the sessions in date order.
func (s *Service) loadIndustrySessions(ctx context.Context, from time.Time, to time.Time) (map[string]map[time.Time]industrySession, []time.Time, error) {
	var rows []industrySession
	err := s.db.WithContext(ctx).
		Table("stock_daily_quotes AS q").
		Select(`sm.industry, q.trade_date, AVG(q.close_price / q.open_price - 1) AS open_close,
			AVG(q.close_price / q.pre_close_price - 1) AS close_close, COUNT(*) AS stocks`).
		Joins("JOIN security_master AS sm ON sm.ts_code = q.ts_code").
		Where("q.source = ? AND q.trade_date >= ? AND q.trade_date <= ?", configuredQuoteSource(s.runtime), from, to).
		Where("sm.asset_type = ? AND sm.industry <> ''", "STOCK").
		Where("q.open_price > 0 AND q.close_price > 0 AND q.pre_close_price > 0").
		Where("(sm.list_date IS NULL OR sm.list_date <= ?)", from.AddDate(0, 0, -sentimentListingDays)).
		Group("sm.industry, q.trade_date").
		Scan(&rows).Error
	if err != nil {
		return nil, nil, fmt.Errorf("load industry sessions: %w", err)
	}
	industries := map[string]map[time.Time]industrySession{}
	seen := map[time.Time]struct{}{}
	for _, row := range rows {
		row.TradeDate = dateOnlyUTC(row.TradeDate)
		if industries[row.Industry] == nil {
			industries[row.Industry] = map[time.Time]industrySession{}
		}
		industries[row.Industry][row.TradeDate] = row
		seen[row.TradeDate] = struct{}{}
	}
	sessions := make([]time.Time, 0, len(seen))
	for day := range seen {
		sessions = append(sessions, day)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].Before(sessions[j]) })
	return industries, sessions, nil
}

// industryReturn compounds an industry from the first session's open to the
// last session's close; false when a session lacks priced constituents.
func industryReturn(byDate map[time.Time]industrySession, sessions []time.Time) (float64, bool) {
	growth := 1.0
	for index, day := range sessions {
		row, ok := byDate[day]
		if !ok || row.Stocks < sentimentMinConstituents {
			return 0, false
		}
		if index == 0 {
			growth *= 1 + row.OpenClose
		} else {
			growth *= 1 + row.CloseClose
		}
	}
	return growth - 1, true
}

// industryRunUp compounds an industry's close-to-close returns over the last
// sessions up to day; nil when one cannot be priced.
func industryRunUp(byDate map[time.Time]industrySession, sessions []time.Time, day time.Time, count int) *float64 {
	end := sort.Search(len(sessions), func(i int) bool { return sessions[i].After(day) })
	if end < count {
		return nil
	}
	growth := 1.0
	for _, session := range sessions[end-count : end] {
		row, ok := byDate[session]
		if !ok || row.Stocks < sentimentMinConstituents {
			return nil
		}
		growth *= 1 + row.CloseClose
	}
	return roundedPointer(growth - 1)
}

// SentimentHeat describes the crowd over the look-back ending on the filter's
// date against the baseline span just before it.
func (s *Service) SentimentHeat(ctx context.Context, filter SentimentFilter) (*SentimentReport, error) {
	if filter.LookbackDays < 1 || filter.BaselineDays < 1 {
		return nil, fmt.Errorf("%w: lookback_days and baseline_days must be positive", ErrInvalidFilter)
	}
	day := dateOnlyUTC(filter.Date)
	windowFrom := day.AddDate(0, 0, -(filter.LookbackDays - 1))
	baseTo := windowFrom.AddDate(0, 0, -1)
	baseFrom := baseTo.AddDate(0, 0, -(filter.BaselineDays - 1))
	timelineFrom := day.AddDate(0, 0, -(sentimentTimelineDays - 1))
	earliest := baseFrom.AddDate(0, 0, -(filter.LookbackDays - 1))
	if timelineFrom.Before(earliest) {
		earliest = timelineFrom
	}
	report := &SentimentReport{
		Date: day.Format(time.DateOnly), LookbackDays: filter.LookbackDays, BaselineDays: filter.BaselineDays,
		WindowFrom: windowFrom.Format(time.DateOnly), BaselineFrom: baseFrom.Format(time.DateOnly), BaselineTo: baseTo.Format(time.DateOnly),
		Industries: []SentimentIndustry{}, Stocks: []SentimentStock{}, Sectors: []SentimentSector{}, Timeline: []SentimentDay{},
	}

	// Sources are read for the look-back only: the per-row lookup is the
	// costly part of the query.
	window, err := s.loadCrowdMentions(ctx, windowFrom, day, "STOCK", true)
	if err != nil {
		return nil, err
	}
	earlier, err := s.loadCrowdMentions(ctx, earliest, baseTo, "STOCK", false)
	if err != nil {
		return nil, err
	}
	crowd := newIndustryCrowd(append(append([]sentimentMention(nil), earlier...), window...))
	windows := newCrowdWindows(crowd, filter.LookbackDays)
	current := windows.at(day)
	counts, active := current.counts, current.active
	baseShares, baseActive, baseKnown := windows.baseline(baseFrom, baseTo)
	report.ActiveBloggers, report.BaselineBloggers = active, int(baseActive+0.5)

	type pair struct {
		blogger int64
		code    string
	}
	type stockCrowd struct {
		name, industry string
		bloggers       map[int64]struct{}
		sources        map[string]struct{}
		participation  map[string]map[int64]struct{}
	}
	stocks := map[string]*stockCrowd{}
	industryPairs := map[string]int{}
	pairs := map[pair]struct{}{}
	for _, mention := range window {
		stock := stocks[mention.TSCode]
		if stock == nil {
			stock = &stockCrowd{name: mention.Name, industry: mention.Industry, bloggers: map[int64]struct{}{}, sources: map[string]struct{}{}, participation: map[string]map[int64]struct{}{}}
			stocks[mention.TSCode] = stock
		}
		stock.bloggers[mention.BloggerID] = struct{}{}
		stock.sources[signalSourceKey(mention.SourceType)] = struct{}{}
		kind := mention.ParticipationType
		if kind == "" {
			kind = sentimentUnlabelled
		}
		if stock.participation[kind] == nil {
			stock.participation[kind] = map[int64]struct{}{}
		}
		stock.participation[kind][mention.BloggerID] = struct{}{}
		key := pair{blogger: mention.BloggerID, code: mention.TSCode}
		if _, ok := pairs[key]; !ok {
			pairs[key] = struct{}{}
			industryPairs[mention.Industry]++
		}
	}
	report.Pairs = len(pairs)
	report.Concentration = concentration(industryPairs)
	baseStocks := map[string]map[int64]struct{}{}
	baseIndustryPairs := map[string]int{}
	basePairs := map[pair]struct{}{}
	for _, mention := range earlier {
		if mention.RecommendDate.Before(baseFrom) {
			continue
		}
		if baseStocks[mention.TSCode] == nil {
			baseStocks[mention.TSCode] = map[int64]struct{}{}
		}
		baseStocks[mention.TSCode][mention.BloggerID] = struct{}{}
		key := pair{blogger: mention.BloggerID, code: mention.TSCode}
		if _, ok := basePairs[key]; !ok {
			basePairs[key] = struct{}{}
			baseIndustryPairs[mention.Industry]++
		}
	}
	report.BaselineConcentration = concentration(baseIndustryPairs)

	// Industries, with their run-up into the date.
	byIndustry, sessions, err := s.loadIndustrySessions(ctx, day.AddDate(0, 0, -(sentimentPreReturnSessions*3+10)), day)
	if err != nil {
		return nil, err
	}
	industryStocks := map[string][]SentimentStockRef{}
	for code, stock := range stocks {
		industryStocks[stock.industry] = append(industryStocks[stock.industry], SentimentStockRef{TSCode: code, Name: stock.name, Bloggers: len(stock.bloggers)})
	}
	ranks := industryRanks(counts)
	for industry, rank := range ranks {
		refs := industryStocks[industry]
		sortStockRefs(refs)
		share := float64(counts[industry]) / float64(active)
		item := SentimentIndustry{Industry: industry, Rank: rank, Bloggers: counts[industry], Share: round(share, 8), StockCount: len(refs),
			TopStocks: refs[:min(len(refs), sentimentIndustryTopStocks)], PreReturn5D: industryRunUp(byIndustry[industry], sessions, day, sentimentPreReturnSessions)}
		if baseKnown {
			item.BaselineShare = roundedPointer(baseShares[industry])
		}
		item.HeatRatio = heatRatio(share, baseShares[industry], baseKnown)
		report.Industries = append(report.Industries, item)
	}
	sort.Slice(report.Industries, func(i, j int) bool { return report.Industries[i].Rank < report.Industries[j].Rank })

	// The most crowded stocks, with what their bars showed by the date.
	codes := make([]string, 0, len(stocks))
	for code := range stocks {
		codes = append(codes, code)
	}
	sort.Slice(codes, func(i, j int) bool {
		left, right := stocks[codes[i]], stocks[codes[j]]
		if len(left.bloggers) != len(right.bloggers) {
			return len(left.bloggers) > len(right.bloggers)
		}
		if len(left.sources) != len(right.sources) {
			return len(left.sources) > len(right.sources)
		}
		return codes[i] < codes[j]
	})
	codes = codes[:min(len(codes), sentimentTopStocks)]
	tape, err := s.loadSignalTape(ctx, codes, day.AddDate(0, 0, -signalTapeLeadDays), day)
	if err != nil {
		return nil, err
	}
	for _, code := range codes {
		stock := stocks[code]
		item := SentimentStock{TSCode: code, Name: stock.name, Industry: stock.industry, Bloggers: len(stock.bloggers), BaselineBloggers: len(baseStocks[code]),
			Sources: sortedSourceKeys(stock.sources), Participation: map[string]int{}}
		for kind, bloggers := range stock.participation {
			item.Participation[kind] = len(bloggers)
		}
		price := tape.before(code, day.AddDate(0, 0, 1))
		item.PreReturn5D, item.VolumeRatio = price.PreReturn5, price.VolumeRatio
		report.Stocks = append(report.Stocks, item)
	}

	// Boards named directly.
	sectors, err := s.loadCrowdMentions(ctx, baseFrom, day, "SECTOR", false)
	if err != nil {
		return nil, err
	}
	type sectorCrowd struct {
		name, sectorType string
		bloggers, base   map[int64]struct{}
	}
	boards := map[string]*sectorCrowd{}
	for _, mention := range sectors {
		board := boards[mention.TSCode]
		if board == nil {
			board = &sectorCrowd{name: mention.Name, sectorType: mention.SectorType, bloggers: map[int64]struct{}{}, base: map[int64]struct{}{}}
			boards[mention.TSCode] = board
		}
		if mention.RecommendDate.Before(windowFrom) {
			board.base[mention.BloggerID] = struct{}{}
		} else {
			board.bloggers[mention.BloggerID] = struct{}{}
		}
	}
	for code, board := range boards {
		if len(board.bloggers) > 0 {
			report.Sectors = append(report.Sectors, SentimentSector{TSCode: code, Name: board.name, SectorType: board.sectorType, Bloggers: len(board.bloggers), BaselineBloggers: len(board.base)})
		}
	}
	sort.Slice(report.Sectors, func(i, j int) bool {
		if report.Sectors[i].Bloggers != report.Sectors[j].Bloggers {
			return report.Sectors[i].Bloggers > report.Sectors[j].Bloggers
		}
		return report.Sectors[i].TSCode < report.Sectors[j].TSCode
	})
	report.Sectors = report.Sectors[:min(len(report.Sectors), sentimentTopSectors)]

	// The daily series.
	dailyPairs := map[time.Time]map[string]int{}
	dailyAll := map[time.Time]map[pair]struct{}{}
	for _, mention := range append(append([]sentimentMention(nil), earlier...), window...) {
		if mention.RecommendDate.Before(timelineFrom) {
			continue
		}
		if dailyAll[mention.RecommendDate] == nil {
			dailyAll[mention.RecommendDate] = map[pair]struct{}{}
			dailyPairs[mention.RecommendDate] = map[string]int{}
		}
		key := pair{blogger: mention.BloggerID, code: mention.TSCode}
		if _, ok := dailyAll[mention.RecommendDate][key]; !ok {
			dailyAll[mention.RecommendDate][key] = struct{}{}
			dailyPairs[mention.RecommendDate][mention.Industry]++
		}
	}
	for date := timelineFrom; !date.After(day); date = date.AddDate(0, 0, 1) {
		report.Timeline = append(report.Timeline, SentimentDay{Date: date.Format(time.DateOnly), Bloggers: len(crowd.active[date]), Pairs: len(dailyAll[date]),
			Concentration: concentration(dailyPairs[date])})
	}
	return report, nil
}

func sortStockRefs(refs []SentimentStockRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Bloggers != refs[j].Bloggers {
			return refs[i].Bloggers > refs[j].Bloggers
		}
		return refs[i].TSCode < refs[j].TSCode
	})
}

// sortedSourceKeys lists source keys in the performance filter order.
func sortedSourceKeys(sources map[string]struct{}) []string {
	keys := make([]string, 0, len(sources))
	for _, source := range metricSources {
		if _, ok := sources[source.key]; ok {
			keys = append(keys, source.key)
		}
	}
	unknown := make([]string, 0)
	for key := range sources {
		if _, ok := metricSourceByKey(key); !ok {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	return append(keys, unknown...)
}

// SentimentCrowdingFilter picks the entry sessions the crowding test covers
// and how the crowd before each is measured.
type SentimentCrowdingFilter struct {
	// DateFrom and DateTo bound the entry sessions.
	DateFrom     time.Time
	DateTo       time.Time
	WindowDays   int
	LookbackDays int
	BaselineDays int
}

type SentimentCrowdingReport struct {
	DateFrom     string `json:"date_from"`
	DateTo       string `json:"date_to"`
	WindowDays   int    `json:"window_days"`
	LookbackDays int    `json:"lookback_days"`
	BaselineDays int    `json:"baseline_days"`
	// SplitDate is the first entry session of the second half.
	SplitDate string `json:"split_date"`
	// Overall pools every industry and session; its win rate is the share
	// of industry windows that rose.
	Overall  SignalFeatureBucket `json:"overall"`
	Features []SignalFeature     `json:"features"`
}

// SentimentCrowding tests whether crowded industries go on to beat or trail
// the rest. For each entry session it ranks the industries by the bloggers
// long on them over the look-back ending the day before, as the morning of
// that session saw them, then follows every industry's equal-weight return
// from that open over the window. Each bucket is compared with all industries
// of the same sessions, which takes the market's move out.
//
// Recommendations are counted as analysed now, as the signal feature report
// counts them; sessions whose look-back had too few active bloggers are left
// out.
func (s *Service) SentimentCrowding(ctx context.Context, filter SentimentCrowdingFilter) (*SentimentCrowdingReport, error) {
	switch {
	case filter.WindowDays < 1:
		return nil, fmt.Errorf("%w: window_days must be positive", ErrInvalidFilter)
	case filter.LookbackDays < 1 || filter.BaselineDays < 1:
		return nil, fmt.Errorf("%w: lookback_days and baseline_days must be positive", ErrInvalidFilter)
	case filter.DateTo.Before(filter.DateFrom):
		return nil, fmt.Errorf("%w: date_from must not be after date_to", ErrInvalidFilter)
	}
	from, to := dateOnlyUTC(filter.DateFrom), dateOnlyUTC(filter.DateTo)
	report := &SentimentCrowdingReport{DateFrom: from.Format(time.DateOnly), DateTo: to.Format(time.DateOnly), WindowDays: filter.WindowDays,
		LookbackDays: filter.LookbackDays, BaselineDays: filter.BaselineDays, Features: []SignalFeature{}}

	// The windows of the last entries run past the range.
	byIndustry, sessions, err := s.loadIndustrySessions(ctx, from, to.AddDate(0, 0, filter.WindowDays*2+14))
	if err != nil {
		return nil, err
	}
	mentions, err := s.loadCrowdMentions(ctx, from.AddDate(0, 0, -(2*filter.LookbackDays+filter.BaselineDays+1)), to, "STOCK", false)
	if err != nil {
		return nil, err
	}
	windows := newCrowdWindows(newIndustryCrowd(mentions), filter.LookbackDays)
	names := make([]string, 0, len(byIndustry))
	for industry := range byIndustry {
		names = append(names, industry)
	}
	sort.Strings(names)

	var units []*signalUnit
	for index, entry := range sessions {
		if entry.After(to) || index+filter.WindowDays > len(sessions) {
			break
		}
		day := entry.AddDate(0, 0, -1)
		current := windows.at(day)
		if current.active < sentimentMinBloggers {
			continue
		}
		baseTo := day.AddDate(0, 0, -filter.LookbackDays)
		baseShares, _, baseKnown := windows.baseline(baseTo.AddDate(0, 0, -(filter.BaselineDays-1)), baseTo)
		ranks := industryRanks(current.counts)
		window := sessions[index : index+filter.WindowDays]
		for _, industry := range names {
			ret, ok := industryReturn(byIndustry[industry], window)
			if !ok {
				continue
			}
			bloggers := current.counts[industry]
			units = append(units, &signalUnit{tsCode: industry, entry: entry, ret: ret, win: ret > 0, industryRank: ranks[industry], industryBloggers: bloggers,
				industryHeat:          heatRatio(float64(bloggers)/float64(current.active), baseShares[industry], baseKnown),
				industryBaselineKnown: baseKnown})
		}
	}
	if len(units) == 0 {
		report.Overall = SignalFeatureBucket{Key: "all", Label: "全部行业"}
		return report, nil
	}
	byDay := map[time.Time][]float64{}
	for _, unit := range units {
		byDay[unit.entry] = append(byDay[unit.entry], unit.ret)
	}
	days := make([]time.Time, 0, len(byDay))
	dayMeans := make(map[time.Time]float64, len(byDay))
	for day, values := range byDay {
		days = append(days, day)
		dayMeans[day] = rawMean(values)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	split := days[len(days)/2]
	report.SplitDate = split.Format(time.DateOnly)
	report.Overall = signalBucketStats(signalBucketDef{key: "all", label: "全部行业", match: func(*signalUnit) bool { return true }}, units, dayMeans, split)
	report.Overall.SameDayDiff, report.Overall.SameDayDiffLower, report.Overall.SameDayDiffUpper = nil, nil, nil
	report.Overall.FirstHalfDiff, report.Overall.SecondHalfDiff = nil, nil
	for _, feature := range crowdingFeatureDefs(filter) {
		result := SignalFeature{Key: feature.key, Label: feature.label, Description: feature.description, Buckets: []SignalFeatureBucket{}}
		for _, bucket := range feature.buckets {
			if stats := signalBucketStats(bucket, units, dayMeans, split); stats.SignalCount > 0 {
				result.Buckets = append(result.Buckets, stats)
			}
		}
		report.Features = append(report.Features, result)
	}
	return report, nil
}

// industryRankBuckets split units by their industry's heat rank; noneLabel
// names the industries nobody recommended, and is left out when empty.
func industryRankBuckets(noneLabel string) []signalBucketDef {
	between := func(key, label string, low, high int) signalBucketDef {
		return signalBucketDef{key: key, label: label, match: func(unit *signalUnit) bool {
			return unit.industryRank >= low && (high == 0 || unit.industryRank <= high)
		}}
	}
	buckets := []signalBucketDef{
		between("top5", "最热前 5", 1, 5),
		between("top15", "第 6–15", 6, 15),
		between("top40", "第 16–40", 16, 40),
		between("rest", "第 41 名以后", 41, 0),
	}
	if noneLabel != "" {
		buckets = append(buckets, signalBucketDef{key: "none", label: noneLabel, match: func(unit *signalUnit) bool { return unit.industryRank == 0 }})
	}
	return buckets
}

func crowdingFeatureDefs(filter SentimentCrowdingFilter) []signalFeatureDef {
	heat := func(key, label string, low, high float64) signalBucketDef {
		return signalBucketDef{key: key, label: label, match: func(unit *signalUnit) bool {
			return unit.industryBloggers > 0 && unit.industryHeat != nil && *unit.industryHeat >= low && (high == 0 || *unit.industryHeat < high)
		}}
	}
	return []signalFeatureDef{
		{key: "rank", label: "行业热度排名",
			description: fmt.Sprintf("买入日前 %d 天里看多该行业股票的不同博主数，在全部行业里的名次；无人推荐的行业单列。", filter.LookbackDays),
			buckets:     industryRankBuckets("无人推荐")},
		{key: "heat", label: "相对基线升温",
			description: fmt.Sprintf("该行业近 %d 天占活跃博主的比例 ÷ 再之前 %d 天里各个 %d 天窗口的平均比例；只算有人推荐的行业，此前无人推荐的算新出现，基线期每个窗口活跃博主都不足 %d 位的算基线不足。", filter.LookbackDays, filter.BaselineDays, filter.LookbackDays, sentimentMinBloggers),
			buckets: []signalBucketDef{
				heat("surge", "升温 2 倍以上", 2, 0),
				heat("warm", "升温 1.3–2 倍", 1.3, 2),
				heat("flat", "持平 0.7–1.3 倍", 0.7, 1.3),
				heat("cool", "降温到 0.7 倍以下", 0, 0.7),
				{key: "new", label: "新出现", match: func(unit *signalUnit) bool {
					return unit.industryBloggers > 0 && unit.industryHeat == nil && unit.industryBaselineKnown
				}},
				{key: "unknown", label: "基线不足", match: func(unit *signalUnit) bool {
					return unit.industryBloggers > 0 && !unit.industryBaselineKnown
				}},
			}},
	}
}
