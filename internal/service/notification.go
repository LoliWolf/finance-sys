package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/ntfy"
	"finance-sys/internal/stats"

	"gorm.io/gorm"
)

const (
	NotificationKindConsensus  = "CONSENSUS"
	NotificationKindTopBlogger = "TOP_BLOGGER"

	notificationChannelNtfy = "NTFY"
	// ntfy turns message bodies over 4096 bytes into attachments.
	maxNotificationBodyBytes = 3800
	// A pushed recommendation never repeats; the lookup only needs to reach
	// past the recommendation lookback.
	topBloggerDeliveryMemory = 90 * 24 * time.Hour
	// signalsPagePath is where a digest message opens: today's signals next to
	// their backtest.
	signalsPagePath = "/signals"
)

type NotificationPublisher interface {
	Publish(ctx context.Context, baseURL string, timeout time.Duration, message ntfy.Message) (string, error)
}

type notificationStats interface {
	BloggerRankings(context.Context, stats.Filter) (*stats.BloggerRankingResponse, error)
	ConsensusCandidates(context.Context, time.Time, time.Time, int) ([]stats.ConsensusCandidate, error)
	RecentRecommendations(context.Context, []int64, time.Time, string) ([]stats.RecentRecommendation, error)
	LimitUps(context.Context, []string, time.Time) (map[string]stats.LimitUp, error)
}

// deliveryLedger answers which item keys of a kind went out since a time;
// replays keep their own ledger instead of the delivery table.
type deliveryLedger interface {
	DeliveredSince(ctx context.Context, kind string, itemKeys []string, since time.Time) (map[string]struct{}, error)
}

type dbDeliveryLedger struct{ db *gorm.DB }

func (l dbDeliveryLedger) DeliveredSince(ctx context.Context, kind string, itemKeys []string, since time.Time) (map[string]struct{}, error) {
	deliveries, err := dal.NotificationDeliveries.QueryDeliveredSince(ctx, l.db, kind, itemKeys, since)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]struct{}, len(deliveries))
	for key := range deliveries {
		keys[key] = struct{}{}
	}
	return keys, nil
}

// NotificationService pushes the multi-blogger consensus digest and the new
// recommendations of the best recent bloggers to ntfy as separate messages.
// The delivery ledger makes every item go out once.
type NotificationService struct {
	db        *gorm.DB
	runtime   *config.Runtime
	stats     notificationStats
	ledger    deliveryLedger
	publisher NotificationPublisher
	logger    *slog.Logger
	now       func() time.Time
}

func NewNotificationService(db *gorm.DB, runtime *config.Runtime, statsService notificationStats, publisher NotificationPublisher, logger *slog.Logger) *NotificationService {
	return &NotificationService{db: db, runtime: runtime, stats: statsService, ledger: dbDeliveryLedger{db: db}, publisher: publisher, logger: logger, now: time.Now}
}

// NotificationTaskInput is the scheduled task input; manual runs skip the
// daily schedule checks.
type NotificationTaskInput struct {
	Manual bool `json:"manual,omitempty"`
}

type NotificationItem struct {
	Symbol                string `json:"symbol"`
	SecurityName          string `json:"security_name"`
	BloggerID             int64  `json:"blogger_id,omitempty"`
	BloggerName           string `json:"blogger_name,omitempty"`
	RecommendationEventID int64  `json:"recommendation_event_id,omitempty"`
	RecommendDate         string `json:"recommend_date,omitempty"`
	BloggerCount          int    `json:"blogger_count,omitempty"`
	// LimitUp marks an item left out for chasing: CLOSED or TOUCHED.
	LimitUp string `json:"limit_up,omitempty"`
	// deliveries are the ledger rows recorded when the message goes out; a
	// symbol a blogger repeated on several days is one line but many keys.
	deliveries []deliveryKey
}

type deliveryKey struct {
	itemKey string
	eventID int64
}

type NotificationBlogger struct {
	Rank                  int      `json:"rank"`
	BloggerID             int64    `json:"blogger_id"`
	BloggerName           string   `json:"blogger_name"`
	EvaluatedCount        int      `json:"evaluated_count"`
	WinCount              int      `json:"win_count"`
	WinRate               float64  `json:"win_rate"`
	EvaluatedArticleCount int      `json:"evaluated_article_count"`
	ArticleWinCount       int      `json:"article_win_count"`
	ArticleWinRate        float64  `json:"article_win_rate"`
	ArticleWinRateLower   *float64 `json:"article_win_rate_lower"`
	BeatRate              *float64 `json:"beat_rate"`
	// NewCount counts distinct new symbols, the unit the message lists.
	NewCount int `json:"new_count"`
}

