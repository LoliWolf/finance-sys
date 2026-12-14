package agentclient

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/utils"
)

type Analyzer struct {
	runtime *config.Runtime
	client  *Client
	logger  *slog.Logger
}

func NewAnalyzer(runtime *config.Runtime, logger *slog.Logger) *Analyzer {
	return &Analyzer{
		runtime: runtime,
		client:  NewClient(nil, logger),
		logger:  logger,
	}
}

func NewAnalyzerWithClient(runtime *config.Runtime, client *Client, logger *slog.Logger) *Analyzer {
	if client == nil {
		client = NewClient(nil, logger)
	}
	return &Analyzer{runtime: runtime, client: client, logger: logger}
}

func (a *Analyzer) Analyze(ctx context.Context, document domain.Document, parsed domain.ParseRun) ([]domain.PlanIntent, error) {
	intents, _, err := a.AnalyzeWithResponse(ctx, document, parsed)
	return intents, err
}

func (a *Analyzer) AnalyzeWithResponse(ctx context.Context, document domain.Document, parsed domain.ParseRun) ([]domain.PlanIntent, *ResolveDocumentResponse, error) {
	cfg := a.runtime.Config()
	if cfg == nil {
		return nil, nil, fmt.Errorf("config runtime unavailable")
	}
	if !cfg.Agent.Enabled {
		return nil, nil, fmt.Errorf("agent analyzer disabled")
	}
	request := buildResolveDocumentRequest(ctx, document, parsed, cfg)
	if a.logger != nil {
		a.logger.InfoContext(ctx, "agent analyze start", "document_id", document.ID, "parse_run_id", parsed.ID, "chunk_count", len(request.Chunks), "endpoint", cfg.Agent.Endpoint)
	}

	response, err := a.client.ResolveDocument(ctx, cfg.Agent, request)
	if err != nil {
		return nil, nil, err
	}
	if err := ValidateResponse(response, cfg.Agent.SchemaVersion); err != nil {
		if warnings := strings.TrimSpace(strings.Join(response.Warnings, "; ")); warnings != "" {
			err = fmt.Errorf("%w: %s", err, warnings)
		}
		return nil, response, err
	}
	intents, err := responseToPlanIntents(document, response)
	if err != nil {
		return nil, response, err
	}
	if a.logger != nil {
		a.logger.InfoContext(ctx, "agent analyze completed", "document_id", document.ID, "parse_run_id", parsed.ID, "agent_status", response.Status, "agent_version", response.AgentVersion, "extracted_author", response.ExtractedAuthor, "skill_name", response.Debug.SkillName, "skill_version", response.Debug.SkillVersion, "skill_hash", response.Debug.SkillHash, "raw_intent_count", len(response.RawIntents), "candidate_plan_input_count", len(response.CandidatePlanInput), "untrackable_count", len(response.UntrackableTargets), "intent_count", len(intents))
	}
	return intents, response, nil
}

func buildResolveDocumentRequest(ctx context.Context, document domain.Document, parsed domain.ParseRun, cfg *config.Config) ResolveDocumentRequest {
	chunks := parsed.Chunks
	if len(chunks) == 0 && strings.TrimSpace(parsed.CleanedText) != "" {
		chunks = []domain.Chunk{{Index: 0, Text: parsed.CleanedText}}
	}
	agentChunks := make([]AgentDocumentChunk, 0, len(chunks))
	for _, chunk := range chunks {
		agentChunks = append(agentChunks, AgentDocumentChunk{
			ChunkIndex: chunk.Index,
			Text:       chunk.Text,
		})
	}
	tradeDate := agentTradeDate(cfg)
	if override, ok := domain.TradeDateFromContext(ctx); ok {
		tradeDate = override
	}
	return ResolveDocumentRequest{
		SchemaVersion: RequestSchemaVersion,
		RequestID:     fmt.Sprintf("doc-%d-parse-%d-%d", document.ID, parsed.ID, time.Now().UnixNano()),
		Document: AgentDocument{
			DocumentID:  document.ID,
			ParseRunID:  parsed.ID,
			Title:       document.Title,
			Author:      document.Author,
			Institution: document.Institution,
		},
		TradeDate: tradeDate.Format(time.DateOnly),
		Chunks:    agentChunks,
		Limits: AgentLimits{
			MaxIntents:            0, // Zero means unlimited; never silently discard long-document recommendations.
			MaxEvidencePerIntent:  4,
			MaxRisksPerIntent:     5,
			MaxUntrackableTargets: 0,
		},
	}
}

