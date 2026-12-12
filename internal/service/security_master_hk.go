package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/marketdata"

	"gorm.io/gorm"
)

const (
	SecurityMasterSourceTushareHK = "TUSHARE_HK"
	securityAssetTypeHKStock      = "HK_STOCK"
	// securityAliasTypeHKShortName marks the HK spellings rebuilt by every
	// refresh that fetched hk_basic. Unlike the generated A-share types, a
	// failed HK fetch leaves the previous ones in place.
	securityAliasTypeHKShortName = "HK_SHORT_NAME"
)

var (
	// hkShareClassSuffixRe matches HKEX share-class markers: 美团-W, 京东集团-SW,
	// 百济神州-B.
	hkShareClassSuffixRe = regexp.MustCompile(`-[A-Z]{1,3}$`)
	// hkRMBCounterRe matches RMB counters (腾讯控股-R), which repeat an HKD line
	// under another code and are never what a writer means.
	hkRMBCounterRe = regexp.MustCompile(`-[A-Z]*R$`)
)

// fetchHKSecurityMaster reads the listed HK stocks. Only the tokens with
// hk_basic permission succeed; the shared fallback tries them in order.
func (s *MarketDataService) fetchHKSecurityMaster(ctx context.Context, tokens []config.TushareTokenConfig, cfg config.HKMarketDataConfig, asOfDate time.Time) ([]db_model.SecurityMaster, string, int, error) {
	rows, alias, err := fetchSecurityMasterRowsWithTokens(ctx, tokens, func(ctx context.Context, token string) ([]marketdata.ProviderRow, error) {
		return s.masterProvider.FetchHKBasic(ctx, token, "L", cfg.BasicFields)
	})
	if err != nil {
		return nil, "", 0, fmt.Errorf("fetch hk_basic: %w", err)
	}
	models := hkSecurityMastersFromRows(rows, asOfDate)
	if len(models) == 0 {
		return nil, alias, len(rows), fmt.Errorf("hk_basic returned no listed stock")
	}
	return models, alias, len(rows), nil
}

func hkSecurityMastersFromRows(rows []marketdata.ProviderRow, asOfDate time.Time) []db_model.SecurityMaster {
	models := make([]db_model.SecurityMaster, 0, len(rows))
	for _, row := range rows {
		if hkRMBCounterRe.MatchString(strings.ToUpper(providerString(row, "name"))) {
			continue
		}
		model, _, ok := securityMasterFromProviderRow(row, securityAssetTypeHKStock, "L", SecurityMasterSourceTushareHK, asOfDate)
		if !ok || !strings.HasSuffix(model.TSCode, ".HK") {
			continue
		}
		models = append(models, *model)
	}
	return dedupeSecurityMasterModels(models)
}

// persistHKSecurityMaster stores the HK snapshot and rebuilds its spellings
// inside the refresh transaction. taken holds every name and alias of the
// A-share, ETF and board snapshot.
func persistHKSecurityMaster(ctx context.Context, tx *gorm.DB, models []db_model.SecurityMaster, taken map[string]struct{}) (int, error) {
	if err := dal.SecurityMasters.UpsertBatch(ctx, tx, models, 500); err != nil {
		return 0, err
	}
	stored, err := dal.SecurityMasters.QueryByTSCodes(ctx, tx, securityMasterTSCodes(models))
	if err != nil {
		return 0, err
	}
	aliases := securityAliasModels(stored, hkAliasCandidates(models, taken))
	if err := dal.SecurityAliases.DeactivateByAliasTypes(ctx, tx, []string{securityAliasTypeHKShortName}); err != nil {
		return 0, err
	}
	if err := dal.SecurityAliases.UpsertBatch(ctx, tx, aliases, 500); err != nil {
		return 0, err
	}
	if err := dal.SecurityMasters.DeactivateMissingBySourceAndAssetType(ctx, tx, SecurityMasterSourceTushareHK, securityAssetTypeHKStock, securityMasterTSCodes(models)); err != nil {
		return 0, err
	}
	return len(aliases), nil
}

