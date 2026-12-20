package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/wiredesk"
)

const (
	// poolSampleFetchLimit is how many of a candidate's newest stored posts
	// are read to pick the admission samples from.
	poolSampleFetchLimit = 30
	// poolBaselinePoll is how often a run checks the desks for first syncs.
	poolBaselinePoll = 15 * time.Second
	// poolVerifyingExpiry rejects a candidate whose first sync never finished.
	poolVerifyingExpiry = 72 * time.Hour

	poolSampleRecommended = "RECOMMENDED"
	poolSampleNone        = "NONE"
	poolSampleFailed      = "FAILED"
)

// PoolAdmissionSource is one desk's admission work in a run.
type PoolAdmissionSource struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	// Budget is how many new candidates the desk could still start today.
	Budget   int      `json:"budget"`
	Started  int      `json:"started"`
	Admitted int      `json:"admitted"`
	Rejected int      `json:"rejected"`
	Waiting  int      `json:"waiting"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors,omitempty"`
}

// PoolAdmissionResult is what one admission run did.
type PoolAdmissionResult struct {
	Sync    *PoolSyncResult       `json:"sync"`
	Sources []PoolAdmissionSource `json:"sources"`
	// SampleFailures counts sample analyses that failed (model or Agent);
	// their candidates are retried next run.
	SampleFailures int `json:"sample_failures"`
}

func (r *PoolAdmissionResult) source(key string) *PoolAdmissionSource {
	for index := range r.Sources {
		if r.Sources[index].Source == key {
			return &r.Sources[index]
		}
	}
	return nil
}

func (s *PoolAdmissionSource) addError(message string) {
	if len(s.Errors) < 10 {
		s.Errors = append(s.Errors, truncateRunes(message, 300))
	}
}

// RunAdmission verifies candidates: it subscribes up to the daily and weekly
// budget of each desk (first posts ACKed so the nightly runs skip them),
// waits for the desks' first syncs, analyses each candidate's newest recent
// original posts without storing anything, and starts a trial for those with
// a resolved recommendation. The others are unsubscribed and rejected for
// reject_cooldown_days.
func (s *BloggerPoolService) RunAdmission(ctx context.Context) (*PoolAdmissionResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	admission := cfg.BloggerPool.Admission
	result := &PoolAdmissionResult{Sources: []PoolAdmissionSource{}}
	desks := map[uint16]poolDesk{}

	s.mu.Lock()
	result.Sync, err = s.syncLocked(ctx, cfg)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	now := s.now().UTC()
	startedToday, err := dal.BloggerPoolDecisions.CountBySourceSince(ctx, s.db, domain.BloggerPoolActionVerify, "", s.localDayStart(cfg))
	if err == nil {
		var startedWeek map[uint16]int
		startedWeek, err = dal.BloggerPoolDecisions.CountBySourceSince(ctx, s.db, domain.BloggerPoolActionVerify, "", now.AddDate(0, 0, -7))
		if err == nil {
			err = s.startVerifications(ctx, cfg, result, desks, startedToday, startedWeek)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	verifying, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusVerifying))
	if err != nil {
		return nil, fmt.Errorf("list verifying pool accounts: %w", err)
	}
	ready := s.awaitBaselines(ctx, cfg, verifying, desks, result, time.Duration(admission.BaselineWaitSeconds)*time.Second)
	samples := s.analyseCandidates(ctx, cfg, verifying, ready, desks, result)

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, account := range verifying {
		// The account may have changed (desk sync, operator) while it was analysed.
		current, err := dal.BloggerPoolAccounts.GetByID(ctx, s.db, account.ID)
		if err != nil {
			return nil, err
		}
		source, ok := poolSourceByType(current.SourceType)
		if !ok || current.Status != string(domain.BloggerPoolStatusVerifying) {
			continue
		}
		summary := result.source(source.key)
		if summary == nil {
			continue
		}
		subscription, synced := ready[current.ID]
		if !synced {
			if err := s.expireVerification(ctx, cfg, desks[current.SourceType], *current, summary); err != nil {
				return nil, err
			}
			continue
		}
		if err := s.decideAdmission(ctx, cfg, desks[current.SourceType], *current, subscription, samples[current.ID], summary); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// localDayStart is midnight of today in the configured time zone, in UTC.
func (s *BloggerPoolService) localDayStart(cfg *config.Config) time.Time {
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		location = time.UTC
	}
	local := s.now().In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location).UTC()
}

