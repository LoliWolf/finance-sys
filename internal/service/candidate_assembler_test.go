package service_test

import (
	"context"
	"testing"

	"finance-sys/internal/domain"
	"finance-sys/internal/service"

	"github.com/stretchr/testify/require"
)

type fakeSecurityLookup map[string]domain.SecurityLookupResult

func (f fakeSecurityLookup) Lookup(_ context.Context, query string) (domain.SecurityLookupResult, error) {
	return f[query], nil
}

func TestCandidateAssemblerResolvesDirectAndAliasAndSkipsUntrackable(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"新易盛": {
			Query:      "新易盛",
			Normalized: "新易盛",
			DirectMatches: []domain.SecurityMaster{{
				TSCode:     "300502.SZ",
				Symbol:     "300502",
				Name:       "新易盛",
				Market:     "SZ",
				AssetType:  "STOCK",
				ListStatus: "L",
				IsActive:   true,
			}},
		},
		"旭创": {
			Query:      "旭创",
			Normalized: "旭创",
			AliasMatches: []domain.SecurityAliasMatch{{
				Alias: domain.SecurityAlias{Alias: "旭创"},
				Security: domain.SecurityMaster{
					TSCode:     "300308.SZ",
					Symbol:     "300308",
					Name:       "中际旭创",
					Market:     "SZ",
					AssetType:  "STOCK",
					ListStatus: "L",
					IsActive:   true,
				},
			}},
		},
	}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{
		testIntent("新易盛"),
		testIntent("旭创"),
		testIntent("CPO板块"),
	})
	require.NoError(t, err)
	require.Len(t, trackable, 2)
	require.Equal(t, "300502.SZ", trackable[0].TSCode)
	require.Equal(t, "300502", trackable[0].Symbol)
	require.Equal(t, "新易盛", trackable[0].SecurityName)
	require.Equal(t, "300308.SZ", trackable[1].TSCode)
	require.Equal(t, "旭创", trackable[1].RawSymbol)

	require.Len(t, resolutions, 3)
	require.Equal(t, domain.InstrumentResolutionStatusResolved, resolutions[0].Status)
	require.Equal(t, domain.InstrumentResolutionStatusResolved, resolutions[1].Status)
	require.Equal(t, domain.InstrumentResolutionStatusUntrackable, resolutions[2].Status)
	require.Equal(t, domain.InstrumentTargetKindSector, resolutions[2].TargetKind)
}

func TestCandidateAssemblerRejectsNotFound(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{
		testIntent("不存在的股票简称"),
	})
	require.ErrorContains(t, err, `security not found for instrument "不存在的股票简称"`)
	require.Empty(t, trackable)
	require.Len(t, resolutions, 1)
	require.Equal(t, domain.InstrumentResolutionStatusNotFound, resolutions[0].Status)
}

func TestCandidateAssemblerResolvesEastmoneySectorWithoutTradingPlanSemantics(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"CPO板块": {
			Query:      "CPO板块",
			Normalized: "cpo板块",
			DirectMatches: []domain.SecurityMaster{{
				TSCode:     "BK1128.DC",
				Symbol:     "BK1128",
				Name:       "CPO概念",
				Market:     "DC",
				AssetType:  "SECTOR",
				SectorType: "CONCEPT",
				ListStatus: "L",
				IsActive:   true,
			}},
		},
	}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{testIntent("CPO板块")})

	require.NoError(t, err)
	require.Len(t, trackable, 1)
	require.Equal(t, domain.AssetTypeSector, trackable[0].AssetType)
	require.Equal(t, domain.MarketDC, trackable[0].Market)
	require.Equal(t, "BK1128.DC", trackable[0].TSCode)
	require.Equal(t, domain.InstrumentTargetKindSector, resolutions[0].TargetKind)
}

func TestCandidateAssemblerKeepsResolvedTargetsWhenSomeTargetsAreNotFound(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"ValidCo": {
			Query:      "ValidCo",
			Normalized: "validco",
			DirectMatches: []domain.SecurityMaster{{
				TSCode:    "600001.SH",
				Symbol:    "600001",
				Name:      "Valid Co",
				Market:    "SH",
				AssetType: "STOCK",
				IsActive:  true,
			}},
		},
	}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{
		testIntent("ValidCo"),
		testIntent("MissingCo"),
	})

	require.NoError(t, err)
	require.Len(t, trackable, 1)
	require.Equal(t, "600001.SH", trackable[0].TSCode)
	require.Len(t, resolutions, 2)
	require.Equal(t, domain.InstrumentResolutionStatusResolved, resolutions[0].Status)
	require.Equal(t, domain.InstrumentResolutionStatusNotFound, resolutions[1].Status)
	require.Equal(t, "no active security matched", resolutions[1].Reason)
}

