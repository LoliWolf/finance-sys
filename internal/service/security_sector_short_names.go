package service

import (
	"sort"
	"strings"
	"unicode/utf8"

	"finance-sys/internal/domain/db_model"
)

const securityAliasTypeSectorShortName = "SECTOR_SHORT_NAME"

// sectorAbbreviations maps the short forms investors write to the exact East
// Money board they stand for. Most are Shenwan level-1 industry abbreviations
// (有色 -> 有色金属); the theme entries name the only board carrying that term.
var sectorAbbreviations = map[string]string{
	"有色": "有色金属", "化工": "基础化工", "军工": "国防军工", "医药": "医药生物",
	"地产": "房地产", "食饮": "食品饮料", "家电": "家用电器", "机械": "机械设备",
	"电新": "电力设备", "建材": "建筑材料", "建筑": "建筑装饰", "石化": "石油石化",
	"石油": "石油石化", "交运": "交通运输", "非银": "非银金融", "纺服": "纺织服饰",
	"轻工": "轻工制造", "美护": "美容护理", "社服": "社会服务", "商贸": "商贸零售",
	"公用": "公用事业", "券商": "证券Ⅱ", "锂电": "锂电池", "光伏": "光伏设备",
	"风电": "风电设备", "存储": "存储芯片", "光通信": "光通信模块", "光模块": "光通信模块",
}

// sectorShortNameAliases lets the usual written forms of East Money boards
// resolve: the abbreviations above, a levelled industry without its level
// (白酒 -> 白酒Ⅱ, the level-2 board when level 3 shares the name) and their
// "板块"/"股" forms (券商股). owners maps every normalized name and alias of
// the snapshot to its securities. A form already naming a stock, an ETF or
// another industry is skipped, so it never turns a unique match ambiguous; one
// naming only a concept may still lead to an industry, which the assembler
// prefers, matching how a shared industry and concept name resolves.
func sectorShortNameAliases(snapshot []db_model.SecurityMaster, owners map[string]map[string]struct{}) []securityMasterAliasCandidate {
	active := make(map[string]db_model.SecurityMaster, len(snapshot))
	sectorByName := make(map[string]db_model.SecurityMaster)
	type levelled struct {
		level  int
		target db_model.SecurityMaster
	}
	levelBases := make(map[string]levelled)
	for _, model := range snapshot {
		if !model.IsActive {
			continue
		}
		active[model.TSCode] = model
		if model.AssetType != "SECTOR" {
			continue
		}
		name := NormalizeSecurityAlias(foldSecurityName(model.Name))
		if existing, ok := sectorByName[name]; !ok || existing.SectorType != "INDUSTRY" {
			sectorByName[name] = model
		}
		if model.SectorType != "INDUSTRY" {
			continue
		}
		if base, level := industryLevelBase(foldSecurityName(model.Name)); level > 0 {
			if current, ok := levelBases[base]; !ok || level < current.level || (level == current.level && model.TSCode < current.target.TSCode) {
				levelBases[base] = levelled{level: level, target: model}
			}
		}
	}

	targets := make(map[string]map[string]struct{})
	addForms := func(short string, target db_model.SecurityMaster) {
		for _, form := range sectorShortNameForms(short, target.SectorType) {
			key := NormalizeSecurityAlias(form)
			if !sectorShortNameAvailable(owners[key], target, active) {
				continue
			}
			if targets[form] == nil {
				targets[form] = make(map[string]struct{}, 1)
			}
			targets[form][target.TSCode] = struct{}{}
		}
	}
	for short, name := range sectorAbbreviations {
		if target, ok := sectorByName[NormalizeSecurityAlias(foldSecurityName(name))]; ok {
			addForms(short, target)
		}
	}
	for base, best := range levelBases {
		addForms(base, best.target)
	}

	forms := make([]string, 0, len(targets))
	for form := range targets {
		forms = append(forms, form)
	}
	sort.Strings(forms)
	result := make([]securityMasterAliasCandidate, 0, len(forms))
	for _, form := range forms {
		if len(targets[form]) != 1 {
			continue // Two boards claim the same short form.
		}
		for tsCode := range targets[form] {
			result = append(result, securityMasterAliasCandidate{TSCode: tsCode, Alias: form, AliasType: securityAliasTypeSectorShortName, Confidence: 0.9})
		}
	}
	return result
}

func sectorShortNameForms(short string, sectorType string) []string {
	if sectorType == "CONCEPT" {
		return []string{short, short + "板块", short + "概念", short + "概念板块", short + "概念股", short + "股"}
	}
	return []string{short, short + "板块", short + "行业", short + "行业板块", short + "股"}
}

func sectorShortNameAvailable(owners map[string]struct{}, target db_model.SecurityMaster, active map[string]db_model.SecurityMaster) bool {
	for code := range owners {
		if code == target.TSCode {
			return false // Already reachable under this name.
		}
		other, ok := active[code]
		if !ok {
			continue
		}
		if other.AssetType != "SECTOR" || target.SectorType != "INDUSTRY" || other.SectorType == "INDUSTRY" {
			return false
		}
	}
	return true
}

// industryLevelBase splits a folded East Money industry name such as
// "白酒II" (白酒Ⅱ) into its base and level; level is 0 for other names.
func industryLevelBase(folded string) (string, int) {
	for _, level := range []struct {
		suffix string
		value  int
	}{{"III", 3}, {"II", 2}} {
		if base := strings.TrimSpace(strings.TrimSuffix(folded, level.suffix)); base != folded && utf8.RuneCountInString(base) >= 2 {
			return base, level.value
		}
	}
	return "", 0
}