// startVerifications subscribes the oldest candidates of each reachable desk
// within its budget. Runs under s.mu.
func (s *BloggerPoolService) startVerifications(ctx context.Context, cfg *config.Config, result *PoolAdmissionResult, desks map[uint16]poolDesk, startedToday map[uint16]int, startedWeek map[uint16]int) error {
	admission := cfg.BloggerPool.Admission
	candidates, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusCandidate))
	if err != nil {
		return fmt.Errorf("list pool candidates: %w", err)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return poolCandidateTime(candidates[i]).Before(poolCandidateTime(candidates[j]))
	})
	reachable := map[string]bool{}
	for _, source := range result.Sync.Sources {
		reachable[source.Source] = source.Reachable
	}
	for _, source := range poolSources() {
		sourceType := uint16(source.sourceType)
		summary := PoolAdmissionSource{Source: source.key, Label: source.label}
		summary.Budget = max(0, min(admission.DailyLimitPerSource-startedToday[sourceType], admission.WeeklyLimitPerSource-startedWeek[sourceType]))
		if !reachable[source.key] {
			summary.Budget = 0
			result.Sources = append(result.Sources, summary)
			continue
		}
		desk, err := s.desk(cfg, source)
		if err != nil {
			summary.addError(err.Error())
			result.Sources = append(result.Sources, summary)
			continue
		}
		desks[sourceType] = desk
		for _, candidate := range candidates {
			if summary.Started >= summary.Budget {
				break
			}
			if candidate.SourceType != sourceType {
				continue
			}
			started, err := s.startVerification(ctx, cfg, desk, candidate, &summary)
			if err != nil {
				return err
			}
			if started {
				summary.Started++
			}
		}
		result.Sources = append(result.Sources, summary)
	}
	return nil
}

func poolCandidateTime(account db_model.BloggerPoolAccount) time.Time {
	if account.CandidateAt != nil {
		return *account.CandidateAt
	}
	return account.CreatedAt
}

