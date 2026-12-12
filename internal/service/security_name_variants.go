package service

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"finance-sys/internal/domain/db_model"

	"golang.org/x/text/unicode/norm"
)

const (
	securityAliasTypeNameVariant = "NAME_VARIANT"
	securityAliasTypeShortName   = "SHORT_NAME"
)

// Every security master refresh regenerates these alias types from scratch, so a
// short name that stops being unique is withdrawn instead of lingering.
var generatedSecurityAliasTypes = []string{securityAliasTypeNameVariant, securityAliasTypeShortName, securityAliasTypeSectorShortName, securityAliasTypeETFConvention}

// foldSecurityName folds full-width letters, digits and brackets so that
// "京东方Ａ" and "京东方A" compare equal.
func foldSecurityName(value string) string {
	return strings.TrimSpace(norm.NFKC.String(value))
}

// STAR Market special-share markers. ETF share classes such as "-A" or "-E"
// identify different funds and are never stripped.
var specialShareSuffixes = []string{"-UWD", "-UW", "-WD", "-U", "-W"}

func stripSpecialShareSuffix(name string) string {
	for _, suffix := range specialShareSuffixes {
		if len(name) > len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix) {
			return strings.TrimSpace(name[:len(name)-len(suffix)])
		}
	}
	return name
}

// compactSecurityName drops the padding some listed names carry: "万 科Ａ" -> "万科Ａ".
func compactSecurityName(value string) string {
	return strings.Join(strings.Fields(value), "")
}

// nameVariantAliases lets a half-width, unpadded or unsuffixed spelling reach
// the listed name: "京东方A" -> 京东方Ａ, "万科A" -> 万 科Ａ, "奇安信" -> 奇安信-U.
func nameVariantAliases(model db_model.SecurityMaster) []securityMasterAliasCandidate {
	name := foldSecurityName(model.Name)
	variants := []string{name, compactSecurityName(name), foldSecurityName(model.FullName)}
	if model.AssetType == "STOCK" {
		variants = append(variants, stripSpecialShareSuffix(name), stripSpecialShareSuffix(compactSecurityName(name)))
	}
	result := make([]securityMasterAliasCandidate, 0, len(variants))
	seen := make(map[string]struct{}, len(variants))
	for _, variant := range variants {
		if variant == "" || variant == strings.TrimSpace(model.Name) || variant == strings.TrimSpace(model.FullName) {
			continue
		}
		if _, exists := seen[variant]; exists {
			continue
		}
		seen[variant] = struct{}{}
		result = append(result, securityMasterAliasCandidate{TSCode: model.TSCode, Alias: variant, AliasType: securityAliasTypeNameVariant, Confidence: 0.95})
	}
	return result
}

// Generic corporate suffixes dropped to form the short name investors write, e.g.
// 胜宏科技 -> 胜宏. Financial suffixes are deliberately absent: 平安 means 中国平安
// to most readers, not 平安银行.
var shortNameSuffixes = longestFirst(strings.Fields(`
	半导体 科技 股份 集团 电子 电气 智能 新材 材料 能源 控股 医药 药业 制药 生物 医疗 健康
	传媒 文化 通信 信息 网络 软件 数据 技术 光电 机电 精密 精工 重工 装备 机械 环境 环保
	汽车 电器 电力 实业 发展 化工 化学 工业 高科 高新 光学 仪器 智造 动力 风电 风能 食品
	农业 物流 矿业 资源 建设 建工 建材 纸业 纺织 服饰 家居 照明 电工 电源 声学 光子 智控
	微电 新能 测控 时代`))

// Place names and group prefixes shared by many issuers are never short names,
// nor names readers take for a better-known company (恒大 is not 恒大高新).
var shortNameStopStems = stringSet(strings.Fields(`
	中国 中华 东方 国际 环球 华夏 长江 黄河 华东 华南 华北 华中 西部 东部 南方 北方 上海
	北京 深圳 广州 天津 重庆 四川 江苏 浙江 新疆 西藏 海南 山东 河南 河北 湖南 湖北 安徽
	福建 江西 广东 广西 云南 贵州 陕西 山西 甘肃 青海 宁夏 吉林 辽宁 内蒙 黑龙 中科 中航
	中船 中电 国电 华电 大唐 国投 中信 招商 平安 光大 民生 兴业 华能 中金 中铝 中钢 中材
	中建 中铁 中交 中核 中邮 航天 航空 兵器 科学 未来 新华 人民 中原 东北 西南 华西 中天
	恒大`))