func TestCandidateAssemblerKeepsResolvedTargetsWhenSomeTargetsAreAmbiguous(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"ValidCo": {
			Query:      "ValidCo",
			Normalized: "validco",
			DirectMatches: []domain.SecurityMaster{{
				TSCode:    "600001.SH",
				Symbol:    "600001",
				Name:      "Valid Co",
				Market:    "SH",
				AssetType: "STOCK",
				IsActive:  true,
			}},
		},
		"DuplicateName": {
			Query:      "DuplicateName",
			Normalized: "duplicatename",
			DirectMatches: []domain.SecurityMaster{{
				TSCode:    "600002.SH",
				Symbol:    "600002",
				Name:      "Duplicate A",
				Market:    "SH",
				AssetType: "STOCK",
				IsActive:  true,
			}},
			AliasMatches: []domain.SecurityAliasMatch{{
				Alias: domain.SecurityAlias{Alias: "DuplicateName"},
				Security: domain.SecurityMaster{
					TSCode:    "600003.SH",
					Symbol:    "600003",
					Name:      "Duplicate B",
					Market:    "SH",
					AssetType: "STOCK",
					IsActive:  true,
				},
			}},
		},
	}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{
		testIntent("ValidCo"),
		testIntent("DuplicateName"),
	})

	require.NoError(t, err)
	require.Len(t, trackable, 1)
	require.Equal(t, "600001.SH", trackable[0].TSCode)
	require.Len(t, resolutions, 2)
	require.Equal(t, domain.InstrumentResolutionStatusResolved, resolutions[0].Status)
	require.Equal(t, domain.InstrumentResolutionStatusAmbiguous, resolutions[1].Status)
	require.Equal(t, "matched 2 active securities", resolutions[1].Reason)
}

func TestCandidateAssemblerRejectsAmbiguousAlias(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"重名标的": {
			Query:      "重名标的",
			Normalized: "重名标的",
			AliasMatches: []domain.SecurityAliasMatch{
				{
					Alias: domain.SecurityAlias{Alias: "重名标的"},
					Security: domain.SecurityMaster{
						TSCode:    "999981.SH",
						Symbol:    "999981",
						Name:      "重名标的一号",
						Market:    "SH",
						AssetType: "STOCK",
					},
				},
				{
					Alias: domain.SecurityAlias{Alias: "重名标的"},
					Security: domain.SecurityMaster{
						TSCode:    "999982.SH",
						Symbol:    "999982",
						Name:      "重名标的二号",
						Market:    "SH",
						AssetType: "STOCK",
					},
				},
			},
		},
	}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{
		testIntent("重名标的"),
	})
	require.ErrorContains(t, err, `ambiguous instrument "重名标的": matched 2 active securities`)
	require.Empty(t, trackable)
	require.Len(t, resolutions, 1)
	require.Equal(t, domain.InstrumentResolutionStatusAmbiguous, resolutions[0].Status)
}

func TestCandidateAssemblerRejectsUntrackableOnly(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{
		testIntent("A股贵金属个股"),
	})
	require.ErrorContains(t, err, "no trackable securities resolved from 1 plan intents")
	require.Empty(t, trackable)
	require.Len(t, resolutions, 1)
	require.Equal(t, domain.InstrumentResolutionStatusUntrackable, resolutions[0].Status)
	require.Equal(t, domain.InstrumentTargetKindBroadPhrase, resolutions[0].TargetKind)
}

func TestCandidateAssemblerPrefersIndustryForSameNameSectors(t *testing.T) {
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"半导体": {
			Query:         "半导体",
			Normalized:    "半导体",
			DirectMatches: []domain.SecurityMaster{testSector("BK1036.DC", "半导体", "INDUSTRY")},
			AliasMatches: []domain.SecurityAliasMatch{
				{Alias: domain.SecurityAlias{Alias: "半导体"}, Security: testSector("BK0917.DC", "半导体概念", "CONCEPT")},
				{Alias: domain.SecurityAlias{Alias: "半导体"}, Security: testSector("BK1036.DC", "半导体", "INDUSTRY")},
			},
		},
	}, nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{testIntent("半导体")})

	require.NoError(t, err)
	require.Len(t, trackable, 1)
	require.Equal(t, "BK1036.DC", trackable[0].TSCode)
	require.Equal(t, "半导体", trackable[0].RawSymbol)
	require.Equal(t, domain.AssetTypeSector, trackable[0].AssetType)
	require.Equal(t, domain.MarketDC, trackable[0].Market)
	require.Len(t, resolutions, 1)
	require.Equal(t, domain.InstrumentResolutionStatusResolved, resolutions[0].Status)
	require.Equal(t, domain.InstrumentTargetKindSector, resolutions[0].TargetKind)
	require.Equal(t, "preferred industry sector index over same-name BK0917.DC", resolutions[0].Reason)
	require.Len(t, resolutions[0].Candidates, 1)
	require.Equal(t, "BK1036.DC", resolutions[0].Candidates[0].TSCode)
	require.Equal(t, domain.SectorTypeIndustry, resolutions[0].Candidates[0].SectorType)
}