// startVerification subscribes one candidate; started reports whether it
// counts against the budget (a subscription was made).
func (s *BloggerPoolService) startVerification(ctx context.Context, cfg *config.Config, desk poolDesk, candidate db_model.BloggerPoolAccount, summary *PoolAdmissionSource) (bool, error) {
	admission := cfg.BloggerPool.Admission
	if candidate.FollowersCount != nil && *candidate.FollowersCount < int64(admission.MinFollowers) {
		return false, s.reject(ctx, cfg, desk, candidate, domain.BloggerPoolRuleLowFollowers,
			fmt.Sprintf("粉丝 %d，少于 %d", *candidate.FollowersCount, admission.MinFollowers), nil, summary)
	}
	subscription, err := desk.Subscribe(ctx, candidate.UserID, true)
	if errors.Is(err, wiredesk.ErrAlreadySubscribed) {
		var existing *wiredesk.Subscription
		if existing, err = deskSubscriptionOf(ctx, desk, candidate.UserID); err == nil {
			switch {
			case existing != nil && existing.Enabled && existing.Origin == wiredesk.OriginPool:
				// An earlier subscribe of the pool that outlived its timeout;
				// the desk made it with the first posts ACKed, so adopt it.
				subscription = *existing
			case existing != nil && existing.Enabled:
				// Made on the desk by hand since the sync; the next sync starts its trial.
				summary.addError(fmt.Sprintf("%d 已在订阅台订阅，等下次同步转为试用", candidate.UserID))
				return false, nil
			default:
				// A paused subscription left from an earlier round is replaced,
				// so the new one ACKs its first posts.
				if existing != nil {
					err = desk.DeleteSubscription(ctx, existing.ID, true)
				}
				if err == nil {
					subscription, err = desk.Subscribe(ctx, candidate.UserID, true)
				}
			}
		}
	}
	switch {
	case errors.Is(err, wiredesk.ErrBlacklisted):
		summary.Rejected++
		_, err = s.apply(ctx, candidate, poolChange{action: domain.BloggerPoolActionReject, to: domain.BloggerPoolStatusBlacklisted,
			rule: domain.BloggerPoolRuleBlacklisted, reason: "订阅台黑名单，不能订阅", by: poolDecidedByDesk})
		return false, err
	case err != nil:
		summary.addError(fmt.Sprintf("订阅 %d 失败：%v", candidate.UserID, err))
		_, err = s.apply(ctx, candidate, poolChange{action: domain.BloggerPoolActionRetry, to: domain.BloggerPoolStatusCandidate,
			rule: domain.BloggerPoolRuleSubscribeFailed, reason: "订阅失败，下次再试：" + err.Error(), by: poolDecidedBySystem})
		return false, err
	}
	followers := subscription.FollowersCount
	set := map[string]any{"desk_subscription_id": subscription.ID, "followers_count": followers, "subscribed_at": poolTime(subscription.CreatedAt)}
	if name := strings.TrimSpace(subscription.ScreenName); name != "" {
		set["screen_name"] = truncateRunes(name, 128)
	}
	if followers < int64(admission.MinFollowers) {
		candidate.DeskSubscriptionID = poolInt64(subscription.ID)
		return true, s.reject(ctx, cfg, desk, candidate, domain.BloggerPoolRuleLowFollowers,
			fmt.Sprintf("粉丝 %d，少于 %d", followers, admission.MinFollowers), set, summary)
	}
	_, err = s.apply(ctx, candidate, poolChange{action: domain.BloggerPoolActionVerify, to: domain.BloggerPoolStatusVerifying,
		rule: domain.BloggerPoolRuleAdmitted, reason: "已订阅（首轮帖子已 ACK），等待样本分析", by: poolDecidedBySystem, set: set})
	return true, err
}

// deskSubscriptionOf returns the user's desk subscription, or nil without one.
func deskSubscriptionOf(ctx context.Context, desk poolDesk, userID int64) (*wiredesk.Subscription, error) {
	subscriptions, err := desk.Subscriptions(ctx)
	if err != nil {
		return nil, err
	}
	for _, subscription := range subscriptions {
		if subscription.UserID == userID {
			return &subscription, nil
		}
	}
	return nil, nil
}

// awaitBaselines polls the desks until every verifying account's first sync
// finished or the wait ends, and returns the synced subscriptions.
func (s *BloggerPoolService) awaitBaselines(ctx context.Context, cfg *config.Config, verifying []db_model.BloggerPoolAccount, desks map[uint16]poolDesk, result *PoolAdmissionResult, wait time.Duration) map[int64]wiredesk.Subscription {
	ready := map[int64]wiredesk.Subscription{}
	if len(verifying) == 0 {
		return ready
	}
	deadline := s.now().Add(wait)
	for {
		pending := 0
		for _, source := range poolSources() {
			sourceType := uint16(source.sourceType)
			var accounts []db_model.BloggerPoolAccount
			for _, account := range verifying {
				if _, done := ready[account.ID]; !done && account.SourceType == sourceType {
					accounts = append(accounts, account)
				}
			}
			if len(accounts) == 0 {
				continue
			}
			desk := desks[sourceType]
			if desk == nil {
				var err error
				if desk, err = s.desk(cfg, source); err != nil {
					pending += len(accounts)
					continue
				}
				desks[sourceType] = desk
			}
			subscriptions, err := desk.Subscriptions(ctx)
			if err != nil {
				if summary := result.source(source.key); summary != nil {
					summary.addError("读取订阅失败：" + err.Error())
				}
				pending += len(accounts)
				continue
			}
			byUser := make(map[int64]wiredesk.Subscription, len(subscriptions))
			for _, subscription := range subscriptions {
				byUser[subscription.UserID] = subscription
			}
			for _, account := range accounts {
				if subscription, ok := byUser[account.UserID]; ok && subscription.BaselineDone {
					ready[account.ID] = subscription
				} else {
					pending++
				}
			}
		}
		if pending == 0 || !s.now().Before(deadline) || ctx.Err() != nil {
			return ready
		}
		if err := s.sleep(ctx, poolBaselinePoll); err != nil {
			return ready
		}
	}
}