// shortNameStem derives the short name of a stock, or "" when it has none.
func shortNameStem(name string) string {
	upper := strings.ToUpper(name)
	// ST names carry a risk status; XD/XR/DR names are truncated for one day.
	for _, prefix := range []string{"*ST", "S*ST", "SST", "ST", "XD", "XR", "DR"} {
		if strings.HasPrefix(upper, prefix) {
			return ""
		}
	}
	runes := []rune(name)
	if len(runes) >= 2 && (runes[0] == 'N' || runes[0] == 'C') && unicode.Is(unicode.Han, runes[1]) {
		return "" // Listing-day names such as "N振宏" change within days.
	}
	for _, suffix := range shortNameSuffixes {
		if strings.HasSuffix(name, suffix) {
			if stem := strings.TrimSuffix(name, suffix); utf8.RuneCountInString(stem) >= 2 {
				return stem
			}
			return ""
		}
	}
	if count := len(runes); count >= 3 && (runes[count-1] == 'A' || runes[count-1] == 'B') && unicode.Is(unicode.Han, runes[count-2]) {
		return string(runes[:count-1]) // Share-class letter: 京东方A -> 京东方.
	}
	return ""
}

type securityTerm struct {
	value  string // NormalizeSecurityAlias(foldSecurityName(...))
	tsCode string
}

// shortNameAliases emits a short name only when it identifies one active
// security: no other active listed name, historical name or sector variant may
// begin or end with it. So "三一" stays unresolved (三一重工 / 三一重能), "卫星"
// never becomes 卫星化学 while 卫星导航 is a sector, "东航" is not 东航物流 while
// 中国东航 is listed, and "光电" is not 光电股份 while 水晶光电 is. A match inside
// another name usually straddles two words (隆平|高科 vs 平高) and is ignored.
func shortNameAliases(models []db_model.SecurityMaster, aliasTerms []securityTerm) []securityMasterAliasCandidate {
	type stemOwners struct {
		stem   string
		owners []string
	}
	terms := make([]securityTerm, 0, len(models)*2+len(aliasTerms))
	stems := make(map[string]*stemOwners)
	for _, model := range models {
		if !model.IsActive {
			continue
		}
		folded := foldSecurityName(model.Name)
		base := compactSecurityName(folded)
		if model.AssetType == "STOCK" {
			base = stripSpecialShareSuffix(base)
		}
		terms = append(terms,
			securityTerm{value: NormalizeSecurityAlias(folded), tsCode: model.TSCode},
			securityTerm{value: NormalizeSecurityAlias(base), tsCode: model.TSCode})
		if model.AssetType != "STOCK" {
			continue
		}
		if stem := shortNameStem(base); stem != "" {
			key := NormalizeSecurityAlias(stem)
			if stems[key] == nil {
				stems[key] = &stemOwners{stem: stem}
			}
			stems[key].owners = append(stems[key].owners, model.TSCode)
		}
	}
	terms = append(terms, aliasTerms...)

	owner := make(map[string]string, len(stems))
	maxStemRunes := 0
	for key, entry := range stems {
		if _, stop := shortNameStopStems[entry.stem]; stop || len(entry.owners) != 1 {
			continue
		}
		owner[key] = entry.owners[0]
		maxStemRunes = max(maxStemRunes, utf8.RuneCountInString(key))
	}
	for _, term := range terms {
		start, end := shortNameConflictForms(term.value)
		for _, key := range runePrefixes(start, 2, maxStemRunes) {
			if code, ok := owner[key]; ok && code != term.tsCode {
				delete(owner, key)
			}
		}
		for _, key := range runeSuffixes(end, 2, maxStemRunes) {
			if code, ok := owner[key]; ok && code != term.tsCode {
				delete(owner, key)
			}
		}
	}

	keys := make([]string, 0, len(owner))
	for key := range owner {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]securityMasterAliasCandidate, 0, len(keys))
	for _, key := range keys {
		result = append(result, securityMasterAliasCandidate{TSCode: owner[key], Alias: stems[key].stem, AliasType: securityAliasTypeShortName, Confidence: 0.8})
	}
	return result
}