func agentTradeDate(cfg *config.Config) time.Time {
	loc := utils.MustLocation(cfg.Meta.Timezone)
	base := time.Now().In(loc)
	return time.Date(base.Year(), base.Month(), base.Day()+cfg.Rules.TradeDateOffsetDays, 0, 0, 0, 0, loc)
}

func responseToPlanIntents(document domain.Document, response *ResolveDocumentResponse) ([]domain.PlanIntent, error) {
	intents := make([]domain.PlanIntent, 0, len(response.CandidatePlanInput)+len(response.RawIntents))
	resolvedIntentIDs := make(map[string]struct{}, len(response.CandidatePlanInput))
	analyst := preferredAnalyst(document.Author, response.ExtractedAuthor)
	for _, item := range response.CandidatePlanInput {
		assetType, err := mapAgentAssetType(item.Security.AssetType)
		if err != nil {
			return nil, err
		}
		market, err := mapAgentMarket(item.Security.Market)
		if err != nil {
			return nil, err
		}
		intents = append(intents, domain.PlanIntent{
			Analyst:            analyst,
			Institution:        document.Institution,
			Symbol:             strings.ToUpper(strings.TrimSpace(item.Security.TSCode)),
			AssetType:          assetType,
			Market:             market,
			Direction:          item.Direction,
			ReferencePrice:     item.ReferencePrice,
			ReferencePriceNote: item.ReferencePriceNote,
			Thesis:             item.Thesis,
			Evidence:           item.Evidence,
			Risks:              item.Risks,
			Confidence:         item.Confidence,
			ParticipationType:  item.ParticipationType,
		})
		resolvedIntentIDs[strings.TrimSpace(item.IntentID)] = struct{}{}
	}

	for _, item := range response.RawIntents {
		if _, resolved := resolvedIntentIDs[strings.TrimSpace(item.IntentID)]; resolved {
			continue
		}
		intents = append(intents, domain.PlanIntent{
			Analyst:            analyst,
			Institution:        document.Institution,
			Symbol:             strings.TrimSpace(item.RawSymbol),
			Direction:          item.Direction,
			ReferencePrice:     item.ReferencePrice,
			ReferencePriceNote: item.ReferencePriceNote,
			Thesis:             item.Thesis,
			Evidence:           item.Evidence,
			Risks:              item.Risks,
			Confidence:         item.Confidence,
			ParticipationType:  item.ParticipationType,
		})
	}
	if len(intents) == 0 {
		return nil, fmt.Errorf("agent returned no plan intents")
	}
	return intents, nil
}

func preferredAnalyst(explicitAuthor string, extractedAuthor string) string {
	if value := strings.TrimSpace(explicitAuthor); value != "" {
		return value
	}
	return firstExtractedAuthor(extractedAuthor)
}

func firstExtractedAuthor(value string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(value), func(r rune) bool {
		switch r {
		case '、', ',', '，', ';', '；', '/', '&':
			return true
		default:
			return false
		}
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}

func mapAgentAssetType(value string) (domain.AssetType, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "STOCK", "A_SHARE", "ASHARE":
		return domain.AssetTypeAShare, nil
	case "ETF":
		return domain.AssetTypeETF, nil
	case "SECTOR":
		return domain.AssetTypeSector, nil
	case "HK_STOCK":
		return domain.AssetTypeHKStock, nil
	default:
		return "", fmt.Errorf("unsupported agent asset_type %q", value)
	}
}

func mapAgentMarket(value string) (domain.Market, error) {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "SH":
		return domain.MarketSH, nil
	case "SZ":
		return domain.MarketSZ, nil
	case "BJ":
		return domain.MarketBJ, nil
	case "DC":
		return domain.MarketDC, nil
	case "HK":
		return domain.MarketHK, nil
	default:
		return "", fmt.Errorf("unsupported agent market %q", value)
	}
}
