package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
)

var (
	securityTSCodeRe = regexp.MustCompile(`^(?:\d{6}\.(?:SH|SZ|BJ)|BK\d{4}\.DC|\d{5}\.HK)$`)
	securitySymbolRe = regexp.MustCompile(`^(?:\d{6}|BK\d{4}|\d{5})$`)
)

type SecurityService struct {
	db     *gorm.DB
	logger *slog.Logger
}

func NewSecurityService(db *gorm.DB, logger *slog.Logger) *SecurityService {
	return &SecurityService{db: db, logger: logger}
}

func NormalizeSecurityAlias(value string) string {
	fields := strings.Fields(strings.TrimSpace(value))
	return strings.ToLower(strings.Join(fields, " "))
}

func (s *SecurityService) Lookup(ctx context.Context, query string) (domain.SecurityLookupResult, error) {
	query = strings.TrimSpace(query)
	result := domain.SecurityLookupResult{
		Query:      query,
		Normalized: NormalizeSecurityAlias(query),
	}
	if query == "" {
		return result, nil
	}

	seenDirect := make(map[int64]struct{})
	seenAlias := make(map[int64]struct{})
	spellings := []string{query}
	// A full-width spelling (ＴＣＬ科技) must still find the half-width listed name.
	if folded := foldSecurityName(query); folded != "" && folded != query {
		spellings = append(spellings, folded)
	}
	for _, spelling := range spellings {
		if err := s.lookupSpelling(ctx, spelling, &result, seenDirect, seenAlias); err != nil {
			return result, err
		}
	}
	if result.Empty() {
		matches, err := s.lookupEmbeddedCode(ctx, foldSecurityName(query))
		if err != nil {
			return result, err
		}
		result.CodeMatches = matches
	}

	if s.logger != nil {
		s.logger.InfoContext(ctx, "security lookup completed", "query", query, "direct_count", len(result.DirectMatches), "alias_count", len(result.AliasMatches), "code_count", len(result.CodeMatches))
	}
	return result, nil
}

func (s *SecurityService) lookupSpelling(ctx context.Context, query string, result *domain.SecurityLookupResult, seenDirect map[int64]struct{}, seenAlias map[int64]struct{}) error {
	addDirect := func(rows []db_model.SecurityMaster) {
		for i := range rows {
			if !isActiveSecurity(rows[i]) {
				continue
			}
			if _, exists := seenDirect[rows[i].ID]; exists {
				continue
			}
			seenDirect[rows[i].ID] = struct{}{}
			result.DirectMatches = append(result.DirectMatches, mapSecurityMaster(&rows[i]))
		}
	}

	upperQuery := strings.ToUpper(query)
	if securityTSCodeRe.MatchString(upperQuery) {
		row, err := dal.SecurityMasters.QueryByTSCode(ctx, s.db, upperQuery)
		if err != nil && !errors.Is(err, dal.ErrNotFound) {
			return err
		}
		if row != nil {
			addDirect([]db_model.SecurityMaster{*row})
		}
	}
	if securitySymbolRe.MatchString(upperQuery) {
		rows, err := dal.SecurityMasters.QueryBySymbol(ctx, s.db, upperQuery)
		if err != nil {
			return err
		}
		addDirect(rows)
	}
	nameRows, err := dal.SecurityMasters.QueryActiveByName(ctx, s.db, query)
	if err != nil {
		return err
	}
	addDirect(nameRows)

	normalized := NormalizeSecurityAlias(query)
	if normalized == "" {
		return nil
	}
	aliases, err := dal.SecurityAliases.QueryActiveByNormalizedAlias(ctx, s.db, normalized)
	if err != nil {
		return err
	}
	for i := range aliases {
		if _, exists := seenAlias[aliases[i].ID]; exists {
			continue
		}
		seenAlias[aliases[i].ID] = struct{}{}
		security, err := dal.SecurityMasters.QueryByID(ctx, s.db, aliases[i].SecurityMasterID)
		if err != nil {
			if errors.Is(err, dal.ErrNotFound) {
				continue
			}
			return err
		}
		if !isActiveSecurity(*security) {
			continue
		}
		result.AliasMatches = append(result.AliasMatches, domain.SecurityAliasMatch{
			Alias:    mapSecurityAlias(&aliases[i]),
			Security: mapSecurityMaster(security),
		})
	}
	return nil
}

// lookupEmbeddedCode resolves a code written inside the target, e.g.
// "科创半导体ETF华夏(588170)", only when the written name agrees with it.
func (s *SecurityService) lookupEmbeddedCode(ctx context.Context, folded string) ([]domain.SecurityMaster, error) {
	code, residual, ok := findEmbeddedSecurityCode(folded)
	if !ok {
		return nil, nil
	}
	var rows []db_model.SecurityMaster
	if code.tsCode != "" {
		row, err := dal.SecurityMasters.QueryByTSCode(ctx, s.db, code.tsCode)
		if err != nil && !errors.Is(err, dal.ErrNotFound) {
			return nil, err
		}
		if row != nil {
			rows = append(rows, *row)
		}
	} else {
		var err error
		if rows, err = dal.SecurityMasters.QueryBySymbol(ctx, s.db, code.symbol); err != nil {
			return nil, err
		}
	}
	matches := make([]domain.SecurityMaster, 0, len(rows))
	for i := range rows {
		if isActiveSecurity(rows[i]) && embeddedCodeNameMatches(residual, rows[i]) {
			matches = append(matches, mapSecurityMaster(&rows[i]))
		}
	}
	return matches, nil
}

