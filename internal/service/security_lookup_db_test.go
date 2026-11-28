//go:build cgo

package service_test

import (
	"context"
	"testing"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func lookupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&db_model.SecurityMaster{}, &db_model.SecurityAlias{}))
	masters := []db_model.SecurityMaster{
		{ID: 1, TSCode: "588170.SH", Symbol: "588170", Name: "华夏上证科创板半导体材料设备主题ETF", FullName: "华夏上证科创板半导体材料设备主题交易型开放式指数证券投资基金", Market: "SH", AssetType: "ETF"},
		{ID: 2, TSCode: "600460.SH", Symbol: "600460", Name: "士兰微", FullName: "杭州士兰微电子股份有限公司", Market: "SH", AssetType: "STOCK"},
		{ID: 3, TSCode: "600703.SH", Symbol: "600703", Name: "三安光电", FullName: "三安光电股份有限公司", Market: "SH", AssetType: "STOCK"},
		{ID: 4, TSCode: "000725.SZ", Symbol: "000725", Name: "京东方Ａ", FullName: "京东方科技集团股份有限公司", Market: "SZ", AssetType: "STOCK"},
		{ID: 5, TSCode: "000100.SZ", Symbol: "000100", Name: "TCL科技", FullName: "TCL科技集团股份有限公司", Market: "SZ", AssetType: "STOCK"},
		{ID: 6, TSCode: "002242.SZ", Symbol: "002242", Name: "九阳股份", FullName: "九阳股份有限公司", Market: "SZ", AssetType: "STOCK"},
	}
	for index := range masters {
		masters[index].ListStatus = "L"
		masters[index].IsActive = true
		masters[index].Source = "TEST"
		masters[index].RawJSON = []byte("{}")
	}
	require.NoError(t, db.Create(&masters).Error)
	return db
}

func TestLookupResolvesCodeWrittenInsideTheName(t *testing.T) {
	security := service.NewSecurityService(lookupTestDB(t), nil)
	ctx := context.Background()

	for raw, tsCode := range map[string]string{
		"科创半导体ETF华夏(588170)": "588170.SH",
		"$九阳股份(SZ002242)$":   "002242.SZ",
		"九阳股份（００２２４２）":       "002242.SZ",
	} {
		candidates, err := security.ResolveTrackableCandidates(ctx, raw, 5)
		require.NoError(t, err, raw)
		require.Len(t, candidates, 1, raw)
		require.Equal(t, tsCode, candidates[0].TSCode, raw)
		require.Equal(t, "embedded_code", candidates[0].MatchSource, raw)
	}

	// 600460 is 士兰微: a code that contradicts the written name resolves nothing.
	conflict, err := security.ResolveTrackableCandidates(ctx, "600460三安光电", 5)
	require.NoError(t, err)
	require.Empty(t, conflict)
	trackable, resolutions, err := service.NewCandidateAssembler(security, nil).Assemble(ctx, []domain.PlanIntent{testIntent("600460三安光电")})
	require.Error(t, err)
	require.Empty(t, trackable)
	require.Equal(t, domain.InstrumentResolutionStatusNotFound, resolutions[0].Status, "a terminal miss, not an ambiguity that retries daily")
}

func TestLookupFoldsFullWidthSpellings(t *testing.T) {
	db := lookupTestDB(t)
	require.NoError(t, db.Create(&db_model.SecurityAlias{SecurityMasterID: 4, AliasName: "京东方A", NormalizedAlias: service.NormalizeSecurityAlias("京东方A"), AliasType: "NAME_VARIANT", Source: "TEST", Confidence: 0.95, IsActive: true}).Error)
	security := service.NewSecurityService(db, nil)

	for raw, tsCode := range map[string]string{"ＴＣＬ科技": "000100.SZ", "京东方A": "000725.SZ", "京东方Ａ": "000725.SZ"} {
		candidates, err := security.ResolveTrackableCandidates(context.Background(), raw, 5)
		require.NoError(t, err, raw)
		require.Len(t, candidates, 1, raw)
		require.Equal(t, tsCode, candidates[0].TSCode, raw)
	}
}

func TestGeneratedAliasTypesAreWithdrawnAndExcluded(t *testing.T) {
	db := lookupTestDB(t)
	ctx := context.Background()
	for _, alias := range []db_model.SecurityAlias{
		{SecurityMasterID: 6, AliasName: "九阳", AliasType: "SHORT_NAME"},
		{SecurityMasterID: 4, AliasName: "京东方A", AliasType: "NAME_VARIANT"},
		{SecurityMasterID: 6, AliasName: "九阳股份有限公司", AliasType: "FULL_NAME"},
		{SecurityMasterID: 2, AliasName: "士兰", AliasType: "HISTORICAL_NAME"},
	} {
		alias.NormalizedAlias = service.NormalizeSecurityAlias(alias.AliasName)
		alias.Source, alias.Confidence, alias.IsActive = "TEST", 0.9, true
		require.NoError(t, db.Create(&alias).Error)
	}
	generated := []string{"NAME_VARIANT", "SHORT_NAME"}

	maintained, err := dal.SecurityAliases.QueryActiveExcludingAliasTypes(ctx, db, generated)
	require.NoError(t, err)
	require.Len(t, maintained, 2)
	for _, alias := range maintained {
		require.NotContains(t, generated, alias.AliasType)
	}

	require.NoError(t, dal.SecurityAliases.DeactivateByAliasTypes(ctx, db, generated))
	var active []db_model.SecurityAlias
	require.NoError(t, db.Where("is_active = ?", true).Order("id").Find(&active).Error)
	require.Len(t, active, 2)
	require.Equal(t, "FULL_NAME", active[0].AliasType)
	require.Equal(t, "HISTORICAL_NAME", active[1].AliasType)
}
