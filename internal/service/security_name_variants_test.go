package service

import (
	"testing"

	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

func TestNameVariantAliasesFoldFullWidthAndStripSpecialShareSuffix(t *testing.T) {
	aliasesOf := func(model db_model.SecurityMaster) []string {
		values := []string{}
		for _, candidate := range nameVariantAliases(model) {
			require.Equal(t, securityAliasTypeNameVariant, candidate.AliasType)
			values = append(values, candidate.Alias)
		}
		return values
	}

	require.Equal(t, []string{"京东方A"}, aliasesOf(db_model.SecurityMaster{TSCode: "000725.SZ", Name: "京东方Ａ", FullName: "京东方科技集团股份有限公司", AssetType: "STOCK"}))
	require.Equal(t, []string{"万 科A", "万科A"}, aliasesOf(db_model.SecurityMaster{TSCode: "000002.SZ", Name: "万 科Ａ", FullName: "万科企业股份有限公司", AssetType: "STOCK"}))
	require.Equal(t, []string{"中航(成都)无人机系统股份有限公司"}, aliasesOf(db_model.SecurityMaster{TSCode: "688297.SH", Name: "中无人机", FullName: "中航（成都）无人机系统股份有限公司", AssetType: "STOCK"}))
	for name, base := range map[string]string{"奇安信-U": "奇安信", "云从科技-UW": "云从科技", "九号公司-WD": "九号公司", "优刻得－W": "优刻得"} {
		require.Contains(t, aliasesOf(db_model.SecurityMaster{TSCode: "688000.SH", Name: name, FullName: name, AssetType: "STOCK"}), base, name)
	}
	require.Empty(t, aliasesOf(db_model.SecurityMaster{TSCode: "511990.SH", Name: "华宝现金添益货币ETF-A", FullName: "华宝现金添益货币ETF-A", AssetType: "ETF"}), "ETF share classes are distinct funds")
}

func TestShortNameStem(t *testing.T) {
	for name, stem := range map[string]string{
		"胜宏科技": "胜宏", "宁德时代": "宁德", "迈为股份": "迈为", "润达医疗": "润达", "京东方A": "京东方", "台积半导体": "台积",
		"中芯国际": "", "某股份": "", "ST中泰": "", "*ST长药": "", "N振宏股份": "", "C理奇智能": "", "平安银行": "", "XD京东方A": "",
	} {
		require.Equal(t, stem, shortNameStem(name), name)
	}
}

func TestShortNameAliasesRequireOneOwnerAtEitherEndOfEveryName(t *testing.T) {
	stock := func(code, name string) db_model.SecurityMaster {
		return db_model.SecurityMaster{TSCode: code, Name: name, FullName: name, AssetType: "STOCK", IsActive: true}
	}
	models := []db_model.SecurityMaster{
		stock("300476.SZ", "胜宏科技"),
		stock("300750.SZ", "宁德时代"),
		{TSCode: "000725.SZ", Name: "京东方Ａ", FullName: "京东方科技集团股份有限公司", AssetType: "STOCK", IsActive: true},
		stock("600031.SH", "三一重工"),
		stock("688349.SH", "三一重能"),
		stock("002648.SZ", "卫星化学"),
		{TSCode: "BK0629.DC", Name: "卫星导航", FullName: "卫星导航", AssetType: "SECTOR", IsActive: true},
		stock("603296.SH", "华勤技术"),
		stock("600330.SH", "天通股份"),
		{TSCode: "600001.SH", Name: "天通电子", FullName: "天通电子", AssetType: "STOCK", IsActive: false},
		stock("601601.SH", "东方电子"),
		// Readers write 东航 for 中国东航, and 光电 for the theme in 水晶光电 and peers.
		stock("601156.SH", "东航物流"),
		stock("600115.SH", "中国东航"),
		stock("600184.SH", "光电股份"),
		stock("002273.SZ", "水晶光电"),
		// Names that begin or end with a short name, once status markers and
		// share-class or fund endings are removed, claim it as well.
		stock("002201.SZ", "九鼎新材"),
		stock("600053.SH", "*ST九鼎"),
		stock("600325.SH", "华发股份"),
		stock("000020.SZ", "深华发Ａ"),
		stock("600570.SH", "恒生电子"),
		{TSCode: "159920.SZ", Name: "华夏恒生ETF(QDII)", FullName: "华夏恒生ETF(QDII)", AssetType: "ETF", IsActive: true},
		// A match inside another name straddles its words and is ignored.
		stock("600312.SH", "平高电气"),
		stock("000998.SZ", "隆平高科"),
		stock("000002.SZ", "万 科Ａ"),
	}
	// A historical name owned by another issuer blocks the short name too.
	terms := []securityTerm{{value: "华勤", tsCode: "000999.SZ"}}

	short := map[string]string{}
	for _, candidate := range shortNameAliases(models, terms) {
		require.Equal(t, securityAliasTypeShortName, candidate.AliasType)
		short[candidate.Alias] = candidate.TSCode
	}

	require.Equal(t, map[string]string{
		"胜宏":  "300476.SZ",
		"宁德":  "300750.SZ",
		"京东方": "000725.SZ",
		"天通":  "600330.SH", // The inactive 天通电子 cannot claim it.
		"水晶":  "002273.SZ",
		"平高":  "600312.SH",
		"隆平":  "000998.SZ",
		"深华发": "000020.SZ",
		"万科":  "000002.SZ",
	}, short)
}

func TestShortNameConflictForms(t *testing.T) {
	for value, forms := range map[string][2]string{
		"*st九鼎":                {"九鼎", "九鼎"},
		"xd奥美森":                {"奥美森", "奥美森"},
		"n振宏股份":                {"振宏股份", "振宏股份"},
		"深华发a":                 {"深华发a", "深华发"},
		"经纬恒润-w":               {"经纬恒润-w", "经纬恒润"},
		"华安国际龙头(dax)etf(qdii)": {"华安国际龙头(dax)etf(qdii)", "华安国际龙头"},
		"万 科a":                 {"万科a", "万科"},
		"c2m概念":                {"c2m概念", "c2m概念"},
	} {
		start, end := shortNameConflictForms(value)
		require.Equal(t, forms, [2]string{start, end}, value)
	}
}

func TestRunePrefixesAndSuffixes(t *testing.T) {
	require.Equal(t, []string{"中国", "中国东"}, runePrefixes("中国东航", 2, 3))
	require.Equal(t, []string{"东航", "国东航"}, runeSuffixes("中国东航", 2, 3))
	require.Equal(t, []string{"ab"}, runePrefixes("ab", 2, 6))
	require.Equal(t, []string{"ab"}, runeSuffixes("ab", 2, 6))
	require.Empty(t, runePrefixes("中", 2, 6))
	require.Empty(t, runeSuffixes("中", 2, 6))
}

func TestRefreshedAliasModelsAddShortNamesForStoredSecurities(t *testing.T) {
	snapshot := []db_model.SecurityMaster{
		{TSCode: "300476.SZ", Name: "胜宏科技", FullName: "胜宏科技(惠州)股份有限公司", AssetType: "STOCK", IsActive: true, Source: "TUSHARE"},
		{TSCode: "301165.SZ", Name: "锐捷网络", FullName: "锐捷网络股份有限公司", AssetType: "STOCK", IsActive: true, Source: "TUSHARE"},
		{TSCode: "300001.SZ", Name: "锐捷电子", FullName: "锐捷电子", AssetType: "STOCK", IsActive: false, Source: "TUSHARE"},
		{TSCode: "000725.SZ", Name: "京东方Ａ", FullName: "京东方科技集团股份有限公司", AssetType: "STOCK", IsActive: true, Source: "TUSHARE"},
		{TSCode: "300323.SZ", Name: "华灿光电", FullName: "京东方华灿光电股份有限公司", AssetType: "STOCK", IsActive: true, Source: "TUSHARE"},
	}
	stored := []db_model.SecurityMaster{
		{ID: 1, TSCode: "300476.SZ", Name: "胜宏科技", IsActive: true, Source: "TUSHARE"},
		{ID: 2, TSCode: "301165.SZ", Name: "锐捷网络", IsActive: true, Source: "TUSHARE"},
		{ID: 4, TSCode: "000725.SZ", Name: "京东方Ａ", IsActive: true, Source: "TUSHARE"},
		{ID: 5, TSCode: "300323.SZ", Name: "华灿光电", IsActive: true, Source: "TUSHARE"},
	}
	candidates := []securityMasterAliasCandidate{}
	for _, model := range snapshot {
		candidates = append(candidates, masterAliases(model)...)
	}
	// A historical listed name of 胜宏科技 that starts with 锐捷 makes 锐捷 ambiguous;
	// 华灿光电's legal name starting with 京东方 does not.
	maintained := []db_model.SecurityAlias{{SecurityMasterID: 1, AliasName: "锐捷电路", AliasType: "HISTORICAL_NAME", IsActive: true}}

	models := refreshedAliasModels(stored, snapshot, candidates, maintained, nil)

	short := map[string]int64{}
	for _, model := range models {
		if model.AliasType == securityAliasTypeShortName {
			short[model.AliasName] = model.SecurityMasterID
			require.True(t, model.IsActive)
			require.Equal(t, "TUSHARE", model.Source)
		}
	}
	require.Equal(t, map[string]int64{"胜宏": 1, "京东方": 4, "华灿": 5}, short)
}

func TestRefreshedAliasModelsDropVariantThatIsAnotherIssuersName(t *testing.T) {
	snapshot := []db_model.SecurityMaster{
		{TSCode: "688001.SH", Name: "华兴-U", FullName: "华兴-U", AssetType: "STOCK", IsActive: true},
		{TSCode: "600001.SH", Name: "华兴", FullName: "华兴", AssetType: "STOCK", IsActive: true},
	}
	stored := []db_model.SecurityMaster{{ID: 1, TSCode: "688001.SH", Name: "华兴-U", IsActive: true}, {ID: 2, TSCode: "600001.SH", Name: "华兴", IsActive: true}}
	candidates := append(masterAliases(snapshot[0]), masterAliases(snapshot[1])...)

	for _, model := range refreshedAliasModels(stored, snapshot, candidates, nil, nil) {
		require.NotEqual(t, "华兴", model.AliasName, "stripping -U must not make 华兴 ambiguous")
	}
}

func TestFindEmbeddedSecurityCode(t *testing.T) {
	cases := []struct {
		raw, symbol, tsCode, residual string
	}{
		{"科创半导体ETF华夏(588170)", "588170", "", "科创半导体ETF华夏"},
		{"$九阳股份(SZ002242)$", "002242", "002242.SZ", "九阳股份"},
		{"002242.SZ九阳股份", "002242", "002242.SZ", "九阳股份"},
		{"半导体(BK1036)", "BK1036", "BK1036.DC", "半导体"},
		{foldSecurityName("科创５０ＥＴＦ（５８８０００）"), "588000", "", "科创50ETF"},
		{"九阳股份 002242 / 002242.SZ", "002242", "002242.SZ", "九阳股份"},
	}
	for _, tc := range cases {
		code, residual, ok := findEmbeddedSecurityCode(tc.raw)
		require.True(t, ok, tc.raw)
		require.Equal(t, tc.symbol, code.symbol, tc.raw)
		require.Equal(t, tc.tsCode, code.tsCode, tc.raw)
		require.Equal(t, tc.residual, residual, tc.raw)
	}
	for _, raw := range []string{"20260511复盘", "三安光电", "600460三安光电 600703", "SH600000(600000.SZ)", "BK10361"} {
		_, _, ok := findEmbeddedSecurityCode(raw)
		require.False(t, ok, raw)
	}
}

func TestEmbeddedCodeNameMatchesWrittenName(t *testing.T) {
	etf := db_model.SecurityMaster{Name: "华夏上证科创板半导体材料设备主题ETF", FullName: "华夏上证科创板半导体材料设备主题交易型开放式指数证券投资基金"}
	require.True(t, embeddedCodeNameMatches("科创半导体ETF华夏", etf))
	require.True(t, embeddedCodeNameMatches("", etf))
	require.False(t, embeddedCodeNameMatches("三安光电", db_model.SecurityMaster{Name: "士兰微", FullName: "杭州士兰微电子股份有限公司"}))
	require.False(t, embeddedCodeNameMatches("医疗ETF", etf))

	// The written form names the index; digits and the legal name come from etf_basic.
	chips := db_model.SecurityMaster{Name: "汇添富上证科创板芯片ETF", FullName: "汇添富上证科创板芯片ETF", AssetType: "ETF",
		RawJSON: []byte(`{"index_name":"上证科创芯片","cname":"汇添富上证科创板芯片交易型开放式指数证券投资基金"}`)}
	require.True(t, embeddedCodeNameMatches("科创芯片50ETF", chips))
	composite := db_model.SecurityMaster{Name: "汇添富上证科创板综合ETF", FullName: "汇添富上证科创板综合ETF", AssetType: "ETF", RawJSON: []byte(`{"index_name":"科创综指"}`)}
	require.True(t, embeddedCodeNameMatches("科创综指ETF汇添富", composite))
	require.False(t, embeddedCodeNameMatches("医疗50ETF", chips), "digits are skipped, other characters still have to match")
	require.False(t, embeddedCodeNameMatches("三安光电50", db_model.SecurityMaster{Name: "士兰微", FullName: "士兰微"}), "only ETFs skip digits")
}

func TestETFConventionAliases(t *testing.T) {
	etf := func(code string, index string, manager string) db_model.SecurityMaster {
		return db_model.SecurityMaster{TSCode: code, AssetType: "ETF", IsActive: true, RawJSON: []byte(`{"index_name":"` + index + `","mgr_name":"` + manager + `"}`)}
	}
	snapshot := []db_model.SecurityMaster{
		etf("589350.SH", "科创芯片设计", "银华基金"),
		etf("588750.SH", "上证科创芯片", "汇添富基金"),
		etf("588200.SH", "上证科创芯片", "嘉实基金"),
		// Two ETFs of one manager on one index: neither takes the alias.
		etf("510300.SH", "沪深300", "华泰柏瑞基金"),
		etf("515330.SH", "沪深300", "华泰柏瑞基金"),
		etf("512100.SH", "中证1000", "南方基金"),
		{TSCode: "600519.SH", AssetType: "STOCK", IsActive: true},
	}
	owners := map[string]map[string]struct{}{"中证1000etf南方": {"999999.SH": {}}}
	amounts := map[string]float64{"589350.SH": 10, "588750.SH": 100, "588200.SH": 500, "510300.SH": 900, "515330.SH": 1}
	got := map[string]string{}
	for _, alias := range etfConventionAliases(snapshot, owners, amounts) {
		require.Equal(t, securityAliasTypeETFConvention, alias.AliasType)
		got[alias.Alias] = alias.TSCode
	}
	require.Equal(t, map[string]string{
		"科创芯片设计ETF银华":  "589350.SH",
		"上证科创芯片ETF汇添富": "588750.SH",
		"上证科创芯片ETF嘉实":  "588200.SH",
		"科创芯片设计ETF":    "589350.SH",
		"上证科创芯片ETF":    "588200.SH",
		"沪深300ETF":     "510300.SH",
	}, got, "the busiest ETF takes index+ETF; a taken or shared name is skipped; no amount, no index alias")
	require.Equal(t, "银华", etfManagerShortName("银华基金"))
	require.Equal(t, "易方达", etfManagerShortName("易方达基金管理有限公司"))
}