type poolSampleJob struct {
	account db_model.BloggerPoolAccount
	article wiredesk.Article
}

// analyseCandidates dry-runs the sample posts of every synced candidate, a
// few at a time, and stores each sample. Accounts with no recent post get no
// samples.
func (s *BloggerPoolService) analyseCandidates(ctx context.Context, cfg *config.Config, verifying []db_model.BloggerPoolAccount, ready map[int64]wiredesk.Subscription, desks map[uint16]poolDesk, result *PoolAdmissionResult) map[int64][]db_model.BloggerPoolSample {
	admission := cfg.BloggerPool.Admission
	var jobs []poolSampleJob
	for _, account := range verifying {
		if _, ok := ready[account.ID]; !ok {
			continue
		}
		source, _ := poolSourceByType(account.SourceType)
		desk := desks[account.SourceType]
		if desk == nil {
			continue
		}
		articles, err := desk.AuthorArticles(ctx, account.UserID, poolSampleFetchLimit)
		if err != nil {
			if summary := result.source(source.key); summary != nil {
				summary.addError(fmt.Sprintf("读取 %d 的帖子失败：%v", account.UserID, err))
			}
			delete(ready, account.ID)
			continue
		}
		for _, article := range poolSamplePosts(articles, s.now(), admission.SampleLookbackDays, admission.SampleArticles) {
			jobs = append(jobs, poolSampleJob{account: account, article: article})
		}
	}
	samples := map[int64][]db_model.BloggerPoolSample{}
	if len(jobs) == 0 {
		return samples
	}
	var (
		mu      sync.Mutex
		wait    sync.WaitGroup
		workers = make(chan struct{}, max(1, admission.Concurrency))
	)
	for _, job := range jobs {
		wait.Add(1)
		workers <- struct{}{}
		go func(job poolSampleJob) {
			defer wait.Done()
			defer func() { <-workers }()
			sample := s.analyseSample(ctx, cfg, job)
			mu.Lock()
			samples[job.account.ID] = append(samples[job.account.ID], sample)
			if sample.Outcome == poolSampleFailed {
				result.SampleFailures++
			}
			mu.Unlock()
		}(job)
	}
	wait.Wait()
	var stored []db_model.BloggerPoolSample
	for _, account := range verifying {
		stored = append(stored, samples[account.ID]...)
	}
	if err := dal.BloggerPoolSamples.CreateBatch(ctx, s.db, stored); err != nil && s.logger != nil {
		s.logger.ErrorContext(ctx, "store blogger pool samples", "error", err.Error())
	}
	return samples
}

// poolSamplePosts picks the newest text posts published in the look-back.
func poolSamplePosts(articles []wiredesk.Article, now time.Time, lookbackDays int, limit int) []wiredesk.Article {
	since := now.AddDate(0, 0, -lookbackDays)
	picked := make([]wiredesk.Article, 0, limit)
	sorted := append([]wiredesk.Article(nil), articles...)
	sort.SliceStable(sorted, func(i, j int) bool { return poolPublished(sorted[i]).After(poolPublished(sorted[j])) })
	for _, article := range sorted {
		if len(picked) >= limit {
			break
		}
		if strings.TrimSpace(article.Text) == "" || poolPublished(article).Before(since) {
			continue
		}
		picked = append(picked, article)
	}
	return picked
}

func poolPublished(article wiredesk.Article) time.Time {
	if article.PublishedAt != nil && !article.PublishedAt.IsZero() {
		return *article.PublishedAt
	}
	return article.SyncedAt
}