func (s *SecurityService) ResolveTradableCandidates(ctx context.Context, query string, maxCandidates int) ([]domain.InstrumentResolutionCandidate, error) {
	return s.resolveCandidates(ctx, query, maxCandidates, false)
}

func (s *SecurityService) ResolveTrackableCandidates(ctx context.Context, query string, maxCandidates int) ([]domain.InstrumentResolutionCandidate, error) {
	return s.resolveCandidates(ctx, query, maxCandidates, true)
}

// resolveCandidates resolves a name the way CandidateAssembler does. Trackable
// candidates add boards and HK stocks, which only form recommendation events;
// tradable ones are A-shares and ETFs.
func (s *SecurityService) resolveCandidates(ctx context.Context, query string, maxCandidates int, trackable bool) ([]domain.InstrumentResolutionCandidate, error) {
	lookup, err := s.Lookup(ctx, query)
	if err != nil {
		return nil, err
	}
	candidates := preferDomesticOverHK(uniqueResolutionCandidates(lookup))
	// Same rule as CandidateAssembler, so the Agent resolves the name itself
	// instead of reporting a same-name sector pair as untrackable.
	if industry, ok := preferIndustrySector(candidates); ok {
		candidates = []domain.InstrumentResolutionCandidate{industry}
	}
	candidates = filterTrackableResolutionCandidates(candidates, trackable)
	if maxCandidates > 0 && len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}
	return candidates, nil
}

func (s *SecurityService) VerifyTradableCandidate(ctx context.Context, tsCode string) (*domain.InstrumentResolutionCandidate, error) {
	return s.verifyCandidate(ctx, tsCode, false)
}

func (s *SecurityService) VerifyTrackableCandidate(ctx context.Context, tsCode string) (*domain.InstrumentResolutionCandidate, error) {
	return s.verifyCandidate(ctx, tsCode, true)
}

func (s *SecurityService) verifyCandidate(ctx context.Context, tsCode string, trackable bool) (*domain.InstrumentResolutionCandidate, error) {
	tsCode = strings.ToUpper(strings.TrimSpace(tsCode))
	if !securityTSCodeRe.MatchString(tsCode) {
		return nil, fmt.Errorf("invalid ts_code %q", tsCode)
	}
	candidates, err := s.resolveCandidates(ctx, tsCode, 2, trackable)
	if err != nil {
		return nil, err
	}
	for i := range candidates {
		if candidates[i].TSCode == tsCode {
			return &candidates[i], nil
		}
	}
	return nil, dal.ErrNotFound
}

func isActiveSecurity(row db_model.SecurityMaster) bool {
	return row.IsActive && row.ListStatus == "L"
}

func filterTrackableResolutionCandidates(candidates []domain.InstrumentResolutionCandidate, trackable bool) []domain.InstrumentResolutionCandidate {
	tradable := candidates[:0]
	for _, candidate := range candidates {
		if candidate.AssetType == domain.AssetTypeAShare || candidate.AssetType == domain.AssetTypeETF ||
			(trackable && (candidate.AssetType == domain.AssetTypeSector || candidate.AssetType == domain.AssetTypeHKStock)) {
			tradable = append(tradable, candidate)
		}
	}
	return tradable
}

func mapSecurityMaster(row *db_model.SecurityMaster) domain.SecurityMaster {
	return domain.SecurityMaster{
		ID:         row.ID,
		TSCode:     row.TSCode,
		Symbol:     row.Symbol,
		Name:       row.Name,
		FullName:   row.FullName,
		Exchange:   row.Exchange,
		Market:     row.Market,
		AssetType:  row.AssetType,
		ListStatus: row.ListStatus,
		ListDate:   utcPtr(row.ListDate),
		DelistDate: utcPtr(row.DelistDate),
		Industry:   row.Industry,
		SectorType: row.SectorType,
		IsActive:   row.IsActive,
		Source:     row.Source,
		CreatedAt:  row.CreatedAt.UTC(),
		UpdatedAt:  row.UpdatedAt.UTC(),
	}
}

func mapSecurityAlias(row *db_model.SecurityAlias) domain.SecurityAlias {
	return domain.SecurityAlias{
		ID:               row.ID,
		SecurityMasterID: row.SecurityMasterID,
		Alias:            row.AliasName,
		NormalizedAlias:  row.NormalizedAlias,
		AliasType:        row.AliasType,
		Source:           row.Source,
		Confidence:       row.Confidence,
		IsActive:         row.IsActive,
		CreatedAt:        row.CreatedAt.UTC(),
		UpdatedAt:        row.UpdatedAt.UTC(),
	}
}

func utcPtr(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	converted := value.UTC()
	return &converted
}
