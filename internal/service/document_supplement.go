package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/llm"

	"gorm.io/gorm"
)

var (
	ErrDocumentSupplementNotAllowed   = errors.New("只有分析已完成（PLANNED 或 INVALID）的文档可以补充分析")
	ErrDocumentSupplementNoParsedText = errors.New("文档没有可复用的解析文本，无法补充分析")
)

const analysisOperationSupplement = "supplement"

// A RUNNING resolution run older than the analysis budget plus this grace was
// left by a process that stopped mid-analysis; it cannot still be writing.
const orphanedAnalysisRunGrace = 5 * time.Minute

// analysisOperationContextKey names a non-default analysis operation in the
// resolution run's metadata, such as a supplement.
type analysisOperationContextKey struct{}

// DocumentSupplementResult reports a supplement. Added lists securities that
// gained a recommendation; Kept lists ones the rerun found again that the
// document already recommended, which stay exactly as they were; Ignored lists
// other securities the rerun found, which are not added.
type DocumentSupplementResult struct {
	DocumentID      int64    `json:"document_id"`
	Status          string   `json:"status"`
	TradeDate       string   `json:"trade_date"`
	ResolutionRunID int64    `json:"resolution_run_id,omitempty"`
	Added           []string `json:"added"`
	Kept            []string `json:"kept"`
	Ignored         []string `json:"ignored"`
	Note            string   `json:"note,omitempty"`
}

type documentSupplement struct {
	document *domain.Document
	status   string
	date     time.Time
	parseRun *domain.ParseRun
	covered  map[string]struct{}
	// gaps maps each security that an open untrackable target of the document
	// now resolves to onto those targets' IDs.
	gaps map[string][]int64
	// settled are open untrackable targets that now resolve to a security the
	// document already recommends.
	settled []int64
}

// SupplementParsedDocument fills a finished document's gaps after the security
// master learned new names: when one of its recorded untrackable targets now
// resolves to a security it does not recommend yet, the saved text is analyzed
// again and that security's recommendation is added. A normal reanalysis
// replaces every plan, which deletes the document's recommendation events with
// their evaluation metrics and rewrites them from one more model run. Here
// existing plans and events are never deleted or changed, and securities the
// rerun finds outside the gaps are not added, so model variance can neither
// alter nor pile onto history. A gap the rerun misses stays recorded for a
// later supplement; a document without gaps is not analyzed at all.
func (s *DocumentService) SupplementParsedDocument(ctx context.Context, id int64, requestedDate *time.Time) (*DocumentSupplementResult, error) {
	release, err := s.acquireDocumentAnalysis(id)
	if err != nil {
		return nil, err
	}
	defer release()
	job, err := s.prepareDocumentSupplement(ctx, id, requestedDate)
	if err != nil {
		return nil, err
	}
	return s.runDocumentSupplement(ctx, job)
}

// WaitForIdleAnalysisSlot blocks until a document analysis could start
// without taking a slot that scheduled work is waiting for.
func (s *DocumentService) WaitForIdleAnalysisSlot(ctx context.Context) error {
	return s.processing.WaitForIdleLLM(ctx, time.Second)
}

func (s *DocumentService) prepareDocumentSupplement(ctx context.Context, id int64, requestedDate *time.Time) (*documentSupplement, error) {
	model, err := dal.Documents.QueryMetadataByID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if model.Status != string(domain.DocumentStatusPlanned) && model.Status != string(domain.DocumentStatusInvalid) {
		return nil, ErrDocumentSupplementNotAllowed
	}
	runs, err := dal.InstrumentResolutionRuns.QueryByDocumentID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	budget, now := analysisBudget(s.currentConfig()), time.Now()
	for _, run := range runs {
		if liveAnalysisRun(run, budget, now) {
			return nil, ErrDocumentAnalysisBusy
		}
	}
	sources, err := dal.ExternalDocumentIngestions.QueryByDocumentID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	date, err := retryDocumentDate(runs, sources, requestedDate)
	if err != nil {
		return nil, err
	}
	events, err := dal.RecommendationEvents.QueryByDocumentID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	plans, err := dal.TradeCandidatePlans.QueryByDocumentID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	covered, err := documentCoverage(events, plans, date)
	if err != nil {
		return nil, err
	}
	gaps, settled, err := s.documentGaps(ctx, id, covered)
	if err != nil {
		return nil, err
	}
	cached, err := dal.ParseRuns.QueryLatestParsedByDocumentID(ctx, s.db, id)
	if errors.Is(err, dal.ErrNotFound) {
		return nil, ErrDocumentSupplementNoParsedText
	}
	if err != nil {
		return nil, err
	}
	parseRun, err := reusableParsedRun(cached, id)
	if err != nil {
		return nil, err
	}
	if parseRun == nil {
		return nil, ErrDocumentSupplementNoParsedText
	}
	return &documentSupplement{document: mapDocument(model), status: model.Status, date: date, parseRun: parseRun, covered: covered, gaps: gaps, settled: settled}, nil
}

