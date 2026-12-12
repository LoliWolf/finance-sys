package service

import (
	"testing"

	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

func sectorShortNameSnapshot() []db_model.SecurityMaster {
	sector := func(code, name, sectorType string) db_model.SecurityMaster {
		return db_model.SecurityMaster{TSCode: code, Name: name, FullName: name, AssetType: "SECTOR", SectorType: sectorType, IsActive: true, Source: "TEST"}
	}
	return []db_model.SecurityMaster{
		sector("BK0478.DC", "有色金属", "INDUSTRY"),
		sector("BK1204.DC", "国防军工", "INDUSTRY"),
		sector("BK0490.DC", "军工", "CONCEPT"),
		sector("BK1277.DC", "白酒Ⅱ", "INDUSTRY"),
		sector("BK1278.DC", "白酒Ⅲ", "INDUSTRY"),
		sector("BK0896.DC", "白酒", "CONCEPT"),
		sector("BK1283.DC", "银行", "INDUSTRY"),
		sector("BK1284.DC", "银行Ⅱ", "INDUSTRY"),
		sector("BK1302.DC", "城商行Ⅲ", "INDUSTRY"),
		sector("BK1137.DC", "存储芯片", "CONCEPT"),
		sector("BK1206.DC", "基础化工", "INDUSTRY"),
		sector("BK1040.DC", "电机Ⅱ", "INDUSTRY"),
		sector("BK1617.DC", "黄金", "INDUSTRY"),
		sector("BK0547.DC", "黄金概念", "CONCEPT"),
		sector("BK0145.DC", "浙江板块", "REGION"),
		{TSCode: "600001.SH", Name: "电机", FullName: "电机股份有限公司", AssetType: "STOCK", IsActive: true, Source: "TEST"},
	}
}

func generatedAliasesOf(t *testing.T, aliasType string) map[string][]string {
	t.Helper()
	snapshot := sectorShortNameSnapshot()
	stored := make([]db_model.SecurityMaster, len(snapshot))
	codeByID := make(map[int64]string, len(snapshot))
	candidates := []securityMasterAliasCandidate{}
	for index, model := range snapshot {
		model.ID = int64(index + 1)
		stored[index] = model
		codeByID[model.ID] = model.TSCode
		candidates = append(candidates, masterAliases(model)...)
	}
	result := map[string][]string{}
	for _, alias := range refreshedAliasModels(stored, snapshot, candidates, nil, nil) {
		if alias.AliasType == aliasType {
			result[alias.AliasName] = append(result[alias.AliasName], codeByID[alias.SecurityMasterID])
		}
	}
	return result
}

func TestSectorShortNamesMapAbbreviationsAndLevelledIndustries(t *testing.T) {
	short := generatedAliasesOf(t, securityAliasTypeSectorShortName)

	for alias, code := range map[string]string{
		"有色": "BK0478.DC", "有色板块": "BK0478.DC", "有色股": "BK0478.DC", "有色行业": "BK0478.DC",
		"化工": "BK1206.DC", "化工股": "BK1206.DC",
		// The level-2 board wins over level 3; a same-name concept defers to it.
		"白酒": "BK1277.DC", "白酒股": "BK1277.DC",
		// A form that only names a concept may lead to the industry it abbreviates.
		"军工":  "BK1204.DC",
		"城商行": "BK1302.DC",
		"存储":  "BK1137.DC", "存储概念股": "BK1137.DC",
	} {
		require.Equal(t, []string{code}, short[alias], alias)
	}
	// 银行 already names the level-1 industry, and 电机 is a listed stock's name.
	for _, alias := range []string{"银行", "电机", "白酒Ⅱ", "白酒Ⅲ"} {
		require.NotContains(t, short, alias)
	}
}

func TestSectorVariantsIncludeTheStocksOfABoard(t *testing.T) {
	variants := generatedAliasesOf(t, "SECTOR_VARIANT")

	require.Equal(t, []string{"BK1283.DC"}, variants["银行股"])
	// Like the bare name, the form is shared and the lookup prefers the industry.
	require.ElementsMatch(t, []string{"BK1617.DC", "BK0547.DC"}, variants["黄金股"])
	require.Equal(t, []string{"BK0547.DC"}, variants["黄金概念股"])
	require.NotContains(t, variants, "白酒Ⅱ股", "a levelled industry gets the form from its short name")
	require.NotContains(t, variants, "浙江股")
}

func TestIndustryLevelBase(t *testing.T) {
	for folded, want := range map[string]struct {
		base  string
		level int
	}{
		"白酒II": {"白酒", 2}, "白酒III": {"白酒", 3}, "IT服务II": {"IT服务", 2}, "银行": {"", 0}, "酒II": {"", 0},
	} {
		base, level := industryLevelBase(folded)
		require.Equal(t, want.base, base, folded)
		require.Equal(t, want.level, level, folded)
	}
}