// NotificationResult is the run output; Items lists only what the message
// carried. TruncatedCount items were new but did not fit and stay pending.
type NotificationResult struct {
	Kind           string                `json:"kind"`
	DryRun         bool                  `json:"dry_run"`
	Sent           bool                  `json:"sent"`
	MessageID      string                `json:"message_id,omitempty"`
	SkipReason     string                `json:"skip_reason,omitempty"`
	Title          string                `json:"title,omitempty"`
	Body           string                `json:"body,omitempty"`
	Items          []NotificationItem    `json:"items"`
	TruncatedCount int                   `json:"truncated_count"`
	Bloggers       []NotificationBlogger `json:"bloggers,omitempty"`
	// LimitUpItems were new but left out because their last session before
	// the buy closed at or touched the up limit; they stay undelivered.
	LimitUpItems []NotificationItem `json:"limit_up_items,omitempty"`
	message      ntfy.Message
}

// Run builds the digest of one kind and, unless dryRun, publishes it and
// records the delivered items. Nothing new means no message.
func (s *NotificationService) Run(ctx context.Context, kind string, dryRun bool) (*NotificationResult, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load notification timezone %q: %w", cfg.Meta.Timezone, err)
	}
	now := s.now().In(location)
	var result *NotificationResult
	switch kind {
	case NotificationKindConsensus:
		result, err = s.consensusDigest(ctx, cfg, now)
	case NotificationKindTopBlogger:
		result, err = s.topBloggerDigest(ctx, cfg, now)
	default:
		return nil, fmt.Errorf("unsupported notification kind %q", kind)
	}
	if err != nil {
		return nil, err
	}
	result.Kind, result.DryRun = kind, dryRun
	if dryRun || len(result.Items) == 0 {
		return result, nil
	}
	ntfyConfig := cfg.Notifications.Ntfy
	if !ntfyConfig.Enabled {
		return nil, fmt.Errorf("notifications.ntfy is disabled")
	}
	messageID, err := s.publisher.Publish(ctx, ntfyConfig.BaseURL, time.Duration(ntfyConfig.RequestTimeoutMS)*time.Millisecond, result.message)
	if err != nil {
		return nil, err
	}
	result.Sent, result.MessageID = true, messageID
	runID, _ := ScheduledTaskRunIDFromContext(ctx)
	sentAt := s.now().UTC()
	deliveries := make([]db_model.NotificationDelivery, 0, len(result.Items))
	for _, item := range result.Items {
		for _, key := range item.deliveries {
			deliveries = append(deliveries, db_model.NotificationDelivery{
				ScheduledTaskRunID:    runID,
				Channel:               notificationChannelNtfy,
				Kind:                  kind,
				ItemKey:               key.itemKey,
				Symbol:                item.Symbol,
				BloggerID:             item.BloggerID,
				RecommendationEventID: key.eventID,
				BloggerCount:          int32(item.BloggerCount),
				MessageID:             messageID,
				CreatedAt:             sentAt,
			})
		}
	}
	if err := dal.NotificationDeliveries.CreateBatch(context.WithoutCancel(ctx), s.db, deliveries); err != nil {
		// The message is out; without the ledger rows these items repeat next run.
		return nil, fmt.Errorf("ntfy message %s sent but its delivery ledger failed: %w", messageID, err)
	}
	return result, nil
}

