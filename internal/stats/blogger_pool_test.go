package stats

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegularizedIncompleteBetaMatchesClosedForms(t *testing.T) {
	for _, x := range []float64{0.01, 0.2, 0.5, 0.77, 0.99} {
		// I_x(1, b) = 1 - (1-x)^b and I_x(a, 1) = x^a.
		require.InDelta(t, 1-math.Pow(1-x, 3.5), regularizedIncompleteBeta(x, 1, 3.5), 1e-12)
		require.InDelta(t, math.Pow(x, 2.5), regularizedIncompleteBeta(x, 2.5, 1), 1e-12)
		// Symmetry: I_x(a, b) = 1 - I_{1-x}(b, a).
		require.InDelta(t, 1-regularizedIncompleteBeta(1-x, 7.2, 3.1), regularizedIncompleteBeta(x, 3.1, 7.2), 1e-12)
	}
	require.Zero(t, regularizedIncompleteBeta(0, 2, 2))
	require.Equal(t, 1.0, regularizedIncompleteBeta(1, 2, 2))
}

func TestBetaQuantileInvertsTheDistribution(t *testing.T) {
	require.InDelta(t, 0.3, betaQuantile(0.3, 1, 1), 1e-12, "Beta(1,1) is uniform")
	require.InDelta(t, 0.5, betaQuantile(0.5, 4, 4), 1e-12, "a symmetric beta's median is one half")
	require.InDelta(t, math.Pow(0.975, 1/3.0), betaQuantile(0.975, 3, 1), 1e-12)
	// Large pseudo-samples use the normal approximation around the mean.
	upper := betaQuantile(0.975, 600000, 400000)
	require.InDelta(t, 0.6+z975*math.Sqrt(0.24/1000001), upper, 1e-9)
}

func TestPoolPriorShrinksSmallRecords(t *testing.T) {
	_, ok := PoolPrior{}.Estimate(0, 0)
	require.False(t, ok, "no evaluated article, no estimate")

	// Without a prior the Jeffreys prior keeps 3 of 3 well below 100%.
	jeffreys, ok := PoolPrior{}.Estimate(3, 3)
	require.True(t, ok)
	require.InDelta(t, 3.5/4, jeffreys.Mean, 1e-8)
	require.Less(t, jeffreys.Lower, jeffreys.Mean)
	require.Less(t, jeffreys.Mean, jeffreys.Upper)

	prior := PoolPrior{Ready: true, Mean: 0.55, Strength: 10}
	lucky, _ := prior.Estimate(3, 3)
	require.InDelta(t, (3+5.5)/(3+10.0), lucky.Mean, 1e-8, "a lucky 3 of 3 stays near the pool")
	poor, _ := prior.Estimate(4, 30)
	require.Less(t, poor.Upper, 0.55, "4 of 30 is clearly below the pool even at its upper bound")
	fair, _ := prior.Estimate(14, 30)
	require.Greater(t, fair.Upper, 0.55, "14 of 30 is not clearly worse than the pool")
}

func TestFitPoolPriorNeedsTwoAccounts(t *testing.T) {
	require.False(t, FitPoolPrior([]PoolRecord{{Wins: 3, Evaluated: 5}}).Ready)
	prior := FitPoolPrior([]PoolRecord{{Wins: 3, Evaluated: 5}, {Wins: 9, Evaluated: 10}, {Wins: 2, Evaluated: 10}})
	require.True(t, prior.Ready)
	require.InDelta(t, 14.0/25, prior.Mean, 1e-8)
}

func TestPoolAccountOfFile(t *testing.T) {
	key, ok := PoolAccountOfFile(3, "ths-839457105-2434365635.txt")
	require.True(t, ok)
	require.Equal(t, PoolAccountKey{SourceType: 3, UserID: 839457105}, key)
	_, ok = PoolAccountOfFile(2, "ths-839457105-1.txt")
	require.False(t, ok, "the prefix must match the source")
	_, ok = PoolAccountOfFile(1, "openlist-1-2.txt")
	require.False(t, ok, "OpenList documents have no desk account")
	_, ok = PoolAccountOfFile(4, "eastmoney-x-1.txt")
	require.False(t, ok)
}
