package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/wiredesk"
)

const (
	// poolDiscoveryPoll is how often the task checks the desks' runs.
	poolDiscoveryPoll = 30 * time.Second
	// poolDiscoveryOverfetch asks the desk for more candidates than the week
	// still takes, as some are already known to the pool.
	poolDiscoveryOverfetch = 3
	maxPoolDiscoveryFetch  = 500
)

// PoolDiscoverySource is one desk's part of a discovery task.
type PoolDiscoverySource struct {
	Source string `json:"source"`
	Label  string `json:"label"`
	// Budget is how many candidates the desk may still add this week.
	Budget    int    `json:"budget"`
	RunID     int64  `json:"run_id,omitempty"`
	RunStatus string `json:"run_status,omitempty"`
	Requests  int    `json:"requests"`
	Found     int    `json:"found"`
	Added     int    `json:"added"`
	Known     int    `json:"known"`
	Skipped   string `json:"skipped,omitempty"`
	Error     string `json:"error,omitempty"`
}

type PoolDiscoveryResult struct {
	Sync    *PoolSyncResult       `json:"sync"`
	Sources []PoolDiscoverySource `json:"sources"`
}

type discoveryDesk interface {
	StartDiscovery(ctx context.Context, maxRequests int, maxCandidates int) (wiredesk.DiscoveryRun, error)
	DiscoveryRunByID(ctx context.Context, id int64) (wiredesk.DiscoveryRun, error)
	DiscoveryCandidates(ctx context.Context, runID int64, limit int) ([]wiredesk.DiscoveryCandidate, error)
}

func (s *BloggerPoolService) HandleDiscoveryTask(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.RunDiscovery(ctx)
}

