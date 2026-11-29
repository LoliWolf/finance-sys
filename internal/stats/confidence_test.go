package stats

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWilsonIntervalPenalizesFewSamples(t *testing.T) {
	fewLower, fewUpper := wilsonInterval(3, 3)
	manyLower, manyUpper := wilsonInterval(50, 60)
	require.InDelta(t, 0.4385, *fewLower, 0.0001)
	require.InDelta(t, 1, *fewUpper, 0.0001)
	require.InDelta(t, 0.7197, *manyLower, 0.0001)
	require.InDelta(t, 0.9069, *manyUpper, 0.0001)
	require.Greater(t, *manyLower, *fewLower, "a long record outranks three lucky picks")

	lower, upper := wilsonInterval(0, 0)
	require.Nil(t, lower)
	require.Nil(t, upper)
}

func TestMeanIntervalUsesStudentT(t *testing.T) {
	lower, upper := meanInterval([]float64{0.1, 0.3})
	// mean 0.2, sample sd 0.1414, t(1) = 12.706
	require.InDelta(t, 0.2-12.7062*0.141421356/1.414213562, *lower, 0.0001)
	require.InDelta(t, 0.2+12.7062*0.141421356/1.414213562, *upper, 0.0001)

	lower, upper = meanInterval([]float64{0.1})
	require.Nil(t, lower)
	require.Nil(t, upper)
	require.InDelta(t, 1.9840, studentT975(100), 0.001)
}

func TestSpearmanHandlesTiesAndDegenerateInput(t *testing.T) {
	require.InDelta(t, 1, *spearman([]float64{1, 2, 3, 4}, []float64{10, 20, 30, 40}), 0.000001)
	require.InDelta(t, -1, *spearman([]float64{1, 2, 3, 4}, []float64{4, 3, 2, 1}), 0.000001)
	require.InDelta(t, 0.9487, *spearman([]float64{1, 2, 2, 3}, []float64{1, 2, 3, 4}), 0.0001)
	require.Nil(t, spearman([]float64{1, 2}, []float64{1, 2}), "fewer than three pairs")
	require.Nil(t, spearman([]float64{1, 1, 1}, []float64{1, 2, 3}), "a constant side has no ranking")
}