// deactivateHKSecurityMaster withdraws HK stocks while HK tracking is off, so
// HK names resolve to nothing, as before HK support.
func deactivateHKSecurityMaster(ctx context.Context, tx *gorm.DB) error {
	if err := dal.SecurityAliases.DeactivateByAliasTypes(ctx, tx, []string{securityAliasTypeHKShortName}); err != nil {
		return err
	}
	return dal.SecurityMasters.DeactivateMissingBySourceAndAssetType(ctx, tx, SecurityMasterSourceTushareHK, securityAssetTypeHKStock, nil)
}

// domesticSecurityTerms lists the names and aliases owned by the active
// A-share, ETF and board snapshot, folded the way lookups compare them.
func domesticSecurityTerms(stored []db_model.SecurityMaster, aliases []db_model.SecurityAlias, maintained []db_model.SecurityAlias) map[string]struct{} {
	active := make(map[int64]bool, len(stored))
	taken := make(map[string]struct{}, len(stored)+len(aliases)+len(maintained))
	for _, model := range stored {
		if model.IsActive {
			active[model.ID] = true
			taken[securityTermKey(model.Name)] = struct{}{}
		}
	}
	for _, group := range [][]db_model.SecurityAlias{aliases, maintained} {
		for _, alias := range group {
			if alias.IsActive && active[alias.SecurityMasterID] {
				taken[securityTermKey(alias.AliasName)] = struct{}{}
			}
		}
	}
	return taken
}

func securityTermKey(value string) string {
	return NormalizeSecurityAlias(foldSecurityName(value))
}

// hkAliasCandidates derives what writers call an HK stock: its legal name,
// its name without the share-class marker (美团-W -> 美团) and the explicit
// H-share forms (中国平安H股, 比亚迪股份 -> 比亚迪H股). A spelling that already
// names an A-share, ETF or board, or more than one HK stock, is left out; the
// shared listed name of an A/H pair is settled at lookup in the A-share's favor.
func hkAliasCandidates(models []db_model.SecurityMaster, taken map[string]struct{}) []securityMasterAliasCandidate {
	owners := make(map[string]map[string]struct{})
	own := func(value string, tsCode string) {
		key := securityTermKey(value)
		if owners[key] == nil {
			owners[key] = make(map[string]struct{}, 1)
		}
		owners[key][tsCode] = struct{}{}
	}
	var forms []securityMasterAliasCandidate
	for _, model := range models {
		if !model.IsActive {
			continue
		}
		own(model.Name, model.TSCode)
		for _, form := range hkWrittenForms(model) {
			own(form.Alias, model.TSCode)
			forms = append(forms, form)
		}
	}
	result := make([]securityMasterAliasCandidate, 0, len(forms))
	for _, form := range forms {
		key := securityTermKey(form.Alias)
		if _, domestic := taken[key]; domestic || ownedByOther(owners[key], form.TSCode) {
			continue
		}
		result = append(result, form)
	}
	return result
}

func hkWrittenForms(model db_model.SecurityMaster) []securityMasterAliasCandidate {
	name := foldSecurityName(model.Name)
	base := strings.TrimSpace(hkShareClassSuffixRe.ReplaceAllString(name, ""))
	forms := make([]securityMasterAliasCandidate, 0, 8)
	seen := map[string]struct{}{securityTermKey(model.Name): {}}
	add := func(value string, aliasType string, confidence float64) {
		key := securityTermKey(value)
		if key == "" {
			return
		}
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		forms = append(forms, securityMasterAliasCandidate{TSCode: model.TSCode, Alias: value, AliasType: aliasType, Confidence: confidence})
	}
	add(foldSecurityName(model.FullName), "FULL_NAME", 1)
	for _, value := range []string{name, compactSecurityName(name), base, compactSecurityName(base)} {
		add(value, securityAliasTypeHKShortName, 0.95)
	}
	if containsHan(base) {
		stems := []string{compactSecurityName(base)}
		if stem := strings.TrimSuffix(stems[0], "股份"); stem != stems[0] && utf8.RuneCountInString(stem) >= 2 {
			stems = append(stems, stem)
		}
		for _, stem := range stems {
			add(stem+"H股", securityAliasTypeHKShortName, 0.95)
			add(stem+"H", securityAliasTypeHKShortName, 0.9)
		}
	}
	return forms
}

func containsHan(value string) bool {
	for _, r := range value {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
