package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Target governance decisions.
const (
	TargetDecisionAlias        = "ALIAS"
	TargetDecisionSupplemented = "SUPPLEMENTED"
	TargetDecisionNonTarget    = "NON_TARGET"
	TargetActionReset          = "RESET"

	// securityAliasTypeGovernance marks aliases an operator confirmed; the
	// security master refresh keeps them and checks its own names against them.
	securityAliasTypeGovernance = "GOVERNANCE"
	targetGovernanceSource      = "TARGET_GOVERNANCE"

	defaultTargetGovernanceDays = 14
	maxTargetGovernanceDays     = 90
	maxTargetDecisionItems      = 500
	maxTargetCandidates         = 6
	// defaultTargetSupplementConcurrency applies while
	// processing.supplement_concurrency is unset.
	defaultTargetSupplementConcurrency = 2
	targetEvaluationBatch              = 100
)

// Suggestions for an untrackable target name.
const (
	// TargetSuggestionResolvable: the current resolver already finds one
	// security; the documents only need a supplement.
	TargetSuggestionResolvable = "RESOLVABLE"
	// TargetSuggestionUnique: exactly one security fits the name the way
	// investors abbreviate it (the start of one stock's name, or an ETF named
	// by index and manager); safe to apply in bulk.
	TargetSuggestionUnique = "UNIQUE"
	// TargetSuggestionCandidates: several fit; the operator picks one.
	TargetSuggestionCandidates = "CANDIDATES"
	TargetSuggestionNone       = "NONE"
)

var ErrInvalidTargetDecision = errors.New("invalid target decision")

// governanceAssetTypes are the security master types a target name can be
// mapped to: the trackable ones. HK stocks only appear while HK tracking is on.
var governanceAssetTypes = []string{"STOCK", "ETF", "SECTOR", securityAssetTypeHKStock}

// TargetGovernanceService lists the untrackable target names of recent
// analyses with what they could mean, records the operator's decisions
// (an alias to a security, or not a target), and supplements the documents
// those names left without a recommendation.
type TargetGovernanceService struct {
	db         *gorm.DB
	runtime    *config.Runtime
	tasks      *ScheduledTaskService
	documents  targetSupplementer
	evaluation evaluationRunCreator
	logger     *slog.Logger
	now        func() time.Time
}

type targetSupplementer interface {
	SupplementParsedDocument(ctx context.Context, id int64, requestedDate *time.Time) (*DocumentSupplementResult, error)
	// WaitForIdleAnalysisSlot returns once an analysis could start without
	// delaying anything else waiting for the LLM pool.
	WaitForIdleAnalysisSlot(ctx context.Context) error
}

type evaluationRunCreator interface {
	CreateRun(ctx context.Context, request RecommendationEvaluationRequest) (*RecommendationEvaluationRunResponse, error)
}

func NewTargetGovernanceService(db *gorm.DB, runtime *config.Runtime, tasks *ScheduledTaskService, documents targetSupplementer, evaluation evaluationRunCreator, logger *slog.Logger) *TargetGovernanceService {
	return &TargetGovernanceService{db: db, runtime: runtime, tasks: tasks, documents: documents, evaluation: evaluation, logger: logger, now: time.Now}
}

type TargetCandidate struct {
	SecurityMasterID int64  `json:"security_master_id"`
	TSCode           string `json:"ts_code"`
	Name             string `json:"name"`
	AssetType        string `json:"asset_type"`
	// Basis says why it fits: NAME, ALIAS or CODE (already resolvable);
	// NAME_PREFIX or NAME_SUFFIX (start or end of a stock name); ETF_MANAGER
	// or ETF_INDEX (ETF by index, with or without its manager); NAME_CONTAINS
	// (an ETF holding every character); SECTOR; SEARCH.
	Basis  string   `json:"basis"`
	Amount *float64 `json:"amount,omitempty"`
}

