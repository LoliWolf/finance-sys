package stats

import "math"

// maxShrinkageStrength caps the prior weight when the records show no spread
// between bloggers beyond chance: every estimate then sits at the overall
// level, and ties fall back to the sample count.
const maxShrinkageStrength = 1e6

// shrinkageGroup is one blogger's READY samples.
type shrinkageGroup struct {
	wins      int
	evaluated int
	excess    []float64
}

// shrinkagePrior holds empirical Bayes priors estimated from every blogger in
// the current filter. A blogger's own record gets half the weight once it has
// as many samples as the prior is worth, so a lucky 3 for 3 stays near the
// overall level while a long record keeps its own.
type shrinkagePrior struct {
	winReady bool
	winMean  float64
	// winStrength is the pseudo-sample count added at winMean.
	winStrength float64

	excessReady   bool
	excessMean    float64
	excessBetween float64
	excessWithin  float64
}

// estimateShrinkage fits both priors by the method of moments. Win rates use
// the one-way ANOVA estimate of the beta-binomial intra-class correlation;
// excess returns use the random-effects ANOVA estimate of the between-blogger
// variance. Both are deterministic and need at least two bloggers.
func estimateShrinkage(groups []shrinkageGroup) shrinkagePrior {
	var prior shrinkagePrior
	bloggers, total, wins, squares := 0, 0.0, 0.0, 0.0
	for _, group := range groups {
		if group.evaluated > 0 {
			bloggers++
			total += float64(group.evaluated)
			wins += float64(group.wins)
			squares += float64(group.evaluated) * float64(group.evaluated)
		}
	}
	if bloggers >= 2 {
		mean := wins / total
		prior.winReady, prior.winMean = true, mean
		variance := mean * (1 - mean)
		denominator := total - squares/total
		if variance == 0 || denominator <= 0 {
			prior.winStrength = maxShrinkageStrength
		} else {
			spread := 0.0
			for _, group := range groups {
				if group.evaluated > 0 {
					rate := float64(group.wins) / float64(group.evaluated)
					spread += float64(group.evaluated) * (rate - mean) * (rate - mean)
				}
			}
			correlation := (spread/variance - float64(bloggers-1)) / denominator
			prior.winStrength = strengthFromCorrelation(correlation)
		}
	}

	bloggers, count, sum, squares := 0, 0.0, 0.0, 0.0
	for _, group := range groups {
		if len(group.excess) > 0 {
			bloggers++
			count += float64(len(group.excess))
			squares += float64(len(group.excess)) * float64(len(group.excess))
			for _, value := range group.excess {
				sum += value
			}
		}
	}
	if bloggers >= 2 && count > float64(bloggers) {
		mean := sum / count
		within, between := 0.0, 0.0
		for _, group := range groups {
			if len(group.excess) == 0 {
				continue
			}
			groupMean := rawMean(group.excess)
			for _, value := range group.excess {
				within += (value - groupMean) * (value - groupMean)
			}
			between += float64(len(group.excess)) * (groupMean - mean) * (groupMean - mean)
		}
		within /= count - float64(bloggers)
		tau := (between - float64(bloggers-1)*within) / (count - squares/count)
		prior.excessReady, prior.excessMean = true, mean
		prior.excessWithin, prior.excessBetween = within, math.Max(0, tau)
	}
	return prior
}

func strengthFromCorrelation(correlation float64) float64 {
	switch {
	case correlation >= 1:
		return 0
	case correlation <= 1/(1+maxShrinkageStrength):
		return maxShrinkageStrength
	default:
		return 1/correlation - 1
	}
}

// shrunkWinRate is the posterior mean win rate; without a prior it is the raw
// rate.
func (p shrinkagePrior) shrunkWinRate(wins int, evaluated int) float64 {
	if !p.winReady {
		return ratio(wins, evaluated)
	}
	return round((float64(wins)+p.winStrength*p.winMean)/(float64(evaluated)+p.winStrength), 8)
}

// shrunkExcess is the posterior mean excess return, nil without samples.
func (p shrinkagePrior) shrunkExcess(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	mean := rawMean(values)
	if p.excessReady {
		weight := 0.0
		if p.excessBetween > 0 {
			weight = p.excessBetween / (p.excessBetween + p.excessWithin/float64(len(values)))
		}
		mean = p.excessMean + weight*(mean-p.excessMean)
	}
	value := round(mean, 8)
	return &value
}

// summary reports the priors in reader terms: the overall levels, the spread
// between bloggers, and the sample count at which a blogger's own record gets
// half the weight.
func (p shrinkagePrior) summary() ShrinkageSummary {
	var result ShrinkageSummary
	if p.winReady {
		mean, strength := round(p.winMean, 8), round(p.winStrength, 4)
		result.WinRatePriorMean, result.WinRateHalfWeightSamples = &mean, &strength
	}
	if p.excessReady {
		mean := round(p.excessMean, 8)
		between, within := round(math.Sqrt(p.excessBetween), 8), round(math.Sqrt(p.excessWithin), 8)
		result.ExcessPriorMean, result.ExcessBetweenSD, result.ExcessWithinSD = &mean, &between, &within
		halfWeight := maxShrinkageStrength
		if p.excessBetween > 0 {
			halfWeight = math.Min(maxShrinkageStrength, p.excessWithin/p.excessBetween)
		}
		halfWeight = round(halfWeight, 4)
		result.ExcessHalfWeightSamples = &halfWeight
	}
	return result
}

// rawMean is the unrounded mean; the estimates round once at the end.
func rawMean(values []float64) float64 {
	total := 0.0
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}