func (s *NotificationService) consensusDigest(ctx context.Context, cfg *config.Config, now time.Time) (*NotificationResult, error) {
	consensus := cfg.Notifications.Consensus
	if !consensus.Enabled {
		return nil, fmt.Errorf("notifications.consensus is disabled")
	}
	today := calendarDate(now)
	candidates, err := s.stats.ConsensusCandidates(ctx, today.AddDate(0, 0, -(consensus.LookbackDays-1)), today, consensus.MinBloggers)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		keys = append(keys, candidate.TSCode)
	}
	delivered, err := s.ledger.DeliveredSince(ctx, NotificationKindConsensus, keys, now.Add(-time.Duration(consensus.CooldownDays)*24*time.Hour))
	if err != nil {
		return nil, err
	}
	result := &NotificationResult{Items: []NotificationItem{}}
	var pending []stats.ConsensusCandidate
	for _, candidate := range candidates {
		if _, ok := delivered[candidate.TSCode]; !ok {
			pending = append(pending, candidate)
		}
	}
	if consensus.ExcludeLimitUp && len(pending) > 0 {
		codes := make([]string, 0, len(pending))
		for _, candidate := range pending {
			codes = append(codes, candidate.TSCode)
		}
		states, err := s.stats.LimitUps(ctx, codes, now)
		if err != nil {
			return nil, err
		}
		kept := make([]stats.ConsensusCandidate, 0, len(pending))
		for _, candidate := range pending {
			if state := states[strings.ToUpper(candidate.TSCode)]; state.Chase() {
				result.LimitUpItems = append(result.LimitUpItems, NotificationItem{
					Symbol: candidate.TSCode, SecurityName: candidate.SecurityName, BloggerCount: candidate.BloggerCount,
					RecommendDate: candidate.LatestRecommendDate.Format(time.DateOnly), LimitUp: string(state),
				})
				continue
			}
			kept = append(kept, candidate)
		}
		pending = kept
	}
	if len(pending) == 0 {
		result.SkipReason = "NOTHING_NEW"
		return result, nil
	}
	body := newMessageBody(fmt.Sprintf("近 %d 天有 %d 只标的新获 %d 位以上博主同时看多：", consensus.LookbackDays, len(pending), consensus.MinBloggers))
	if len(result.LimitUpItems) > 0 {
		body.add(limitUpNote(result.LimitUpItems))
	}
	for index, candidate := range pending {
		line := fmt.Sprintf("%d. %s · %d 位：%s", len(result.Items)+1, securityLabel(candidate.SecurityName, candidate.TSCode, candidate.AssetType), candidate.BloggerCount, joinNames(candidate.BloggerNames, 3))
		if len(result.Items) >= consensus.MaxItems || !body.add(line) {
			result.TruncatedCount = len(pending) - index
			break
		}
		result.Items = append(result.Items, NotificationItem{
			Symbol: candidate.TSCode, SecurityName: candidate.SecurityName, BloggerCount: candidate.BloggerCount,
			RecommendDate: candidate.LatestRecommendDate.Format(time.DateOnly), deliveries: []deliveryKey{{itemKey: candidate.TSCode}},
		})
	}
	if result.TruncatedCount > 0 {
		body.footer(fmt.Sprintf("…另有 %d 只，下次推送或在系统中查看", result.TruncatedCount))
	}
	result.Title = fmt.Sprintf("多人共识 · %d月%d日", now.Month(), now.Day())
	result.Body = body.String()
	result.message = s.message(cfg, result.Title, result.Body, []string{"busts_in_silhouette"}, signalsPagePath, nil)
	return result, nil
}