type TargetGroup struct {
	NormalizedTarget string                             `json:"normalized_target"`
	RawTarget        string                             `json:"raw_target"`
	Mentions         int                                `json:"mentions"`
	Documents        int                                `json:"documents"`
	TargetKind       string                             `json:"target_kind"`
	ReasonCode       string                             `json:"reason_code"`
	Decision         *db_model.TargetGovernanceDecision `json:"decision,omitempty"`
	Suggestion       string                             `json:"suggestion"`
	Candidates       []TargetCandidate                  `json:"candidates"`
}

type TargetSupplementRun struct {
	ID         int64           `json:"id"`
	Status     string          `json:"status"`
	QueuedAt   time.Time       `json:"queued_at"`
	FinishedAt *time.Time      `json:"finished_at,omitempty"`
	Error      string          `json:"error,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
}

type TargetGovernanceOverview struct {
	Days        int                   `json:"days"`
	Since       string                `json:"since"`
	Groups      []TargetGroup         `json:"groups"`
	Supplements []TargetSupplementRun `json:"supplements"`
}

type targetGroupRow struct {
	NormalizedTarget string
	RawTarget        string
	Mentions         int
	Documents        int
	TargetKind       string
	ReasonCode       string
}

// Overview groups the active untrackable targets recorded in the last days
// by name, most mentioned first, with suggestions from the current security
// master and aliases.
func (s *TargetGovernanceService) Overview(ctx context.Context, days int) (*TargetGovernanceOverview, error) {
	if days == 0 {
		days = defaultTargetGovernanceDays
	}
	if days < 1 || days > maxTargetGovernanceDays {
		return nil, fmt.Errorf("%w: days must be between 1 and %d", ErrInvalidTargetDecision, maxTargetGovernanceDays)
	}
	location, err := s.location()
	if err != nil {
		return nil, err
	}
	now := s.now().In(location)
	// untrackable_targets.created_at holds the Asia/Shanghai wall clock.
	since := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))
	var rows []targetGroupRow
	err = s.db.WithContext(ctx).
		Table("untrackable_targets").
		Select(`normalized_target, MIN(raw_target) AS raw_target, COUNT(*) AS mentions, COUNT(DISTINCT document_id) AS documents,
			MIN(target_kind) AS target_kind, MIN(reason_code) AS reason_code`).
		Where("is_active = ? AND created_at >= ?", true, since).
		Group("normalized_target").
		Order("mentions DESC, normalized_target ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("group untrackable targets: %w", err)
	}
	var decisions []db_model.TargetGovernanceDecision
	if err := s.db.WithContext(ctx).Find(&decisions).Error; err != nil {
		return nil, fmt.Errorf("list target decisions: %w", err)
	}
	decided := make(map[string]db_model.TargetGovernanceDecision, len(decisions))
	for _, decision := range decisions {
		decided[decision.NormalizedTarget] = decision
	}
	index, err := s.loadSecurityIndex(ctx)
	if err != nil {
		return nil, err
	}
	overview := &TargetGovernanceOverview{Days: days, Since: since.Format(time.DateOnly), Groups: make([]TargetGroup, 0, len(rows)), Supplements: []TargetSupplementRun{}}
	for _, row := range rows {
		group := TargetGroup{NormalizedTarget: row.NormalizedTarget, RawTarget: row.RawTarget, Mentions: row.Mentions, Documents: row.Documents, TargetKind: row.TargetKind, ReasonCode: row.ReasonCode}
		if decision, ok := decided[row.NormalizedTarget]; ok {
			group.Decision = &decision
		}
		group.Suggestion, group.Candidates = index.suggest(row.RawTarget)
		overview.Groups = append(overview.Groups, group)
	}
	runs, err := dal.ScheduledTaskRuns.ListScheduledSince(ctx, s.db, now.AddDate(0, 0, -30).UTC(), 10, domain.ScheduledTaskTypeTargetSupplement)
	if err != nil {
		return nil, fmt.Errorf("list target supplement runs: %w", err)
	}
	for _, run := range runs {
		overview.Supplements = append(overview.Supplements, TargetSupplementRun{ID: run.ID, Status: run.Status, QueuedAt: run.ScheduledAt, FinishedAt: run.FinishedAt, Error: run.ErrorMessage, Output: json.RawMessage(run.OutputJSON)})
	}
	return overview, nil
}

func (s *TargetGovernanceService) location() (*time.Location, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load timezone %q: %w", cfg.Meta.Timezone, err)
	}
	return location, nil
}

// securityIndex answers suggestions from one snapshot of the active,
// listed stocks, ETFs and boards and of the active aliases.
type securityIndex struct {
	byID    map[int64]db_model.SecurityMaster
	byCode  map[string]db_model.SecurityMaster
	byName  map[string][]int64
	byAlias map[string][]int64
	stocks  []indexedName
	sectors []indexedName
	etfs    []indexedETF
}

// indexedName keeps a security with its folded, lower-cased name, computed
// once: folding is too slow to repeat for every target.
type indexedName struct {
	model  db_model.SecurityMaster
	folded string
}

type indexedETF struct {
	model   db_model.SecurityMaster
	folded  string
	index   string
	manager string
	amount  float64
}

func newIndexedName(model db_model.SecurityMaster) indexedName {
	return indexedName{model: model, folded: strings.ToLower(foldSecurityName(model.Name))}
}

func (s *TargetGovernanceService) loadSecurityIndex(ctx context.Context) (*securityIndex, error) {
	models, err := dal.SecurityMasters.QueryActiveByAssetTypes(ctx, s.db, governanceAssetTypes)
	if err != nil {
		return nil, fmt.Errorf("load securities for target suggestions: %w", err)
	}
	aliases, err := dal.SecurityAliases.QueryActiveExcludingAliasTypes(ctx, s.db, nil)
	if err != nil {
		return nil, fmt.Errorf("load aliases for target suggestions: %w", err)
	}
	index := &securityIndex{byID: map[int64]db_model.SecurityMaster{}, byCode: map[string]db_model.SecurityMaster{}, byName: map[string][]int64{}, byAlias: map[string][]int64{}}
	var etfCodes []string
	for _, model := range models {
		index.byID[model.ID] = model
		index.byCode[model.TSCode] = model
		key := NormalizeSecurityAlias(foldSecurityName(model.Name))
		index.byName[key] = append(index.byName[key], model.ID)
		switch model.AssetType {
		case "STOCK", securityAssetTypeHKStock:
			index.stocks = append(index.stocks, newIndexedName(model))
		case "SECTOR":
			index.sectors = append(index.sectors, newIndexedName(model))
		case "ETF":
			etfCodes = append(etfCodes, model.TSCode)
		}
	}
	for _, alias := range aliases {
		if _, ok := index.byID[alias.SecurityMasterID]; ok {
			index.byAlias[alias.NormalizedAlias] = append(index.byAlias[alias.NormalizedAlias], alias.SecurityMasterID)
		}
	}
	amounts := map[string]float64{}
	if latest, err := dal.StockDailyQuotes.QueryLatestTradeDate(ctx, s.db, MarketDataSourceTushare); err == nil {
		if amounts, err = dal.StockDailyQuotes.QueryAmountsOnDate(ctx, s.db, etfCodes, MarketDataSourceTushare, latest); err != nil {
			return nil, fmt.Errorf("load ETF amounts for target suggestions: %w", err)
		}
	} else if !errors.Is(err, dal.ErrNotFound) {
		return nil, fmt.Errorf("find the latest quote session: %w", err)
	}
	for _, model := range models {
		if model.AssetType != "ETF" {
			continue
		}
		var raw struct {
			IndexName string `json:"index_name"`
			MgrName   string `json:"mgr_name"`
		}
		if len(model.RawJSON) > 0 {
			_ = json.Unmarshal(model.RawJSON, &raw)
		}
		index.etfs = append(index.etfs, indexedETF{model: model, folded: strings.ToLower(foldSecurityName(model.Name)), index: strings.ToLower(foldSecurityName(raw.IndexName)),
			manager: strings.ToLower(etfManagerShortName(raw.MgrName)), amount: amounts[model.TSCode]})
	}
	sort.SliceStable(index.etfs, func(i, j int) bool { return index.etfs[i].amount > index.etfs[j].amount })
	return index, nil
}

func (x *securityIndex) candidate(id int64, basis string) TargetCandidate {
	model := x.byID[id]
	return TargetCandidate{SecurityMasterID: model.ID, TSCode: model.TSCode, Name: model.Name, AssetType: model.AssetType, Basis: basis}
}

// preferDomestic applies the resolver's A/H rule to known names: an HK stock
// sharing its name with an A-share, ETF or board yields to it.
func (x *securityIndex) preferDomestic(ids []int64) []int64 {
	domestic := make([]int64, 0, len(ids))
	for _, id := range ids {
		if x.byID[id].AssetType != securityAssetTypeHKStock {
			domestic = append(domestic, id)
		}
	}
	if len(domestic) == 0 {
		return ids
	}
	return domestic
}

func (x *securityIndex) etfCandidate(etf indexedETF, basis string) TargetCandidate {
	candidate := x.candidate(etf.model.ID, basis)
	if etf.amount > 0 {
		amount := etf.amount
		candidate.Amount = &amount
	}
	return candidate
}

// suggest proposes securities for one written target. A name or alias the
// resolver already knows, or an embedded code, comes first; otherwise ETFs
// written as index+ETF(+manager), stocks whose name contains the target, and
// boards whose name contains it.
func (x *securityIndex) suggest(raw string) (string, []TargetCandidate) {
	folded := foldSecurityName(strings.TrimSpace(raw))
	key := NormalizeSecurityAlias(folded)
	known := x.preferDomestic(uniqueIDs(append(append([]int64{}, x.byName[key]...), x.byAlias[key]...)))
	if len(known) > 0 {
		candidates := make([]TargetCandidate, 0, len(known))
		for _, id := range known {
			basis := "ALIAS"
			if len(x.byName[key]) > 0 && containsID(x.byName[key], id) {
				basis = "NAME"
			}
			candidates = append(candidates, x.candidate(id, basis))
		}
		if len(candidates) == 1 {
			return TargetSuggestionResolvable, candidates
		}
		return TargetSuggestionCandidates, limitCandidates(candidates)
	}
	if code, residual, ok := findEmbeddedSecurityCode(folded); ok {
		for _, model := range x.byCode {
			if (model.TSCode == code.tsCode || (code.tsCode == "" && model.Symbol == code.symbol)) && embeddedCodeNameMatches(residual, model) {
				return TargetSuggestionResolvable, []TargetCandidate{x.candidate(model.ID, "CODE")}
			}
		}
	}
	lower := strings.ToLower(folded)
	var candidates []TargetCandidate
	if strings.Contains(lower, "etf") {
		candidates = x.etfCandidates(lower)
	} else if utf8.RuneCountInString(lower) >= 2 {
		// Investors shorten a name to its start or end (华胜 for 华胜天成, 茅台
		// for 贵州茅台); a word inside it (东海 in 山东海化) is a coincidence.
		var stocks []TargetCandidate
		for _, stock := range x.stocks {
			switch {
			case strings.HasPrefix(stock.folded, lower):
				stocks = append(stocks, x.candidate(stock.model.ID, "NAME_PREFIX"))
			case strings.HasSuffix(stock.folded, lower):
				stocks = append(stocks, x.candidate(stock.model.ID, "NAME_SUFFIX"))
			}
		}
		// A word inside many names (长城, 华东) names none of them.
		if len(stocks) <= maxTargetCandidates {
			candidates = append(candidates, stocks...)
		}
		for _, etf := range x.etfs {
			if etf.index != "" && strings.Contains(etf.index, lower) {
				candidates = append(candidates, x.etfCandidate(etf, "ETF_INDEX"))
				break
			}
		}
		var sectors []TargetCandidate
		for _, sector := range x.sectors {
			if strings.Contains(sector.folded, lower) {
				sectors = append(sectors, x.candidate(sector.model.ID, "SECTOR"))
			}
		}
		if len(sectors) <= maxTargetCandidates {
			candidates = append(candidates, sectors...)
		}
	}
	switch {
	case len(candidates) == 0:
		return TargetSuggestionNone, []TargetCandidate{}
	case len(candidates) == 1 && (candidates[0].Basis == "NAME_PREFIX" || candidates[0].Basis == "ETF_MANAGER"):
		return TargetSuggestionUnique, candidates
	default:
		// A suffix, an index proxy or a board needs the operator's judgment
		// even alone: 网安 ends 电科网安 but usually means the 网络安全 board.
		return TargetSuggestionCandidates, limitCandidates(candidates)
	}
}

// etfCandidates matches index+ETF(+manager) writing: ETFs whose tracked
// index the text contains, narrowed to the manager it names, busiest first.
// Without an index match, ETFs whose name holds every character of the text.
func (x *securityIndex) etfCandidates(text string) []TargetCandidate {
	core := strings.TrimSpace(strings.Replace(text, "etf", " ", 1))
	var byIndex []indexedETF
	for _, etf := range x.etfs {
		if etf.index != "" && strings.Contains(text, etf.index) {
			byIndex = append(byIndex, etf)
		}
	}
	if len(byIndex) > 0 {
		var managed []indexedETF
		for _, etf := range byIndex {
			if etf.manager != "" && strings.Contains(text, etf.manager) {
				managed = append(managed, etf)
			}
		}
		basis := "ETF_INDEX"
		// A feeder fund (联接基金) tracks the ETF but is another product.
		if len(managed) > 0 && !strings.Contains(text, "联接") {
			byIndex, basis = managed, "ETF_MANAGER"
		} else if len(managed) > 0 {
			byIndex = managed
		}
		candidates := make([]TargetCandidate, 0, len(byIndex))
		for _, etf := range byIndex {
			candidates = append(candidates, x.etfCandidate(etf, basis))
		}
		return candidates
	}
	var candidates []TargetCandidate
	for _, etf := range x.etfs {
		if core != "" && containsEveryRune(etf.folded+etf.index, strings.ReplaceAll(core, " ", "")) {
			candidates = append(candidates, x.etfCandidate(etf, "NAME_CONTAINS"))
		}
	}
	return candidates
}

func containsEveryRune(haystack string, needle string) bool {
	for _, r := range needle {
		if r >= '0' && r <= '9' {
			continue
		}
		if !strings.ContainsRune(haystack, r) {
			return false
		}
	}
	return needle != ""
}

func limitCandidates(candidates []TargetCandidate) []TargetCandidate {
	if len(candidates) > maxTargetCandidates {
		return candidates[:maxTargetCandidates]
	}
	return candidates
}

func uniqueIDs(values []int64) []int64 {
	seen := map[int64]struct{}{}
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; !ok {
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

func containsID(values []int64, id int64) bool {
	for _, value := range values {
		if value == id {
			return true
		}
	}
	return false
}

// SearchSecurities lets the operator pick a security that no suggestion
// offered: active listed stocks, ETFs and boards by name or code.
func (s *TargetGovernanceService) SearchSecurities(ctx context.Context, query string) ([]TargetCandidate, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 1 {
		return []TargetCandidate{}, nil
	}
	var models []db_model.SecurityMaster
	like := "%" + query + "%"
	err := s.db.WithContext(ctx).
		Where("is_active = ? AND list_status = ? AND asset_type IN ?", true, "L", governanceAssetTypes).
		Where("name LIKE ? OR ts_code LIKE ? OR symbol = ?", like, strings.ToUpper(query)+"%", query).
		Order("asset_type ASC, ts_code ASC").
		Limit(20).
		Find(&models).Error
	if err != nil {
		return nil, fmt.Errorf("search securities: %w", err)
	}
	result := make([]TargetCandidate, 0, len(models))
	for _, model := range models {
		result = append(result, TargetCandidate{SecurityMasterID: model.ID, TSCode: model.TSCode, Name: model.Name, AssetType: model.AssetType, Basis: "SEARCH"})
	}
	return result, nil
}

type TargetDecisionItem struct {
	NormalizedTarget string `json:"normalized_target"`
	// Action is ALIAS (with SecurityMasterID), SUPPLEMENTED, NON_TARGET or RESET.
	Action           string `json:"action"`
	SecurityMasterID int64  `json:"security_master_id,omitempty"`
}

type TargetDecisionRequest struct {
	Items []TargetDecisionItem `json:"items"`
}

type TargetDecisionSkip struct {
	NormalizedTarget string `json:"normalized_target"`
	Reason           string `json:"reason"`
}

type TargetDecisionResponse struct {
	Applied         int                  `json:"applied"`
	Skipped         []TargetDecisionSkip `json:"skipped"`
	Documents       int                  `json:"documents"`
	SupplementRunID *int64               `json:"supplement_run_id,omitempty"`
}

// Decide records the operator's decisions in one transaction and queues one
// supplement for every document the mapped or resolvable names left without
// a recommendation. An item that cannot apply is skipped with its reason.
func (s *TargetGovernanceService) Decide(ctx context.Context, request TargetDecisionRequest) (*TargetDecisionResponse, error) {
	if len(request.Items) == 0 || len(request.Items) > maxTargetDecisionItems {
		return nil, fmt.Errorf("%w: between 1 and %d items per request", ErrInvalidTargetDecision, maxTargetDecisionItems)
	}
	response := &TargetDecisionResponse{Skipped: []TargetDecisionSkip{}}
	var supplemented []string
	documentSet := map[int64]struct{}{}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, item := range request.Items {
			target := strings.TrimSpace(item.NormalizedTarget)
			reason, documents, err := s.applyDecision(ctx, tx, target, item)
			if err != nil {
				return err
			}
			if reason != "" {
				response.Skipped = append(response.Skipped, TargetDecisionSkip{NormalizedTarget: target, Reason: reason})
				continue
			}
			response.Applied++
			if len(documents) > 0 {
				supplemented = append(supplemented, target)
			}
			for _, id := range documents {
				documentSet[id] = struct{}{}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(documentSet) == 0 {
		return response, nil
	}
	documentIDs := make([]int64, 0, len(documentSet))
	for id := range documentSet {
		documentIDs = append(documentIDs, id)
	}
	sort.Slice(documentIDs, func(i, j int) bool { return documentIDs[i] < documentIDs[j] })
	now := s.now()
	_, run, err := s.tasks.Enqueue(ctx, domain.ScheduledTaskTypeTargetSupplement, "manual-"+now.UTC().Format("20060102T150405.000000000Z"), now,
		TargetSupplementInput{DocumentIDs: documentIDs, Targets: supplemented, Manual: true})
	if err != nil {
		return nil, fmt.Errorf("decisions saved but queueing the supplement failed: %w", err)
	}
	if err := s.db.WithContext(ctx).Model(&db_model.TargetGovernanceDecision{}).
		Where("normalized_target IN ?", supplemented).
		Updates(map[string]any{"supplement_task_run_id": run.ID, "updated_at": now.UTC()}).Error; err != nil {
		return nil, fmt.Errorf("link decisions to supplement run %d: %w", run.ID, err)
	}
	response.Documents, response.SupplementRunID = len(documentIDs), &run.ID
	return response, nil
}

// applyDecision applies one item and returns the documents to supplement, or
// why the item was skipped.
func (s *TargetGovernanceService) applyDecision(ctx context.Context, tx *gorm.DB, target string, item TargetDecisionItem) (string, []int64, error) {
	if target == "" {
		return "", nil, fmt.Errorf("%w: normalized_target is required", ErrInvalidTargetDecision)
	}
	now := s.now().UTC()
	var existing db_model.TargetGovernanceDecision
	found := true
	if err := tx.WithContext(ctx).Where("normalized_target = ?", target).First(&existing).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		found = false
	} else if err != nil {
		return "", nil, fmt.Errorf("load decision for %q: %w", target, err)
	}
	if item.Action == TargetActionReset {
		if !found {
			return "没有可撤销的决定", nil, nil
		}
		if existing.Decision == TargetDecisionAlias && existing.SecurityMasterID != nil {
			// Later analyses stop using the alias; recommendations already
			// supplemented stay, as every recorded recommendation does.
			if err := tx.WithContext(ctx).Model(&db_model.SecurityAlias{}).
				Where("normalized_alias = ? AND security_master_id = ? AND alias_type = ?", governanceAliasKey(existing.RawTarget), *existing.SecurityMasterID, securityAliasTypeGovernance).
				Updates(map[string]any{"is_active": false, "updated_at": now}).Error; err != nil {
				return "", nil, fmt.Errorf("deactivate alias of %q: %w", target, err)
			}
		}
		return "", nil, tx.WithContext(ctx).Delete(&existing).Error
	}
	var raw struct{ RawTarget string }
	if err := tx.WithContext(ctx).Table("untrackable_targets").Select("MIN(raw_target) AS raw_target").
		Where("normalized_target = ? AND is_active = ?", target, true).Scan(&raw).Error; err != nil {
		return "", nil, fmt.Errorf("load raw target %q: %w", target, err)
	}
	if raw.RawTarget == "" {
		return "已没有未追踪的记录", nil, nil
	}
	decision := db_model.TargetGovernanceDecision{NormalizedTarget: target, RawTarget: raw.RawTarget, CreatedAt: now, UpdatedAt: now}
	switch item.Action {
	case TargetDecisionNonTarget:
		decision.Decision = TargetDecisionNonTarget
	case TargetDecisionSupplemented:
		decision.Decision = TargetDecisionSupplemented
	case TargetDecisionAlias:
		security, err := dal.SecurityMasters.QueryByID(ctx, tx, item.SecurityMasterID)
		if errors.Is(err, dal.ErrNotFound) || (err == nil && (!security.IsActive || !containsString(governanceAssetTypes, security.AssetType))) {
			return "标的不存在或不可追踪", nil, nil
		}
		if err != nil {
			return "", nil, fmt.Errorf("load security %d: %w", item.SecurityMasterID, err)
		}
		key := governanceAliasKey(raw.RawTarget)
		var named int64
		if err := tx.WithContext(ctx).Model(&db_model.SecurityMaster{}).
			Where("is_active = ? AND id <> ? AND name IN ?", true, security.ID, []string{strings.TrimSpace(raw.RawTarget), foldSecurityName(strings.TrimSpace(raw.RawTarget))}).
			Count(&named).Error; err != nil {
			return "", nil, fmt.Errorf("check names of %q: %w", target, err)
		}
		if named > 0 {
			return "这个名字是另一只证券的名称，映射会让它变成多义", nil, nil
		}
		var others []db_model.SecurityAlias
		if err := tx.WithContext(ctx).Where("normalized_alias = ? AND is_active = ? AND security_master_id <> ?", key, true, security.ID).Find(&others).Error; err != nil {
			return "", nil, fmt.Errorf("check aliases of %q: %w", target, err)
		}
		if len(others) > 0 {
			return "这个名字已有别名指向其他标的，映射会让它变成多义", nil, nil
		}
		// A reset leaves the alias row inactive; mapping again reactivates it.
		reactivated := tx.WithContext(ctx).Model(&db_model.SecurityAlias{}).
			Where("normalized_alias = ? AND security_master_id = ? AND alias_type = ?", key, security.ID, securityAliasTypeGovernance).
			Updates(map[string]any{"is_active": true, "updated_at": now})
		if reactivated.Error != nil {
			return "", nil, fmt.Errorf("reactivate alias for %q: %w", target, reactivated.Error)
		}
		if reactivated.RowsAffected == 0 {
			if err := dal.SecurityAliases.Create(ctx, tx, &db_model.SecurityAlias{
				SecurityMasterID: security.ID, AliasName: raw.RawTarget, NormalizedAlias: key, AliasType: securityAliasTypeGovernance,
				Source: targetGovernanceSource, Confidence: 1, IsActive: true,
			}); err != nil {
				return "", nil, fmt.Errorf("create alias for %q: %w", target, err)
			}
		}
		decision.Decision = TargetDecisionAlias
		decision.SecurityMasterID, decision.TSCode, decision.SecurityName = &security.ID, security.TSCode, security.Name
	default:
		return "", nil, fmt.Errorf("%w: unknown action %q", ErrInvalidTargetDecision, item.Action)
	}
	err := tx.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "normalized_target"}},
		DoUpdates: clause.AssignmentColumns([]string{"raw_target", "decision", "security_master_id", "ts_code", "security_name", "updated_at"}),
	}).Omit("id").Create(&decision).Error
	if err != nil {
		return "", nil, fmt.Errorf("save decision for %q: %w", target, err)
	}
	if decision.Decision == TargetDecisionNonTarget {
		return "", nil, nil
	}
	var documents []int64
	if err := tx.WithContext(ctx).Table("untrackable_targets").Distinct("document_id").
		Where("normalized_target = ? AND is_active = ?", target, true).Order("document_id").Pluck("document_id", &documents).Error; err != nil {
		return "", nil, fmt.Errorf("list documents of %q: %w", target, err)
	}
	return "", documents, nil
}

// governanceAliasKey is how the resolver looks the written name up.
func governanceAliasKey(raw string) string {
	return NormalizeSecurityAlias(foldSecurityName(strings.TrimSpace(raw)))
}

// TargetSupplementInput is the target supplement task input.
type TargetSupplementInput struct {
	DocumentIDs []int64  `json:"document_ids"`
	Targets     []string `json:"targets,omitempty"`
	Manual      bool     `json:"manual,omitempty"`
}

type TargetSupplementOutput struct {
	Documents        int      `json:"documents"`
	Supplemented     int      `json:"supplemented"`
	Added            int      `json:"added"`
	Unchanged        int      `json:"unchanged"`
	Failed           int      `json:"failed"`
	Errors           []string `json:"errors,omitempty"`
	EvaluationRunIDs []int64  `json:"evaluation_run_ids"`
}

const maxSupplementErrors = 20

// HandleSupplementTask supplements processing.supplement_concurrency
// documents at a time, each worker starting its next document only while the
// process-wide LLM pool has a free slot nobody waits for, so scheduled
// ingestion keeps priority. It then queues the evaluation of every document
// that gained a recommendation.
func (s *TargetGovernanceService) HandleSupplementTask(ctx context.Context, rawInput json.RawMessage) (any, error) {
	var input TargetSupplementInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return nil, fmt.Errorf("decode target supplement input: %w", err)
	}
	concurrency := defaultTargetSupplementConcurrency
	if cfg := s.runtime.Config(); cfg != nil && cfg.Processing.SupplementConcurrency > 0 {
		concurrency = cfg.Processing.SupplementConcurrency
	}
	output := TargetSupplementOutput{Documents: len(input.DocumentIDs), EvaluationRunIDs: []int64{}}
	var mu sync.Mutex
	var added []int64
	work := make(chan int64)
	var wait sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for id := range work {
				var result *DocumentSupplementResult
				err := s.documents.WaitForIdleAnalysisSlot(ctx)
				if err == nil {
					result, err = s.documents.SupplementParsedDocument(ctx, id, nil)
				}
				mu.Lock()
				switch {
				case err != nil:
					output.Failed++
					if len(output.Errors) < maxSupplementErrors {
						output.Errors = append(output.Errors, fmt.Sprintf("document %d: %s", id, truncateRunes(err.Error(), 200)))
					}
				case len(result.Added) > 0:
					output.Supplemented++
					output.Added += len(result.Added)
					added = append(added, id)
				default:
					output.Unchanged++
				}
				mu.Unlock()
			}
		}()
	}
	for _, id := range input.DocumentIDs {
		select {
		case work <- id:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(work)
	wait.Wait()
	if err := ctx.Err(); err != nil {
		return output, err
	}
	sort.Slice(added, func(i, j int) bool { return added[i] < added[j] })
	onlyActive := false
	for start := 0; start < len(added); start += targetEvaluationBatch {
		end := min(start+targetEvaluationBatch, len(added))
		run, err := s.evaluation.CreateRun(ctx, RecommendationEvaluationRequest{DocumentIDs: added[start:end], OnlyActive: &onlyActive, ExcludeSuperseded: true})
		if err != nil {
			return output, fmt.Errorf("queue evaluation of supplemented documents: %w", err)
		}
		output.EvaluationRunIDs = append(output.EvaluationRunIDs, run.RunID)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "target supplement finished", "documents", output.Documents, "supplemented", output.Supplemented, "added", output.Added, "failed", output.Failed)
	}
	return output, nil
}