// documentGaps resolves the document's open untrackable targets with the
// current security master, exactly as an analysis would.
func (s *DocumentService) documentGaps(ctx context.Context, id int64, covered map[string]struct{}) (map[string][]int64, []int64, error) {
	targets, err := dal.UntrackableTargets.QueryActiveByDocumentID(ctx, s.db, id)
	if err != nil {
		return nil, nil, err
	}
	gaps := make(map[string][]int64)
	var settled []int64
	for _, target := range targets {
		item, resolution, err := s.assembler.assembleOne(ctx, domain.PlanIntent{Symbol: target.RawTarget})
		if err != nil {
			if supplementFoundNothing([]domain.InstrumentResolution{resolution}) {
				continue
			}
			return nil, nil, err
		}
		code := normalizeCoveredSymbol(item.TSCode)
		if _, ok := covered[code]; ok {
			settled = append(settled, target.ID)
			continue
		}
		gaps[code] = append(gaps[code], target.ID)
	}
	return gaps, settled, nil
}

func liveAnalysisRun(run db_model.InstrumentResolutionRun, budget time.Duration, now time.Time) bool {
	if run.Status != string(domain.ResolutionRunStatusRunning) {
		return false
	}
	return budget <= 0 || now.Sub(run.StartedAt) < budget+orphanedAnalysisRunGrace
}

// documentCoverage lists the securities a document already recommends. They
// all carry the document's recommendation date, which a supplement must keep.
func documentCoverage(events []db_model.RecommendationEvent, plans []db_model.TradeCandidatePlan, date time.Time) (map[string]struct{}, error) {
	day := date.Format(time.DateOnly)
	covered := make(map[string]struct{}, len(events)+len(plans))
	for _, event := range events {
		if event.Status == string(domain.RecommendationEventStatusSuperseded) {
			continue
		}
		if event.RecommendDate.Format(time.DateOnly) != day {
			return nil, ErrDocumentRetryDateConflict
		}
		covered[normalizeCoveredSymbol(event.Symbol)] = struct{}{}
	}
	for _, plan := range plans {
		if plan.TradeDate.Format(time.DateOnly) != day {
			return nil, ErrDocumentRetryDateConflict
		}
		covered[normalizeCoveredSymbol(plan.Symbol)] = struct{}{}
	}
	return covered, nil
}

func normalizeCoveredSymbol(value string) string {
	return strings.ToUpper(strings.TrimSpace(value))
}

// splitSupplementIntents keeps the first intent for each gap. A covered security
// is kept as recorded, whatever direction or thesis the rerun gives it, and any
// other security the rerun finds is ignored.
func splitSupplementIntents(trackable []domain.TrackablePlanIntent, covered map[string]struct{}, gaps map[string][]int64) ([]domain.TrackablePlanIntent, []string, []string) {
	added := make([]domain.TrackablePlanIntent, 0, len(trackable))
	adding := make(map[string]struct{}, len(trackable))
	kept := make([]string, 0, len(trackable))
	ignored := make([]string, 0, len(trackable))
	for _, intent := range trackable {
		code := normalizeCoveredSymbol(intent.TSCode)
		if _, ok := covered[code]; ok {
			kept = append(kept, code)
			continue
		}
		if _, ok := gaps[code]; !ok {
			ignored = append(ignored, code)
			continue
		}
		if _, ok := adding[code]; ok {
			continue
		}
		adding[code] = struct{}{}
		added = append(added, intent)
	}
	return added, uniqueStrings(kept), uniqueStrings(ignored)
}