func (s *NotificationService) topBloggerDigest(ctx context.Context, cfg *config.Config, now time.Time) (*NotificationResult, error) {
	top := cfg.Notifications.TopBloggers
	if !top.Enabled {
		return nil, fmt.Errorf("notifications.top_bloggers is disabled")
	}
	today := calendarDate(now)
	// Only articles dated in the last RankingLookbackDays days, today included,
	// count. Ranked by the lower bound of the article win rate, so many
	// winning articles beat a few: one bulk post counts as one article. Posts
	// of blogger pool accounts still on trial do not count.
	rankingFrom := today.AddDate(0, 0, -(top.RankingLookbackDays - 1))
	ranking, err := s.stats.BloggerRankings(ctx, stats.Filter{
		WindowDays: top.WindowDays, DateFrom: &rankingFrom, DateTo: &today, Direction: "LONG",
		MinSampleCount: top.MinSampleCount, MinArticleCount: top.MinArticleCount, Sort: "article_win_rate_lower", Limit: top.TopN,
		PushEligibleOnly: true,
	})
	if err != nil {
		return nil, err
	}
	result := &NotificationResult{Items: []NotificationItem{}}
	if len(ranking.Items) == 0 {
		result.SkipReason = "NO_QUALIFIED_BLOGGER"
		return result, nil
	}
	bloggerIDs := make([]int64, 0, len(ranking.Items))
	for _, item := range ranking.Items {
		bloggerIDs = append(bloggerIDs, item.BloggerID)
	}
	recommendations, err := s.stats.RecentRecommendations(ctx, bloggerIDs, today.AddDate(0, 0, -(top.RecommendationLookbackDays-1)), "LONG")
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(recommendations))
	for _, recommendation := range recommendations {
		keys = append(keys, recommendation.DedupeKey)
	}
	delivered, err := s.ledger.DeliveredSince(ctx, NotificationKindTopBlogger, keys, now.Add(-topBloggerDeliveryMemory))
	if err != nil {
		return nil, err
	}
	// Recommendations arrive newest first, so each symbol line shows the
	// blogger's latest call and carries the earlier ones with it.
	type symbolGroup struct {
		item   NotificationItem
		label  string
		date   time.Time
		thesis string
	}
	groupsByBlogger := make(map[int64][]*symbolGroup, len(bloggerIDs))
	groupIndex := make(map[int64]map[string]*symbolGroup, len(bloggerIDs))
	for _, recommendation := range recommendations {
		if _, ok := delivered[recommendation.DedupeKey]; ok {
			continue
		}
		symbol := strings.ToUpper(recommendation.TSCode)
		if groupIndex[recommendation.BloggerID] == nil {
			groupIndex[recommendation.BloggerID] = make(map[string]*symbolGroup)
		}
		group := groupIndex[recommendation.BloggerID][symbol]
		if group == nil {
			group = &symbolGroup{
				item: NotificationItem{
					Symbol: recommendation.TSCode, SecurityName: recommendation.SecurityName,
					BloggerID: recommendation.BloggerID, RecommendationEventID: recommendation.RecommendationEventID,
					RecommendDate: recommendation.RecommendDate.Format(time.DateOnly),
				},
				label:  securityLabel(recommendation.SecurityName, recommendation.TSCode, recommendation.AssetType),
				date:   recommendation.RecommendDate,
				thesis: strings.TrimSpace(recommendation.Thesis),
			}
			groupIndex[recommendation.BloggerID][symbol] = group
			groupsByBlogger[recommendation.BloggerID] = append(groupsByBlogger[recommendation.BloggerID], group)
		}
		group.item.deliveries = append(group.item.deliveries, deliveryKey{itemKey: recommendation.DedupeKey, eventID: recommendation.RecommendationEventID})
	}
	if top.ExcludeLimitUp && len(groupsByBlogger) > 0 {
		var codes []string
		for _, groups := range groupsByBlogger {
			for _, group := range groups {
				codes = append(codes, group.item.Symbol)
			}
		}
		states, err := s.stats.LimitUps(ctx, codes, now)
		if err != nil {
			return nil, err
		}
		// Ranking order keeps the left-out list stable.
		for _, ranked := range ranking.Items {
			groups := groupsByBlogger[ranked.BloggerID]
			kept := make([]*symbolGroup, 0, len(groups))
			for _, group := range groups {
				if state := states[strings.ToUpper(group.item.Symbol)]; state.Chase() {
					item := group.item
					item.BloggerName, item.LimitUp, item.deliveries = ranked.BloggerName, string(state), nil
					result.LimitUpItems = append(result.LimitUpItems, item)
					continue
				}
				kept = append(kept, group)
			}
			groupsByBlogger[ranked.BloggerID] = kept
		}
	}
	pendingCount := 0
	needs := make([]int, 0, len(ranking.Items))
	for _, item := range ranking.Items {
		blogger := NotificationBlogger{
			Rank: item.Rank, BloggerID: item.BloggerID, BloggerName: item.BloggerName,
			EvaluatedCount: item.EvaluatedCount, WinCount: item.WinCount, WinRate: item.WinRate,
			EvaluatedArticleCount: item.EvaluatedArticleCount, ArticleWinCount: item.ArticleWinCount, ArticleWinRate: item.ArticleWinRate,
			ArticleWinRateLower: item.ArticleWinRateLower, NewCount: len(groupsByBlogger[item.BloggerID]),
		}
		if item.ExcessSampleCount > 0 {
			beatRate := item.BeatRate
			blogger.BeatRate = &beatRate
		}
		for _, group := range groupsByBlogger[item.BloggerID] {
			group.item.BloggerName = item.BloggerName
		}
		result.Bloggers = append(result.Bloggers, blogger)
		needs = append(needs, blogger.NewCount)
		pendingCount += blogger.NewCount
	}
	if pendingCount == 0 {
		result.SkipReason = "NOTHING_NEW"
		return result, nil
	}
	threshold := fmt.Sprintf("至少 %d 篇已出结果的文章", top.MinArticleCount)
	if top.MinSampleCount > 1 {
		threshold += fmt.Sprintf("、%d 条已评估推荐", top.MinSampleCount)
	}
	intro := fmt.Sprintf("近 %d 天文章的 %d 日文章胜率前 %d 位（篇数多、胜率高者优先，%s）：", top.RankingLookbackDays, top.WindowDays, top.TopN, threshold)
	render := func(shown []int) string {
		lines := []string{intro}
		if len(result.LimitUpItems) > 0 {
			lines = append(lines, limitUpNote(result.LimitUpItems))
		}
		for index, blogger := range result.Bloggers {
			header := fmt.Sprintf("%d. %s · 文章胜率 %s（%d/%d 篇） · 推荐胜率 %s（%d/%d）", blogger.Rank, blogger.BloggerName,
				percentText(blogger.ArticleWinRate), blogger.ArticleWinCount, blogger.EvaluatedArticleCount,
				percentText(blogger.WinRate), blogger.WinCount, blogger.EvaluatedCount)
			if blogger.BeatRate != nil {
				header += " · 跑赢基准 " + percentText(*blogger.BeatRate)
			}
			lines = append(lines, header)
			groups := groupsByBlogger[blogger.BloggerID]
			if len(groups) == 0 {
				lines = append(lines, "  · 暂无新推荐")
				continue
			}
			for _, group := range groups[:shown[index]] {
				line := fmt.Sprintf("  · %s %s", group.date.Format("01-02"), group.label)
				if group.thesis != "" {
					line += "：" + truncateRunes(group.thesis, 18)
				}
				lines = append(lines, line)
			}
			if rest := len(groups) - shown[index]; rest > 0 {
				lines = append(lines, fmt.Sprintf("  · …另有 %d 只，下次推送或在系统中查看", rest))
			}
		}
		return strings.Join(lines, "\n")
	}
	// Every ranked blogger keeps its header; when the body is too long the
	// blogger showing the most lines gives one up.
	shown := shareEvenly(needs, top.MaxItems)
	text := render(shown)
	for len(text) > maxNotificationBodyBytes {
		largest := 0
		for index := range shown {
			if shown[index] > shown[largest] {
				largest = index
			}
		}
		if shown[largest] == 0 {
			return nil, fmt.Errorf("top blogger digest headers alone exceed %d bytes", maxNotificationBodyBytes)
		}
		shown[largest]--
		text = render(shown)
	}
	for index, blogger := range result.Bloggers {
		groups := groupsByBlogger[blogger.BloggerID]
		for _, group := range groups[:shown[index]] {
			result.Items = append(result.Items, group.item)
		}
		result.TruncatedCount += len(groups) - shown[index]
	}
	result.Title = fmt.Sprintf("高胜率博主新推荐 · %d月%d日", now.Month(), now.Day())
	result.Body = text
	var actions []ntfy.Action
	for _, blogger := range result.Bloggers {
		if len(actions) == 3 {
			break
		}
		actions = append(actions, ntfy.Action{Action: "view", Label: truncateRunes(blogger.BloggerName, 10), URL: fmt.Sprintf("/bloggers/%d", blogger.BloggerID)})
	}
	result.message = s.message(cfg, result.Title, result.Body, []string{"trophy"}, signalsPagePath, actions)
	return result, nil
}