// RunDiscovery asks the configured desks for candidates, waits for their
// runs and queues new accounts for admission, within each desk's weekly
// budget (doubled while the desk is below target, none while it is above).
// Accounts the pool already knows are left alone; only rejections whose
// cooldown ended come back.
func (s *BloggerPoolService) RunDiscovery(ctx context.Context) (*PoolDiscoveryResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	discovery := cfg.BloggerPool.Discovery
	result := &PoolDiscoveryResult{Sources: []PoolDiscoverySource{}}
	s.mu.Lock()
	result.Sync, err = s.syncLocked(ctx, cfg)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	added, err := dal.BloggerPoolDecisions.CountBySourceSince(ctx, s.db, domain.BloggerPoolActionAddCandidate, domain.BloggerPoolRuleDiscovered, s.now().UTC().AddDate(0, 0, -7))
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	counts, err := dal.BloggerPoolAccounts.StatusCounts(ctx, s.db)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	inPool := map[uint16]int{}
	for _, row := range counts {
		if domain.BloggerPoolStatus(row.Status).Subscribed() {
			inPool[row.SourceType] += row.Count
		}
	}
	reachable := map[string]bool{}
	for _, source := range result.Sync.Sources {
		reachable[source.Source] = source.Reachable
	}
	type running struct {
		index int
		desk  discoveryDesk
		run   wiredesk.DiscoveryRun
	}
	var runs []running
	for _, key := range discovery.Sources {
		source, ok := poolSourceByKey(key)
		if !ok {
			continue
		}
		summary := PoolDiscoverySource{Source: source.key, Label: source.label}
		summary.Budget = poolDiscoveryBudget(cfg, source.key, inPool[uint16(source.sourceType)]) - added[uint16(source.sourceType)]
		switch {
		case summary.Budget <= 0:
			summary.Budget, summary.Skipped = 0, "本周名额已满或池子已达目标"
		case !reachable[source.key]:
			summary.Skipped = "订阅台不可用"
		}
		if summary.Skipped != "" {
			result.Sources = append(result.Sources, summary)
			continue
		}
		desk, err := s.desk(cfg, source)
		if err == nil {
			finder, ok := desk.(discoveryDesk)
			if !ok {
				err = wiredesk.ErrDiscoveryUnsupported
			} else {
				var run wiredesk.DiscoveryRun
				if run, err = finder.StartDiscovery(ctx, discovery.MaxRequests, min(maxPoolDiscoveryFetch, summary.Budget*poolDiscoveryOverfetch)); err == nil {
					summary.RunID, summary.RunStatus = run.ID, run.Status
					runs = append(runs, running{index: len(result.Sources), desk: finder, run: run})
				}
			}
		}
		if errors.Is(err, wiredesk.ErrDiscoveryUnsupported) {
			summary.Skipped = "订阅台还不支持发现任务"
		} else if err != nil {
			summary.Error = truncateRunes(err.Error(), 300)
		}
		result.Sources = append(result.Sources, summary)
	}

	deadline := s.now().Add(time.Duration(discovery.RunTimeoutMinutes) * time.Minute)
	for {
		waiting := 0
		for index := range runs {
			entry := &runs[index]
			if entry.run.Status != wiredesk.DiscoveryRunning {
				continue
			}
			run, err := entry.desk.DiscoveryRunByID(ctx, entry.run.ID)
			if err != nil {
				result.Sources[entry.index].Error = truncateRunes(err.Error(), 300)
				waiting++
				continue
			}
			entry.run = run
			if run.Status == wiredesk.DiscoveryRunning {
				waiting++
			}
		}
		if waiting == 0 || !s.now().Before(deadline) || ctx.Err() != nil {
			break
		}
		if err := s.sleep(ctx, poolDiscoveryPoll); err != nil {
			break
		}
	}
	for _, entry := range runs {
		summary := &result.Sources[entry.index]
		summary.RunStatus, summary.Requests, summary.Found = entry.run.Status, entry.run.Requests, entry.run.Candidates
		if entry.run.Error != "" {
			summary.Error = truncateRunes(entry.run.Error, 300)
		}
		if entry.run.Status == wiredesk.DiscoveryRunning {
			summary.Error = "发现任务超时未结束，本次不取候选"
			continue
		}
		// A blocked or failed run still keeps the candidates it found first.
		candidates, err := entry.desk.DiscoveryCandidates(ctx, entry.run.ID, maxPoolDiscoveryFetch)
		if err != nil {
			summary.Error = truncateRunes(err.Error(), 300)
			continue
		}
		source, _ := poolSourceByKey(summary.Source)
		if err := s.queueDiscovered(ctx, cfg, source, candidates, summary); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// poolDiscoveryBudget is the weekly candidate budget of a desk: the
// configured one, doubled below target and nothing above it.
func poolDiscoveryBudget(cfg *config.Config, source string, inPool int) int {
	budget := cfg.BloggerPool.Discovery.MaxCandidatesPerSource
	target := cfg.BloggerPool.TargetEnabled[source]
	if target <= 0 {
		return budget
	}
	tolerance := cfg.BloggerPool.TargetTolerance
	switch {
	case float64(inPool) < float64(target)*(1-tolerance):
		return budget * 2
	case float64(inPool) > float64(target)*(1+tolerance):
		return 0
	}
	return budget
}

// queueDiscovered adds the best new candidates as CANDIDATE accounts.
func (s *BloggerPoolService) queueDiscovered(ctx context.Context, cfg *config.Config, source bloggerReportSource, candidates []wiredesk.DiscoveryCandidate, summary *PoolDiscoverySource) error {
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].SignalScore > candidates[j].SignalScore })
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	minFollowers := int64(cfg.BloggerPool.Admission.MinFollowers)
	for _, candidate := range candidates {
		if summary.Added >= summary.Budget {
			break
		}
		if candidate.UserID <= 0 || candidate.FollowersCount != nil && *candidate.FollowersCount < minFollowers {
			continue
		}
		existing, err := dal.BloggerPoolAccounts.GetByKey(ctx, s.db, uint16(source.sourceType), candidate.UserID)
		switch {
		case errors.Is(err, dal.ErrNotFound):
		case err != nil:
			return err
		default:
			if existing.Status == string(domain.BloggerPoolStatusRejected) && (existing.RejectUntil == nil || !now.Before(*existing.RejectUntil)) {
				set := map[string]any{"reject_until": nil, "candidate_at": now, "discovered_via": poolChannels(candidate)}
				if candidate.FollowersCount != nil {
					set["followers_count"] = *candidate.FollowersCount
				}
				if _, err := s.apply(ctx, *existing, poolChange{action: domain.BloggerPoolActionAddCandidate, to: domain.BloggerPoolStatusCandidate,
					rule: domain.BloggerPoolRuleDiscovered, reason: "冷却期满后再次被发现", by: poolDecidedBySystem, set: set}); err != nil {
					return err
				}
				summary.Added++
				continue
			}
			summary.Known++
			continue
		}
		model := newPoolAccount(uint16(source.sourceType), candidate.UserID, candidate.ScreenName, now)
		model.Status, model.StatusReason = string(domain.BloggerPoolStatusCandidate), "发现任务找到，等待准入验证"
		model.Origin, model.DiscoveredVia, model.CandidateAt, model.FollowersCount = domain.BloggerPoolOriginDiscovery, poolChannels(candidate), &now, candidate.FollowersCount
		if err := s.insertAccount(ctx, &model, domain.BloggerPoolActionAddCandidate, domain.BloggerPoolRuleDiscovered, poolDecidedBySystem); err != nil {
			return err
		}
		summary.Added++
	}
	return nil
}

func poolChannels(candidate wiredesk.DiscoveryCandidate) string {
	return truncateRunes(fmt.Sprintf("discovery#%d：%s", candidate.RunID, strings.Join(candidate.Channels, "、")), 255)
}

// poolDiscoveryAlerts flags desks whose discovery the platform blocked.
func poolDiscoveryAlerts(run db_model.ScheduledTaskRun) []operationAlert {
	var output PoolDiscoveryResult
	if json.Unmarshal(run.OutputJSON, &output) != nil {
		return nil
	}
	var blocked []string
	for _, source := range output.Sources {
		if source.RunStatus == wiredesk.DiscoveryBlocked {
			blocked = append(blocked, fmt.Sprintf("%s：%s", source.Label, truncateRunes(source.Error, 80)))
		}
	}
	if len(blocked) == 0 {
		return nil
	}
	return []operationAlert{{
		rule:  "pool_discovery",
		key:   fmt.Sprintf("pool_discovery:%d", run.ID),
		title: "博主池发现任务被平台风控挡住",
		body:  strings.Join(blocked, "\n") + "\n已停止，不会绕过验证；其它订阅台不受影响。",
	}}
}