// supplementFoundNothing reports a rerun whose targets were all unresolved,
// ambiguous or untrackable: a content outcome, unlike a lookup failure.
func supplementFoundNothing(resolutions []domain.InstrumentResolution) bool {
	if len(resolutions) == 0 {
		return false
	}
	for _, resolution := range resolutions {
		switch resolution.Status {
		case domain.InstrumentResolutionStatusAmbiguous, domain.InstrumentResolutionStatusUntrackable:
		case domain.InstrumentResolutionStatusNotFound:
			if strings.TrimSpace(resolution.Reason) != "no active security matched" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (s *DocumentService) runDocumentSupplement(ctx context.Context, job *documentSupplement) (*DocumentSupplementResult, error) {
	cfg := s.currentConfig()
	if budget := analysisBudget(cfg); budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	ctx = domain.ContextWithTradeDate(ctx, job.date)
	ctx = context.WithValue(ctx, analysisOperationContextKey{}, analysisOperationSupplement)
	result := &DocumentSupplementResult{DocumentID: job.document.ID, Status: job.status, TradeDate: job.date.Format(time.DateOnly), Added: []string{}, Kept: []string{}, Ignored: []string{}}
	if len(job.gaps) == 0 {
		if err := dal.UntrackableTargets.DeactivateByIDs(ctx, s.db, job.document.ID, job.settled); err != nil {
			return nil, err
		}
		result.Note = "no untrackable target resolves to a new security"
		return result, nil
	}

	run, err := s.observer.Start(ctx, s.db, job.document, job.parseRun)
	if err != nil {
		return nil, err
	}
	if run != nil {
		result.ResolutionRunID = run.ID
	}
	// Record the outcome even when the analysis budget ran out, so the run does
	// not stay RUNNING and block the next attempt.
	finishFailed := func(analysis AnalysisObservation, intents []domain.PlanIntent, resolutions []domain.InstrumentResolution, cause error, errorCode string) error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return s.observer.FinishFailed(cleanup, s.db, run, analysis, intents, resolutions, cause, errorCode)
	}

	var analysis AnalysisObservation
	releaseLLM, err := s.processing.AcquireLLM(ctx)
	if err != nil {
		analysis = AnalysisObservation{AgentMode: observationAgentMode(cfg), Route: string(domain.ResolutionRouteLocalOnly)}
	} else {
		analysis, err = s.analyzeWithObservation(ctx, *job.document, *job.parseRun)
		releaseLLM()
	}
	intents := analysis.Intents
	if err != nil {
		if obsErr := finishFailed(analysis, intents, nil, err, ""); obsErr != nil {
			return nil, obsErr
		}
		if documentStatusAfterAnalyzerFailure(analysis, err) == domain.DocumentStatusInvalid {
			result.Note = "rerun extracted no recommendation"
			return result, nil
		}
		return nil, err
	}
	if len(intents) == 0 {
		if obsErr := finishFailed(analysis, intents, nil, errors.New("no plan intents to assemble"), "NO_PLAN_INTENT"); obsErr != nil {
			return nil, obsErr
		}
		result.Note = "rerun extracted no recommendation"
		return result, nil
	}
	for _, intent := range intents {
		if err := llm.ValidateIntent(intent); err != nil {
			err = fmt.Errorf("invalid plan intent: %w", err)
			if obsErr := finishFailed(analysis, intents, nil, err, "INVALID_PLAN_INTENT"); obsErr != nil {
				return nil, obsErr
			}
			return nil, err
		}
	}
	trackable, resolutions, err := s.assembler.Assemble(ctx, intents)
	if err != nil {
		if obsErr := finishFailed(analysis, intents, resolutions, err, ""); obsErr != nil {
			return nil, obsErr
		}
		if supplementFoundNothing(resolutions) {
			result.Note = "rerun resolved no trackable target"
			return result, nil
		}
		return nil, err
	}
	added, kept, ignored := splitSupplementIntents(trackable, job.covered, job.gaps)
	result.Kept, result.Ignored = kept, ignored

	err = s.runDocumentTransaction(ctx, job.document.ID, "supplement", func(tx *gorm.DB) error {
		codes := make([]string, 0, len(added))
		plans := make([]domain.CandidatePlan, 0, len(added))
		closed := append([]int64(nil), job.settled...)
		for _, intent := range added {
			if eventOnlyIntent(intent) {
				if _, err := s.upsertRecommendationEventForTrackedIntent(ctx, tx, *job.document, job.parseRun.ID, intent, job.date); err != nil {
					return err
				}
			} else {
				plan := s.rules.Generate(intent, cfg.Rules, job.date, cfg.Meta.ConfigVersion)
				plan.DocumentID, plan.ParseRunID = job.document.ID, job.parseRun.ID
				item, err := s.createPlanWithRecommendation(ctx, tx, *job.document, plan)
				if err != nil {
					return err
				}
				plans = append(plans, *item)
			}
			codes = append(codes, normalizeCoveredSymbol(intent.TSCode))
			closed = append(closed, job.gaps[normalizeCoveredSymbol(intent.TSCode)]...)
		}
		if err := s.observer.FinishSucceeded(ctx, tx, run, analysis, intents, resolutions, plans); err != nil {
			return err
		}
		if err := dal.UntrackableTargets.DeactivateByIDs(ctx, tx, job.document.ID, closed); err != nil {
			return err
		}
		if len(codes) > 0 && job.status == string(domain.DocumentStatusInvalid) {
			if err := dal.Documents.UpdateStatusByID(ctx, tx, job.document.ID, string(domain.DocumentStatusPlanned)); err != nil {
				return err
			}
		}
		result.Added = codes
		return nil
	})
	if err != nil {
		if obsErr := finishFailed(analysis, intents, resolutions, err, "PERSIST_FAILED"); obsErr != nil {
			return nil, obsErr
		}
		return nil, err
	}
	if len(result.Added) > 0 {
		result.Status = string(domain.DocumentStatusPlanned)
	} else {
		result.Note = "rerun did not find the untrackable targets again"
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "document supplement completed", "document_id", job.document.ID, "trade_date", result.TradeDate, "added", result.Added, "kept", result.Kept, "ignored", result.Ignored)
	}
	return result, nil
}
