//go:build cgo

package service_test

import (
	"context"
	"testing"

	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Mirrors the production master data: the bare and 板块 aliases of a concept
// index collide with its same-name industry index.
func sectorPreferenceSecurityService(t *testing.T) *service.SecurityService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&db_model.SecurityMaster{}, &db_model.SecurityAlias{}))

	masters := []db_model.SecurityMaster{
		{ID: 1, TSCode: "BK1036.DC", Symbol: "BK1036", Name: "半导体", Market: "DC", AssetType: "SECTOR", SectorType: "INDUSTRY"},
		{ID: 2, TSCode: "BK0917.DC", Symbol: "BK0917", Name: "半导体概念", Market: "DC", AssetType: "SECTOR", SectorType: "CONCEPT"},
		{ID: 3, TSCode: "BK0704.DC", Symbol: "BK0704", Name: "无人机", Market: "DC", AssetType: "SECTOR", SectorType: "CONCEPT"},
		{ID: 4, TSCode: "688297.SH", Symbol: "688297", Name: "中无人机", Market: "SH", AssetType: "STOCK"},
	}
	for index := range masters {
		masters[index].ListStatus = "L"
		masters[index].IsActive = true
		masters[index].Source = "TEST"
		masters[index].RawJSON = []byte("{}")
	}
	require.NoError(t, db.Create(&masters).Error)
	aliases := []db_model.SecurityAlias{
		{SecurityMasterID: 1, AliasName: "半导体", NormalizedAlias: "半导体", AliasType: "SECTOR_VARIANT"},
		{SecurityMasterID: 1, AliasName: "半导体板块", NormalizedAlias: "半导体板块", AliasType: "SECTOR_VARIANT"},
		{SecurityMasterID: 2, AliasName: "半导体", NormalizedAlias: "半导体", AliasType: "SECTOR_VARIANT"},
		{SecurityMasterID: 2, AliasName: "半导体板块", NormalizedAlias: "半导体板块", AliasType: "SECTOR_VARIANT"},
		{SecurityMasterID: 4, AliasName: "无人机", NormalizedAlias: "无人机", AliasType: "MANUAL"},
	}
	for index := range aliases {
		aliases[index].Source = "TEST"
		aliases[index].Confidence = 0.95
		aliases[index].IsActive = true
	}
	require.NoError(t, db.Create(&aliases).Error)
	return service.NewSecurityService(db, nil)
}

func TestResolveTrackableCandidatesPrefersIndustryForSameNameSectors(t *testing.T) {
	security := sectorPreferenceSecurityService(t)
	ctx := context.Background()

	for _, query := range []string{"半导体", "半导体板块"} {
		candidates, err := security.ResolveTrackableCandidates(ctx, query, 5)
		require.NoError(t, err)
		require.Len(t, candidates, 1, query)
		require.Equal(t, "BK1036.DC", candidates[0].TSCode, query)
		require.Equal(t, domain.AssetTypeSector, candidates[0].AssetType, query)
		require.Equal(t, domain.SectorTypeIndustry, candidates[0].SectorType, query)
	}

	concept, err := security.ResolveTrackableCandidates(ctx, "半导体概念", 5)
	require.NoError(t, err)
	require.Len(t, concept, 1)
	require.Equal(t, "BK0917.DC", concept[0].TSCode)

	mixed, err := security.ResolveTrackableCandidates(ctx, "无人机", 5)
	require.NoError(t, err)
	require.Len(t, mixed, 2, "a name shared with a stock stays ambiguous")

	tradable, err := security.ResolveTradableCandidates(ctx, "半导体", 5)
	require.NoError(t, err)
	require.Empty(t, tradable)
}

func TestCandidateAssemblerUsesIndustryPreferenceWithLocalSecurityMaster(t *testing.T) {
	assembler := service.NewCandidateAssembler(sectorPreferenceSecurityService(t), nil)

	trackable, resolutions, err := assembler.Assemble(context.Background(), []domain.PlanIntent{testIntent("半导体板块"), testIntent("无人机")})

	require.NoError(t, err)
	require.Len(t, trackable, 1)
	require.Equal(t, "BK1036.DC", trackable[0].TSCode)
	require.Equal(t, domain.AssetTypeSector, trackable[0].AssetType)
	require.Len(t, resolutions, 2)
	require.Equal(t, domain.InstrumentResolutionStatusResolved, resolutions[0].Status)
	require.Equal(t, domain.InstrumentResolutionStatusAmbiguous, resolutions[1].Status)
}