// shareEvenly splits total across needs: equal shares first, then whatever a
// smaller need leaves unused goes to the others in order.
func shareEvenly(needs []int, total int) []int {
	shares := make([]int, len(needs))
	for total > 0 {
		open := 0
		for index, need := range needs {
			if shares[index] < need {
				open++
			}
		}
		if open == 0 {
			break
		}
		step := max(total/open, 1)
		for index, need := range needs {
			if total == 0 {
				break
			}
			if grant := min(step, need-shares[index], total); grant > 0 {
				shares[index] += grant
				total -= grant
			}
		}
	}
	return shares
}

// limitUpNote tells the reader how many new symbols the digest left out for
// chasing a limit-up session; two bloggers' calls of one stock count once.
func limitUpNote(items []NotificationItem) string {
	symbols := make(map[string]struct{}, len(items))
	for _, item := range items {
		symbols[strings.ToUpper(item.Symbol)] = struct{}{}
	}
	return fmt.Sprintf("另有 %d 只前一交易日涨停或炸板，不追涨，未列入。", len(symbols))
}

// message resolves console-relative links against link_base_url; without it
// the message carries no links at all.
func (s *NotificationService) message(cfg *config.Config, title string, body string, tags []string, clickPath string, actions []ntfy.Action) ntfy.Message {
	ntfyConfig := cfg.Notifications.Ntfy
	message := ntfy.Message{Topic: ntfyConfig.Topic, Title: title, Message: body, Tags: tags, Priority: ntfyConfig.Priority}
	base := strings.TrimRight(strings.TrimSpace(ntfyConfig.LinkBaseURL), "/")
	if base == "" {
		return message
	}
	message.Click = base + clickPath
	for _, action := range actions {
		action.URL = base + action.URL
		message.Actions = append(message.Actions, action)
	}
	return message
}