// Status markers written before a listed name, normalized to lower case.
var securityNameStatusPrefixes = []string{"*st", "s*st", "sst", "st", "xd", "xr", "dr"}

// shortNameConflictForms returns the forms of a normalized name whose start and
// end are compared with short names: the start skips status markers ("*st九鼎"),
// the end skips share-class and fund endings ("深华发a", "恒生etf(qdii)").
func shortNameConflictForms(value string) (string, string) {
	start := compactSecurityName(value)
	for _, prefix := range securityNameStatusPrefixes {
		if strings.HasPrefix(start, prefix) {
			start = start[len(prefix):]
			break
		}
	}
	if marker, size := utf8.DecodeRuneInString(start); (marker == 'n' || marker == 'c') && len(start) > size {
		if next, _ := utf8.DecodeRuneInString(start[size:]); unicode.Is(unicode.Han, next) {
			start = start[size:]
		}
	}
	end := start
	if index := strings.Index(end, "etf"); index > 0 {
		end = end[:index]
	}
	for strings.HasSuffix(end, ")") {
		index := strings.LastIndex(end, "(")
		if index <= 0 {
			break
		}
		end = end[:index]
	}
	end = stripSpecialShareSuffix(end)
	if last, size := utf8.DecodeLastRuneInString(end); (last == 'a' || last == 'b') && len(end) > size {
		if previous, _ := utf8.DecodeLastRuneInString(end[:len(end)-size]); unicode.Is(unicode.Han, previous) {
			end = end[:len(end)-size]
		}
	}
	return start, end
}

// runePrefixes lists the prefixes of value spanning minRunes..maxRunes whole
// runes, sliced without copying; runeSuffixes does the same from the end.
func runePrefixes(value string, minRunes int, maxRunes int) []string {
	var result []string
	count := 0
	for offset := range value {
		if count >= minRunes && count <= maxRunes {
			result = append(result, value[:offset])
		}
		count++
	}
	if count >= minRunes && count <= maxRunes {
		result = append(result, value)
	}
	return result
}

func runeSuffixes(value string, minRunes int, maxRunes int) []string {
	var result []string
	count := 0
	for end := len(value); end > 0; {
		_, size := utf8.DecodeLastRuneInString(value[:end])
		end -= size
		count++
		if count > maxRunes {
			break
		}
		if count >= minRunes {
			result = append(result, value[end:])
		}
	}
	return result
}

var (
	embeddedDigitRunRe   = regexp.MustCompile(`[0-9]+`)
	embeddedSectorCodeRe = regexp.MustCompile(`(?i)BK[0-9]{4}(?:\.DC)?`)
)

type embeddedSecurityCode struct {
	symbol string
	tsCode string // Empty when the exchange was not written.
	start  int
	end    int
}

// findEmbeddedSecurityCode returns the single security code written inside a
// folded raw target such as "科创半导体ETF华夏(588170)", "$九阳股份(SZ002242)$" or
// "半导体(BK1036)", or a five-digit HK code ("腾讯控股(00700.HK)"), plus the
// remaining name text. Different codes in one target mean it is not one
// security.
func findEmbeddedSecurityCode(value string) (embeddedSecurityCode, string, bool) {
	found, ok := embeddedDigitCodes(value, 6)
	if !ok {
		return embeddedSecurityCode{}, "", false
	}
	for _, loc := range embeddedSectorCodeRe.FindAllStringIndex(value, -1) {
		if loc[1] < len(value) && value[loc[1]] >= '0' && value[loc[1]] <= '9' {
			continue
		}
		symbol := strings.ToUpper(value[loc[0] : loc[0]+6])
		found = append(found, embeddedSecurityCode{symbol: symbol, tsCode: symbol + ".DC", start: loc[0], end: loc[1]})
	}
	if len(found) == 0 {
		// A five-digit HK code counts only when no A-share or board code is
		// written, so a number beside one is not read as a second code.
		if found, ok = embeddedDigitCodes(value, 5); !ok {
			return embeddedSecurityCode{}, "", false
		}
	}
	if len(found) == 0 {
		return embeddedSecurityCode{}, "", false
	}
	sort.Slice(found, func(i, j int) bool { return found[i].start < found[j].start })
	chosen := found[0]
	for _, code := range found[1:] {
		if code.symbol != chosen.symbol || (code.tsCode != "" && chosen.tsCode != "" && code.tsCode != chosen.tsCode) {
			return embeddedSecurityCode{}, "", false
		}
		if chosen.tsCode == "" {
			chosen.tsCode = code.tsCode
		}
	}
	var rest strings.Builder
	last := 0
	for _, code := range found {
		if code.start >= last {
			rest.WriteString(value[last:code.start])
			last = code.end
		}
	}
	rest.WriteString(value[last:])
	residual := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return -1
		}
		return r
	}, rest.String())
	return chosen, residual, true
}

