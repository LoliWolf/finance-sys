package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"finance-sys/internal/domain"
	"finance-sys/internal/llm"
)

// DryRunInput is a text to analyse like an ingested document without storing
// anything, such as a candidate blogger's sample post.
type DryRunInput struct {
	FileName    string
	Title       string
	Author      string
	Institution string
	Content     []byte
	// TradeDate is the recommendation date the analysis assumes; zero means
	// the configured trade date of today.
	TradeDate time.Time
}

// DryRunResult is what extraction and instrument resolution made of the
// text. Trackable is empty when the text has no recommendation, which is not
// an error.
type DryRunResult struct {
	Intents      []domain.PlanIntent
	Trackable    []domain.TrackablePlanIntent
	Resolutions  []domain.InstrumentResolution
	AgentVersion string
}

// DryRunAnalysis parses, extracts and resolves a text exactly like an
// ingested document and inside the same global model limits, but writes
// nothing: no document, parse run, resolution run, plan, recommendation event
// or statistic. Outcomes that would leave a document INVALID come back as an
// empty result; those that would leave it FAILED come back as errors.
func (s *DocumentService) DryRunAnalysis(ctx context.Context, input DryRunInput) (*DryRunResult, error) {
	cfg := s.currentConfig()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	if budget := analysisBudget(cfg); budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	tradeDate := input.TradeDate
	if tradeDate.IsZero() {
		tradeDate = s.tradeDate(cfg)
	}
	ctx = domain.ContextWithTradeDate(ctx, tradeDate)
	documentCfg := cfg.Document
	documentCfg.PDFUseOCR = false
	parsed, err := s.parser.Parse(ctx, input.FileName, input.Content, documentCfg)
	if err == nil && parsed.Status == domain.ParseRunStatusFailed {
		err = errors.New(parsed.ErrorMessage)
	}
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", input.FileName, err)
	}
	result := &DryRunResult{}
	if !parseRunHasAnalyzableText(parsed) {
		return result, nil
	}
	document := domain.Document{Author: input.Author, Institution: input.Institution, Title: input.Title, FileName: input.FileName}
	release, err := s.processing.AcquireLLM(ctx)
	if err != nil {
		return nil, err
	}
	analysis, err := s.analyzeWithObservation(ctx, document, parsed)
	release()
	if analysis.AgentResponse != nil {
		result.AgentVersion = analysis.AgentResponse.AgentVersion
	}
	if err != nil {
		if documentStatusAfterAnalyzerFailure(analysis, err) == domain.DocumentStatusInvalid {
			return result, nil
		}
		return nil, err
	}
	for _, intent := range analysis.Intents {
		if err := llm.ValidateIntent(intent); err != nil {
			return nil, fmt.Errorf("invalid plan intent: %w", err)
		}
	}
	result.Intents = analysis.Intents
	trackable, resolutions, err := s.assembler.Assemble(ctx, analysis.Intents)
	result.Resolutions = resolutions
	if err != nil {
		if documentStatusAfterAnalysisFailure(resolutions, err) == domain.DocumentStatusInvalid {
			return result, nil
		}
		return nil, err
	}
	result.Trackable = trackable
	return result, nil
}