// messageBody keeps the body under the ntfy size limit with room for the
// truncation footer.
type messageBody struct {
	lines []string
	size  int
}

const footerReserveBytes = 160

func newMessageBody(header string) *messageBody {
	return &messageBody{lines: []string{header}, size: len(header)}
}

func (b *messageBody) add(line string) bool {
	if b.size+1+len(line) > maxNotificationBodyBytes-footerReserveBytes {
		return false
	}
	b.lines = append(b.lines, line)
	b.size += 1 + len(line)
	return true
}

func (b *messageBody) footer(line string) {
	b.lines = append(b.lines, line)
	b.size += 1 + len(line)
}

func (b *messageBody) String() string {
	return strings.Join(b.lines, "\n")
}

func securityLabel(name string, tsCode string, assetType string) string {
	label := tsCode
	if name != "" {
		label = name + " " + tsCode
	}
	if strings.EqualFold(assetType, "SECTOR") {
		label += "（板块）"
	}
	if strings.EqualFold(assetType, string(domain.AssetTypeHKStock)) {
		label += "（港股）"
	}
	return label
}

func joinNames(names []string, limit int) string {
	if len(names) <= limit {
		return strings.Join(names, "、")
	}
	return strings.Join(names[:limit], "、") + " 等"
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit]) + "…"
}

func percentText(value float64) string {
	return fmt.Sprintf("%.0f%%", value*100)
}

// calendarDate is the local calendar day at UTC midnight, the form DATE
// columns are compared in.
func calendarDate(at time.Time) time.Time {
	year, month, day := at.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func consensusNotificationSkipReason(run *db_model.ScheduledTaskRun, cfg *config.Config, now time.Time) (string, error) {
	return notificationScheduledRunSkipReason("CONSENSUS", cfg.Notifications.Consensus.Enabled, cfg.Scheduler.ConsensusNotification, run, cfg, now)
}

func topBloggerNotificationSkipReason(run *db_model.ScheduledTaskRun, cfg *config.Config, now time.Time) (string, error) {
	return notificationScheduledRunSkipReason("TOP_BLOGGER", cfg.Notifications.TopBloggers.Enabled, cfg.Scheduler.TopBloggerNotification, run, cfg, now)
}

// notificationScheduledRunSkipReason allows a same-day catch-up after a
// restart, but never a second attempt of a crashed run (it may already have
// published) and never a run left over from an earlier day.
func notificationScheduledRunSkipReason(prefix string, enabled bool, schedule config.DailyTaskScheduleConfig, run *db_model.ScheduledTaskRun, cfg *config.Config, now time.Time) (string, error) {
	if !cfg.Notifications.Ntfy.Enabled || !enabled {
		return prefix + "_NOTIFICATION_DISABLED", nil
	}
	var input NotificationTaskInput
	if len(run.InputJSON) > 0 {
		if err := json.Unmarshal(run.InputJSON, &input); err != nil {
			return "", fmt.Errorf("decode %s notification task input: %w", strings.ToLower(prefix), err)
		}
	}
	if run.AttemptCount > 1 {
		return prefix + "_NOTIFICATION_ATTEMPT_ALREADY_STARTED", nil
	}
	if input.Manual {
		return "", nil
	}
	if !cfg.Scheduler.Enabled || !schedule.Enabled {
		return prefix + "_NOTIFICATION_SCHEDULE_DISABLED", nil
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return "", fmt.Errorf("load notification scheduler timezone %q: %w", cfg.Meta.Timezone, err)
	}
	scheduledAt := dailyScheduledAt(now.In(location), schedule.Hour, schedule.Minute)
	if run.TaskKey != scheduledAt.Format(time.DateOnly) || !run.ScheduledAt.Equal(scheduledAt) {
		return "OBSOLETE_" + prefix + "_NOTIFICATION_SCHEDULE", nil
	}
	return "", nil
}