// poolSampleTarget is one resolved recommendation of a sample, as stored.
type poolSampleTarget struct {
	TSCode            string `json:"ts_code"`
	Name              string `json:"name"`
	AssetType         string `json:"asset_type"`
	Direction         string `json:"direction"`
	ParticipationType string `json:"participation_type,omitempty"`
	Evidence          string `json:"evidence,omitempty"`
}

// analyseSample renders the post exactly like the desk ingestion would and
// dry-runs it.
func (s *BloggerPoolService) analyseSample(ctx context.Context, cfg *config.Config, job poolSampleJob) db_model.BloggerPoolSample {
	desc := wireDeskSourceOf(job.account.SourceType)
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		location = time.UTC
	}
	published := poolPublished(job.article).In(location)
	sample := db_model.BloggerPoolSample{
		AccountID: job.account.ID, DeskArticleID: job.article.ID, StatusID: job.article.StatusID,
		Title:       truncateRunes(wireDeskDocumentTitle(desc, job.article), 255),
		URL:         truncateRunes(strings.TrimSpace(job.article.URL), 512),
		PublishedAt: poolTime(published), TextChars: int32(len([]rune(job.article.Text))),
		Model: truncateRunes(cfg.LLM.Model, 128), ConfigVersion: cfg.Meta.ConfigVersion,
	}
	analysed, err := s.analyzer.DryRunAnalysis(ctx, DryRunInput{
		FileName:    fmt.Sprintf("%s-%d-%d.txt", desc.filePrefix, job.article.Author.ID, job.article.StatusID),
		Title:       wireDeskDocumentTitle(desc, job.article),
		Author:      strings.TrimSpace(job.article.Author.Name),
		Institution: desc.config(cfg).Institution,
		Content:     []byte(wireDeskDocumentText(desc, job.article, published)),
		TradeDate:   domain.RecommendationDateForArticle(published),
	})
	sample.AnalyzedAt = s.now().UTC()
	if err != nil {
		sample.Outcome, sample.ErrorMessage = poolSampleFailed, truncateRunes(err.Error(), 500)
		return sample
	}
	sample.AgentVersion = truncateRunes(analysed.AgentVersion, 128)
	sample.IntentCount, sample.TargetCount = int32(len(analysed.Intents)), int32(len(analysed.Trackable))
	sample.Outcome = poolSampleNone
	if len(analysed.Trackable) > 0 {
		sample.Outcome = poolSampleRecommended
	}
	targets := make([]poolSampleTarget, 0, len(analysed.Trackable))
	for _, intent := range analysed.Trackable {
		target := poolSampleTarget{TSCode: intent.TSCode, Name: intent.SecurityName, AssetType: string(intent.AssetType),
			Direction: string(intent.Direction), ParticipationType: string(intent.ParticipationType)}
		if len(intent.Evidence) > 0 {
			target.Evidence = truncateRunes(strings.TrimSpace(intent.Evidence[0].Text), 120)
		}
		targets = append(targets, target)
	}
	if raw, err := json.Marshal(targets); err == nil {
		sample.TargetsJSON = raw
	}
	return sample
}

// deskNotFound reports a desk 404: the subscription is already gone.
func deskNotFound(err error) bool {
	var apiErr *wiredesk.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 404
}

func wireDeskSourceOf(sourceType uint16) wireDeskSource {
	switch domain.ExternalDocumentSourceType(sourceType) {
	case domain.ExternalDocumentSourceTypeXueqiu:
		return xueqiuWireDesk
	case domain.ExternalDocumentSourceTypeEastmoney:
		return eastmoneyWireDesk
	default:
		return thsWireDesk
	}
}