func TestCandidateAssemblerKeepsAmbiguityUnlessOnlySectorsWithOneIndustry(t *testing.T) {
	cases := map[string]domain.SecurityLookupResult{
		"stock and sectors share a name": {
			DirectMatches: []domain.SecurityMaster{
				testStock("300024.SZ", "机器人"),
				testSector("BK1408.DC", "机器人", "INDUSTRY"),
			},
			AliasMatches: []domain.SecurityAliasMatch{{Security: testSector("BK1090.DC", "机器人概念", "CONCEPT")}},
		},
		"stock alias and concept": {
			DirectMatches: []domain.SecurityMaster{testSector("BK0704.DC", "无人机", "CONCEPT")},
			AliasMatches:  []domain.SecurityAliasMatch{{Security: testStock("688297.SH", "中无人机")}},
		},
		"etf and industry": {
			DirectMatches: []domain.SecurityMaster{testSector("BK1036.DC", "半导体", "INDUSTRY")},
			AliasMatches: []domain.SecurityAliasMatch{{Security: domain.SecurityMaster{
				TSCode: "512480.SH", Symbol: "512480", Name: "半导体ETF", Market: "SH", AssetType: "ETF", ListStatus: "L", IsActive: true,
			}}},
		},
		"two concepts without industry": {
			DirectMatches: []domain.SecurityMaster{testSector("BK0001.DC", "甲概念", "CONCEPT"), testSector("BK0002.DC", "乙概念", "CONCEPT")},
		},
		"two industries": {
			DirectMatches: []domain.SecurityMaster{testSector("BK0003.DC", "甲行业", "INDUSTRY"), testSector("BK0004.DC", "乙行业", "INDUSTRY")},
		},
	}
	for name, lookup := range cases {
		t.Run(name, func(t *testing.T) {
			lookup.Query = "重名"
			lookup.Normalized = "重名"
			assembler := service.NewCandidateAssembler(fakeSecurityLookup{"重名": lookup}, nil)

			trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{testIntent("重名")})

			require.ErrorContains(t, err, `ambiguous instrument "重名"`)
			require.Empty(t, trackable)
			require.Len(t, resolutions, 1)
			require.Equal(t, domain.InstrumentResolutionStatusAmbiguous, resolutions[0].Status)
			require.Greater(t, len(resolutions[0].Candidates), 1)
		})
	}
}

func testSector(tsCode string, name string, sectorType string) domain.SecurityMaster {
	return domain.SecurityMaster{
		TSCode:     tsCode,
		Symbol:     tsCode[:6],
		Name:       name,
		Market:     "DC",
		AssetType:  "SECTOR",
		SectorType: sectorType,
		ListStatus: "L",
		IsActive:   true,
	}
}

func testStock(tsCode string, name string) domain.SecurityMaster {
	return domain.SecurityMaster{
		TSCode:     tsCode,
		Symbol:     tsCode[:6],
		Name:       name,
		Market:     tsCode[len(tsCode)-2:],
		AssetType:  "STOCK",
		ListStatus: "L",
		IsActive:   true,
	}
}

func testIntent(symbol string) domain.PlanIntent {
	return domain.PlanIntent{
		Analyst:        "tester",
		Institution:    "integration",
		Symbol:         symbol,
		Direction:      domain.TradeDirectionLong,
		ReferencePrice: 88.8,
		Thesis:         "source text supports the recommendation",
		Evidence:       []domain.EvidenceSpan{{ChunkIndex: 0, Text: "source evidence"}},
		Risks:          []string{"volatility"},
		Confidence:     0.81,
	}
}

func TestCandidateAssemblerResolvesHKStocksAndPrefersTheAShareOfAnAHPair(t *testing.T) {
	aShare := domain.SecurityMaster{TSCode: "601318.SH", Symbol: "601318", Name: "中国平安", Market: "SH", AssetType: "STOCK", ListStatus: "L", IsActive: true}
	hShare := domain.SecurityMaster{TSCode: "02318.HK", Symbol: "02318", Name: "中国平安", Market: "HK", AssetType: "HK_STOCK", ListStatus: "L", IsActive: true}
	meituan := domain.SecurityMaster{TSCode: "03690.HK", Symbol: "03690", Name: "美团-W", Market: "HK", AssetType: "HK_STOCK", ListStatus: "L", IsActive: true}
	assembler := service.NewCandidateAssembler(fakeSecurityLookup{
		"中国平安":   {DirectMatches: []domain.SecurityMaster{aShare, hShare}},
		"中国平安H股": {AliasMatches: []domain.SecurityAliasMatch{{Alias: domain.SecurityAlias{Alias: "中国平安H股"}, Security: hShare}}},
		"美团":     {AliasMatches: []domain.SecurityAliasMatch{{Alias: domain.SecurityAlias{Alias: "美团"}, Security: meituan}}},
	}, nil)

	trackable, _, err := assembler.Assemble(context.Background(), []domain.PlanIntent{testIntent("中国平安"), testIntent("中国平安H股"), testIntent("美团")})
	require.NoError(t, err)
	require.Len(t, trackable, 3)
	require.Equal(t, "601318.SH", trackable[0].TSCode)
	require.Equal(t, domain.AssetTypeAShare, trackable[0].AssetType)
	require.Equal(t, "02318.HK", trackable[1].TSCode)
	require.Equal(t, domain.AssetTypeHKStock, trackable[1].AssetType)
	require.Equal(t, domain.MarketHK, trackable[1].Market)
	require.Equal(t, "03690.HK", trackable[2].TSCode)
}
