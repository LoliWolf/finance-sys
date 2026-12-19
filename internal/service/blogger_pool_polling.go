package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"
	"finance-sys/internal/wiredesk"
)

// PoolPollingSource is one desk's part of a polling run: how many of its
// subscribed pool accounts got each priority and what the desk changed.
type PoolPollingSource struct {
	Source    string `json:"source"`
	Label     string `json:"label"`
	High      int    `json:"high"`
	Normal    int    `json:"normal"`
	Low       int    `json:"low"`
	Changed   int    `json:"changed"`
	Unchanged int    `json:"unchanged"`
	// Missing counts pool accounts the desk had no subscription for.
	Missing int    `json:"missing"`
	Skipped string `json:"skipped,omitempty"`
}

// PoolPollingResult is what one polling run sent to the desks.
type PoolPollingResult struct {
	Sync       *PoolSyncResult     `json:"sync"`
	WindowFrom string              `json:"window_from"`
	WindowTo   string              `json:"window_to"`
	Sources    []PoolPollingSource `json:"sources"`
}

type pollingDesk interface {
	SetPollPriorities(ctx context.Context, items []wiredesk.PollPriority) (wiredesk.PollPriorityResult, error)
}

func (s *BloggerPoolService) HandlePollingTask(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.RunPolling(ctx)
}

// RunPolling sends each configured desk the poll priority of every pool
// account it is subscribed to (pollPriorityOf), so a desk that cannot keep
// up polls the accounts whose posts carry recommendations more often. The
// pool itself is not changed. An unreachable desk or one without the
// endpoint is skipped; a desk that refuses the priorities fails the run
// after the other desks got theirs.
func (s *BloggerPoolService) RunPolling(ctx context.Context) (*PoolPollingResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	polling := cfg.BloggerPool.Polling
	result := &PoolPollingResult{Sources: []PoolPollingSource{}}
	s.mu.Lock()
	result.Sync, err = s.syncLocked(ctx, cfg)
	var accounts []db_model.BloggerPoolAccount
	if err == nil {
		accounts, err = dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusVerifying),
			string(domain.BloggerPoolStatusTrial), string(domain.BloggerPoolStatusActive))
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(polling.Sources) == 0 {
		return result, nil
	}
	today := s.today(cfg)
	from := today.AddDate(0, 0, -(polling.LookbackDays - 1))
	result.WindowFrom, result.WindowTo = from.Format(time.DateOnly), today.Format(time.DateOnly)
	counts, err := s.stats.PoolAccountCounts(ctx, stats.PoolCountsRequest{From: from, To: today})
	if err != nil {
		return nil, err
	}
	reachable := map[string]bool{}
	for _, source := range result.Sync.Sources {
		reachable[source.Source] = source.Reachable
	}
	now := s.now()
	var failures []string
	for _, key := range polling.Sources {
		source, ok := poolSourceByKey(key)
		if !ok {
			continue
		}
		summary := PoolPollingSource{Source: source.key, Label: source.label}
		items := []wiredesk.PollPriority{}
		for _, account := range accounts {
			if account.SourceType != uint16(source.sourceType) {
				continue
			}
			item := pollPriorityOf(account, counts.Account(poolAccountKey(account)).RecommendedDocs, polling, now)
			switch item.Priority {
			case wiredesk.PollPriorityHigh:
				summary.High++
			case wiredesk.PollPriorityLow:
				summary.Low++
			default:
				summary.Normal++
			}
			items = append(items, item)
		}
		switch {
		case !reachable[source.key]:
			summary.Skipped = "订阅台不可用"
		case len(items) == 0:
			summary.Skipped = "博主池里没有在订阅的账号"
		default:
			if err := s.sendPollPriorities(ctx, cfg, source, items, &summary); err != nil {
				failures = append(failures, fmt.Sprintf("%s：%v", source.label, err))
			}
		}
		result.Sources = append(result.Sources, summary)
	}
	if len(failures) > 0 {
		return nil, fmt.Errorf("send poll priorities: %s", strings.Join(failures, "；"))
	}
	return result, nil
}

func (s *BloggerPoolService) sendPollPriorities(ctx context.Context, cfg *config.Config, source bloggerReportSource, items []wiredesk.PollPriority, summary *PoolPollingSource) error {
	desk, err := s.desk(cfg, source)
	if err != nil {
		return err
	}
	setter, ok := desk.(pollingDesk)
	if !ok {
		summary.Skipped = "订阅台还不支持巡检优先级"
		return nil
	}
	sent, err := setter.SetPollPriorities(ctx, items)
	if errors.Is(err, wiredesk.ErrPollPriorityUnsupported) {
		summary.Skipped = "订阅台还不支持巡检优先级"
		return nil
	}
	if err != nil {
		return err
	}
	summary.Changed, summary.Unchanged, summary.Missing = sent.Changed, sent.Unchanged, len(sent.Missing)
	return nil
}

// pollPriorityOf ranks one subscribed pool account by the articles with
// recommendations it had over the look-back: high from
// HighMinRecommendedDocs on, low for an active account without any once it
// has been subscribed for LowMinSubscribedDays, normal otherwise - trials and
// accounts being verified always poll at least normally, so their judgement
// does not wait on a slow desk.
func pollPriorityOf(account db_model.BloggerPoolAccount, recommendedDocs int, polling config.BloggerPoolPollingConfig, now time.Time) wiredesk.PollPriority {
	item := wiredesk.PollPriority{UserID: account.UserID, Priority: wiredesk.PollPriorityNormal}
	subscribedAt := account.CreatedAt
	if account.SubscribedAt != nil {
		subscribedAt = *account.SubscribedAt
	}
	switch {
	case recommendedDocs >= polling.HighMinRecommendedDocs:
		item.Priority = wiredesk.PollPriorityHigh
		item.Note = fmt.Sprintf("近 %d 天出推荐的文章 %d 篇", polling.LookbackDays, recommendedDocs)
	case recommendedDocs > 0:
		item.Note = fmt.Sprintf("近 %d 天出推荐的文章 %d 篇", polling.LookbackDays, recommendedDocs)
	case account.Status != string(domain.BloggerPoolStatusActive):
		item.Note = "试用或验证中，至少按标准巡检"
	case subscribedAt.After(now.AddDate(0, 0, -polling.LowMinSubscribedDays)):
		item.Note = fmt.Sprintf("订阅不满 %d 天，近 %d 天还没有出推荐的文章", polling.LowMinSubscribedDays, polling.LookbackDays)
	default:
		item.Priority = wiredesk.PollPriorityLow
		item.Note = fmt.Sprintf("近 %d 天没有出推荐的文章", polling.LookbackDays)
	}
	return item
}
