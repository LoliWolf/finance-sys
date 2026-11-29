package stats

import (
	"math"
	"sort"
)

// z975 is the two-sided 95% standard normal quantile.
const z975 = 1.959963984540054

// tQuantile975 holds the two-sided 95% Student t quantiles for 1..30 degrees
// of freedom; beyond that the Cornish-Fisher expansion is accurate enough.
var tQuantile975 = [...]float64{
	12.7062, 4.3027, 3.1824, 2.7764, 2.5706, 2.4469, 2.3646, 2.3060, 2.2622, 2.2281,
	2.2010, 2.1788, 2.1604, 2.1448, 2.1314, 2.1199, 2.1098, 2.1009, 2.0930, 2.0860,
	2.0796, 2.0739, 2.0687, 2.0639, 2.0595, 2.0555, 2.0518, 2.0484, 2.0452, 2.0423,
}

// wilsonInterval is the 95% Wilson score interval of successes out of n. It
// stays inside [0,1] and widens with few samples, which is why ranking by its
// lower bound keeps 3 wins out of 3 below 50 wins out of 60.
func wilsonInterval(successes int, n int) (*float64, *float64) {
	if n <= 0 {
		return nil, nil
	}
	p := float64(successes) / float64(n)
	z2 := z975 * z975
	denominator := 1 + z2/float64(n)
	center := (p + z2/(2*float64(n))) / denominator
	half := z975 * math.Sqrt(p*(1-p)/float64(n)+z2/(4*float64(n)*float64(n))) / denominator
	lower := round(math.Max(0, center-half), 8)
	upper := round(math.Min(1, center+half), 8)
	return &lower, &upper
}

// meanInterval is the 95% Student t interval of the sample mean; it needs at
// least two samples.
func meanInterval(values []float64) (*float64, *float64) {
	n := len(values)
	if n < 2 {
		return nil, nil
	}
	mean := 0.0
	for _, value := range values {
		mean += value
	}
	mean /= float64(n)
	squares := 0.0
	for _, value := range values {
		squares += (value - mean) * (value - mean)
	}
	half := studentT975(n-1) * math.Sqrt(squares/float64(n-1)) / math.Sqrt(float64(n))
	lower := round(mean-half, 8)
	upper := round(mean+half, 8)
	return &lower, &upper
}

func studentT975(degrees int) float64 {
	if degrees <= len(tQuantile975) {
		return tQuantile975[degrees-1]
	}
	df := float64(degrees)
	z := z975
	return z + (z*z*z+z)/(4*df) + (5*math.Pow(z, 5)+16*z*z*z+3*z)/(96*df*df)
}

// spearman is the Spearman rank correlation with average ranks for ties. It
// returns nil with fewer than three pairs or when either side is constant.
func spearman(left []float64, right []float64) *float64 {
	if len(left) != len(right) || len(left) < 3 {
		return nil
	}
	leftRanks, rightRanks := averageRanks(left), averageRanks(right)
	n := float64(len(left))
	meanRank := (n + 1) / 2
	covariance, leftVariance, rightVariance := 0.0, 0.0, 0.0
	for index := range leftRanks {
		l, r := leftRanks[index]-meanRank, rightRanks[index]-meanRank
		covariance += l * r
		leftVariance += l * l
		rightVariance += r * r
	}
	if leftVariance == 0 || rightVariance == 0 {
		return nil
	}
	value := round(covariance/math.Sqrt(leftVariance*rightVariance), 6)
	return &value
}

func averageRanks(values []float64) []float64 {
	order := make([]int, len(values))
	for index := range order {
		order[index] = index
	}
	sort.SliceStable(order, func(i, j int) bool { return values[order[i]] < values[order[j]] })
	ranks := make([]float64, len(values))
	for start := 0; start < len(order); {
		end := start
		for end+1 < len(order) && values[order[end+1]] == values[order[start]] {
			end++
		}
		rank := float64(start+end)/2 + 1
		for position := start; position <= end; position++ {
			ranks[order[position]] = rank
		}
		start = end + 1
	}
	return ranks
}