// decideAdmission admits a candidate with a recommended sample, rejects one
// without recent posts or recommendations, and keeps one whose samples all
// failed for the next run.
func (s *BloggerPoolService) decideAdmission(ctx context.Context, cfg *config.Config, desk poolDesk, account db_model.BloggerPoolAccount, subscription wiredesk.Subscription, samples []db_model.BloggerPoolSample, summary *PoolAdmissionSource) error {
	admission := cfg.BloggerPool.Admission
	if len(samples) == 0 {
		return s.reject(ctx, cfg, desk, account, domain.BloggerPoolRuleNoRecentArticles,
			fmt.Sprintf("近 %d 天没有可分析的原创文字帖", admission.SampleLookbackDays), nil, summary)
	}
	recommended, failed := 0, 0
	for _, sample := range samples {
		switch sample.Outcome {
		case poolSampleRecommended:
			recommended++
		case poolSampleFailed:
			failed++
		}
	}
	switch {
	case recommended > 0:
		now := s.now().UTC()
		trialDays := cfg.BloggerPool.Trial.Days
		summary.Admitted++
		_, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionAdmit, to: domain.BloggerPoolStatusTrial, rule: domain.BloggerPoolRuleAdmitted,
			reason: fmt.Sprintf("%d 篇样本中 %d 篇出推荐，开始 %d 天试用", len(samples), recommended, trialDays), by: poolDecidedBySystem,
			set: map[string]any{"verified_at": now, "trial_started_at": now, "trial_ends_at": now.AddDate(0, 0, trialDays), "followers_count": subscription.FollowersCount}})
		return err
	case failed > 0:
		summary.Failed++
		_, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionRetry, to: domain.BloggerPoolStatusVerifying, rule: domain.BloggerPoolRuleAdmitted,
			reason: fmt.Sprintf("%d 篇样本分析失败，下次再试", failed), by: poolDecidedBySystem})
		return err
	default:
		return s.reject(ctx, cfg, desk, account, domain.BloggerPoolRuleNoRecommendation,
			fmt.Sprintf("%d 篇样本都没有分析出推荐", len(samples)), nil, summary)
	}
}

// expireVerification leaves a candidate waiting for the desk's first sync,
// and rejects it once it waited poolVerifyingExpiry. Runs under s.mu.
func (s *BloggerPoolService) expireVerification(ctx context.Context, cfg *config.Config, desk poolDesk, account db_model.BloggerPoolAccount, summary *PoolAdmissionSource) error {
	if s.now().Sub(account.StatusChangedAt) < poolVerifyingExpiry {
		summary.Waiting++
		return nil
	}
	return s.reject(ctx, cfg, desk, account, domain.BloggerPoolRuleNoBaseline, "订阅台三天内没完成首轮同步", nil, summary)
}

// reject unsubscribes a candidate (deleting its desk subscription and the
// ACKed first posts) and rejects it for reject_cooldown_days. When the desk
// refuses or is out of reach, the account keeps its status so that no
// enabled subscription is left behind a REJECTED account. Runs under s.mu.
func (s *BloggerPoolService) reject(ctx context.Context, cfg *config.Config, desk poolDesk, account db_model.BloggerPoolAccount, rule string, reason string, set map[string]any, summary *PoolAdmissionSource) error {
	if set == nil {
		set = map[string]any{}
	}
	if account.DeskSubscriptionID != nil {
		if desk == nil {
			summary.addError(fmt.Sprintf("退订 %d 失败：订阅台不可用", account.UserID))
			return nil
		}
		if err := desk.DeleteSubscription(ctx, *account.DeskSubscriptionID, true); err != nil && !deskNotFound(err) {
			if _, disableErr := desk.SetSubscriptionEnabled(ctx, *account.DeskSubscriptionID, false); disableErr != nil {
				summary.addError(fmt.Sprintf("退订 %d 失败：%v", account.UserID, err))
				_, applyErr := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionReject, rule: rule,
					reason: "未达标但退订失败，下次再试：" + reason, by: poolDecidedBySystem, deskErr: err.Error()})
				return applyErr
			}
		} else {
			set["desk_subscription_id"] = nil
		}
	}
	until := s.now().UTC().AddDate(0, 0, cfg.BloggerPool.Admission.RejectCooldownDays)
	set["reject_until"], set["verified_at"] = until, s.now().UTC()
	summary.Rejected++
	_, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionReject, to: domain.BloggerPoolStatusRejected, rule: rule,
		reason: reason, by: poolDecidedBySystem, set: set})
	return err
}
