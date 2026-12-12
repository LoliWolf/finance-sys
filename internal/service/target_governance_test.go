package service

import (
	"testing"

	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

func governanceIndex() *securityIndex {
	models := []db_model.SecurityMaster{
		{ID: 1, TSCode: "600410.SH", Symbol: "600410", Name: "华胜天成", AssetType: "STOCK"},
		{ID: 2, TSCode: "000963.SZ", Symbol: "000963", Name: "华东医药", AssetType: "STOCK"},
		{ID: 3, TSCode: "002248.SZ", Symbol: "002248", Name: "华东数控", AssetType: "STOCK"},
		{ID: 4, TSCode: "589350.SH", Symbol: "589350", Name: "银华上证科创板芯片设计主题ETF", AssetType: "ETF"},
		{ID: 5, TSCode: "588000.SH", Symbol: "588000", Name: "华夏上证科创板50成份ETF", AssetType: "ETF"},
		{ID: 6, TSCode: "588080.SH", Symbol: "588080", Name: "易方达上证科创板50ETF", AssetType: "ETF"},
		{ID: 7, TSCode: "BK1060.DC", Symbol: "BK1060", Name: "华为昇腾", AssetType: "SECTOR"},
		{ID: 8, TSCode: "600519.SH", Symbol: "600519", Name: "贵州茅台", AssetType: "STOCK"},
		{ID: 10, TSCode: "600792.SH", Symbol: "600792", Name: "山东海化", AssetType: "STOCK"},
		{ID: 9, TSCode: "588750.SH", Symbol: "588750", Name: "汇添富上证科创板芯片ETF", AssetType: "ETF", RawJSON: []byte(`{"index_name":"上证科创芯片"}`)},
	}
	index := &securityIndex{byID: map[int64]db_model.SecurityMaster{}, byCode: map[string]db_model.SecurityMaster{}, byName: map[string][]int64{}, byAlias: map[string][]int64{"茅台": {8}}}
	for _, model := range models {
		index.byID[model.ID] = model
		index.byCode[model.TSCode] = model
		index.byName[NormalizeSecurityAlias(foldSecurityName(model.Name))] = append(index.byName[NormalizeSecurityAlias(foldSecurityName(model.Name))], model.ID)
		switch model.AssetType {
		case "STOCK":
			index.stocks = append(index.stocks, newIndexedName(model))
		case "SECTOR":
			index.sectors = append(index.sectors, newIndexedName(model))
		}
	}
	// Busiest first, as loadSecurityIndex sorts them.
	etf := func(model db_model.SecurityMaster, index, manager string, amount float64) indexedETF {
		return indexedETF{model: model, folded: newIndexedName(model).folded, index: index, manager: manager, amount: amount}
	}
	index.etfs = []indexedETF{
		etf(models[4], "科创50", "华夏", 900),
		etf(models[5], "科创50", "易方达", 300),
		etf(models[3], "科创芯片设计", "银华", 50),
		etf(models[8], "上证科创芯片", "汇添富", 40),
	}
	return index
}

func TestTargetSuggestions(t *testing.T) {
	index := governanceIndex()
	codes := func(candidates []TargetCandidate) []string {
		result := []string{}
		for _, candidate := range candidates {
			result = append(result, candidate.TSCode+":"+candidate.Basis)
		}
		return result
	}
	for _, tc := range []struct {
		raw        string
		suggestion string
		codes      []string
	}{
		{"茅台", TargetSuggestionResolvable, []string{"600519.SH:ALIAS"}},
		{"科创芯片50ETF（588750）", TargetSuggestionResolvable, []string{"588750.SH:CODE"}},
		{"华胜", TargetSuggestionUnique, []string{"600410.SH:NAME_PREFIX"}},
		{"华东", TargetSuggestionCandidates, []string{"000963.SZ:NAME_PREFIX", "002248.SZ:NAME_PREFIX"}},
		{"科创芯片设计ETF银华", TargetSuggestionUnique, []string{"589350.SH:ETF_MANAGER"}},
		{"科创50ETF", TargetSuggestionCandidates, []string{"588000.SH:ETF_INDEX", "588080.SH:ETF_INDEX"}},
		{"科创50ETF易方达", TargetSuggestionUnique, []string{"588080.SH:ETF_MANAGER"}},
		{"科创50ETF易方达联接C", TargetSuggestionCandidates, []string{"588080.SH:ETF_INDEX"}},
		// Proxies, boards and name endings always wait for the operator.
		{"科创50", TargetSuggestionCandidates, []string{"588000.SH:ETF_INDEX"}},
		{"昇腾", TargetSuggestionCandidates, []string{"BK1060.DC:SECTOR"}},
		{"州茅台", TargetSuggestionCandidates, []string{"600519.SH:NAME_SUFFIX"}},
		{"东海", TargetSuggestionNone, []string{}},
		{"国产算力", TargetSuggestionNone, []string{}},
	} {
		suggestion, candidates := index.suggest(tc.raw)
		require.Equal(t, tc.suggestion, suggestion, tc.raw)
		require.Equal(t, tc.codes, codes(candidates), tc.raw)
	}
}