// embeddedDigitCodes finds the codes of one length in value, with the exchange
// written before ("SZ002242") or after ("00700.HK") them; false when the two
// disagree.
func embeddedDigitCodes(value string, digits int) ([]embeddedSecurityCode, bool) {
	var found []embeddedSecurityCode
	for _, loc := range embeddedDigitRunRe.FindAllStringIndex(value, -1) {
		if loc[1]-loc[0] != digits {
			continue
		}
		code := embeddedSecurityCode{symbol: value[loc[0]:loc[1]], start: loc[0], end: loc[1]}
		if digits == 5 && !standaloneHKDigits(value, loc[0], loc[1]) {
			continue
		}
		exchange := ""
		if code.start >= 2 && isExchangeCodeFor(value[code.start-2:code.start], digits) {
			exchange = strings.ToUpper(value[code.start-2 : code.start])
			code.start -= 2
		}
		if code.end+3 <= len(value) && value[code.end] == '.' && isExchangeCodeFor(value[code.end+1:code.end+3], digits) {
			suffix := strings.ToUpper(value[code.end+1 : code.end+3])
			if exchange != "" && exchange != suffix {
				return nil, false
			}
			exchange = suffix
			code.end += 3
		}
		if exchange != "" {
			code.tsCode = code.symbol + "." + exchange
		}
		found = append(found, code)
	}
	return found, true
}

// standaloneHKDigits rejects five digits glued to letters ("BK10361"), except
// the HK prefix of "HK00700".
func standaloneHKDigits(value string, start int, end int) bool {
	if start > 0 && isASCIILetter(value[start-1]) && !(start >= 2 && strings.EqualFold(value[start-2:start], "HK")) {
		return false
	}
	return end >= len(value) || !isASCIILetter(value[end])
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// embeddedCodeNameMatches rejects a code whose security does not carry the
// written name, e.g. "600460三安光电" where 600460 is 士兰微.
func embeddedCodeNameMatches(residual string, security db_model.SecurityMaster) bool {
	if residual == "" {
		return true
	}
	known := strings.ToUpper(foldSecurityName(security.Name) + foldSecurityName(security.FullName) + etfWrittenNameSource(security))
	for _, r := range strings.ToUpper(residual) {
		// Investors write ETFs by index and manager (科创芯片50ETF（588750）):
		// index digits rarely appear in the official name and prove nothing.
		if security.AssetType == "ETF" && unicode.IsDigit(r) {
			continue
		}
		if !strings.ContainsRune(known, r) {
			return false
		}
	}
	return true
}

// etfWrittenNameSource adds an ETF's tracked index and legal name from its
// etf_basic row: 科创综指ETF汇添富 takes 综指 from the index, not the short name.
func etfWrittenNameSource(security db_model.SecurityMaster) string {
	if security.AssetType != "ETF" || len(security.RawJSON) == 0 {
		return ""
	}
	var raw struct {
		IndexName string `json:"index_name"`
		CName     string `json:"cname"`
	}
	if json.Unmarshal(security.RawJSON, &raw) != nil {
		return ""
	}
	return foldSecurityName(raw.IndexName) + foldSecurityName(raw.CName)
}

func isExchangeCode(value string) bool {
	switch strings.ToUpper(value) {
	case "SH", "SZ", "BJ":
		return true
	default:
		return false
	}
}

// isExchangeCodeFor matches the exchange written beside a code: six-digit
// codes list in Shanghai, Shenzhen or Beijing, five-digit ones in Hong Kong.
func isExchangeCodeFor(value string, digits int) bool {
	if digits == 5 {
		return strings.EqualFold(value, "HK")
	}
	return isExchangeCode(value)
}

func longestFirst(values []string) []string {
	sort.SliceStable(values, func(i, j int) bool {
		return utf8.RuneCountInString(values[i]) > utf8.RuneCountInString(values[j])
	})
	return values
}

func stringSet(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}
