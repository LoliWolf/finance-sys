package stats

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShrinkagePullsSmallRecordsTowardTheOverallRate(t *testing.T) {
	groups := []shrinkageGroup{{wins: 3, evaluated: 3}, {wins: 60, evaluated: 100}}
	for index := 0; index < 20; index++ {
		groups = append(groups, shrinkageGroup{wins: 3 + index%5, evaluated: 10})
	}
	prior := estimateShrinkage(groups)
	require.True(t, prior.winReady)
	require.Greater(t, prior.winStrength, 1.0)
	lucky, steady := prior.shrunkWinRate(3, 3), prior.shrunkWinRate(60, 100)
	require.Less(t, lucky, steady, "3 for 3 says less than 60 out of 100")
	require.Less(t, lucky, 1.0)
	require.Greater(t, lucky, prior.winMean)
}

func TestShrinkageWithoutSpreadCollapsesToTheMean(t *testing.T) {
	groups := []shrinkageGroup{{wins: 5, evaluated: 10}, {wins: 5, evaluated: 10}, {wins: 5, evaluated: 10}}
	prior := estimateShrinkage(groups)
	require.Equal(t, maxShrinkageStrength, prior.winStrength)
	require.InDelta(t, 0.5, prior.shrunkWinRate(5, 10), 1e-9)

	excess := estimateShrinkage([]shrinkageGroup{{excess: []float64{0.01, -0.01}}, {excess: []float64{0.02, -0.02}}})
	require.True(t, excess.excessReady)
	require.Zero(t, excess.excessBetween, "equal means leave no between-blogger spread")
	require.InDelta(t, 0, *excess.shrunkExcess([]float64{0.01, -0.01}), 1e-12)
}

func TestShrinkageKeepsClearlySeparatedRecords(t *testing.T) {
	prior := estimateShrinkage([]shrinkageGroup{
		{excess: []float64{0.05, 0.05, 0.05}},
		{excess: []float64{-0.05, -0.05, -0.05}},
	})
	require.True(t, prior.excessReady)
	require.InDelta(t, 0, prior.excessWithin, 1e-20)
	require.InDelta(t, 0.05, *prior.shrunkExcess([]float64{0.05, 0.05, 0.05}), 1e-12, "no noise means full weight on the record")
	require.Nil(t, prior.shrunkExcess(nil))

	none := estimateShrinkage([]shrinkageGroup{{wins: 1, evaluated: 2, excess: []float64{0.1}}})
	require.False(t, none.winReady, "one blogger cannot inform a prior")
	require.False(t, none.excessReady)
	require.InDelta(t, 0.5, none.shrunkWinRate(1, 2), 1e-12)
	require.InDelta(t, 0.1, *none.shrunkExcess([]float64{0.1}), 1e-12)
	summary := none.summary()
	require.Nil(t, summary.WinRatePriorMean)
	require.Nil(t, summary.ExcessHalfWeightSamples)
}
