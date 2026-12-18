package stats

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"finance-sys/internal/evaluation"
)

// PoolAccountKey identifies one desk account: the ingestion source type of
// its posts (2 Xueqiu, 3 Tonghuashun, 4 East Money) and its platform user id.
type PoolAccountKey struct {
	SourceType int
	UserID     int64
}

// poolDeskPrefixes are the file name prefixes the desks give their posts
// ("ths-<user id>-<post id>.txt"), by source type.
var poolDeskPrefixes = map[int]string{2: "xueqiu", 3: "ths", 4: "eastmoney"}

// PoolAccountOfFile reads the desk account from a desk document's file name.
func PoolAccountOfFile(sourceType int, fileName string) (PoolAccountKey, bool) {
	prefix, ok := poolDeskPrefixes[sourceType]
	if !ok {
		return PoolAccountKey{}, false
	}
	parts := strings.Split(fileName, "-")
	if len(parts) < 3 || parts[0] != prefix {
		return PoolAccountKey{}, false
	}
	userID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || userID <= 0 {
		return PoolAccountKey{}, false
	}
	return PoolAccountKey{SourceType: sourceType, UserID: userID}, true
}

// PoolAccountMetrics counts one desk account's articles inside a window:
// documents by article date, recommendation events by recommend date, and
// articles by their READY window outcomes. An article is evaluated once one
// of its recommendations is READY and won when its profitable
// recommendations outnumber the losing ones, as in the rankings.
type PoolAccountMetrics struct {
	Docs              int
	AnalyzedDocs      int
	RecommendedDocs   int
	EventCount        int
	LabelledEvents    int
	ReportEvents      int
	EvaluatedArticles int
	ArticleWins       int
	AvgExcess         *float64
}

// ReportShare is the share of labelled recommendations whose participation
// is REPORT (research and news lists); nil without labelled ones.
func (m PoolAccountMetrics) ReportShare() *float64 {
	if m.LabelledEvents == 0 {
		return nil
	}
	value := round(float64(m.ReportEvents)/float64(m.LabelledEvents), 8)
	return &value
}

// PoolCountsRequest bounds the window. AccountFrom moves the start later for
// single accounts, such as a trial counted from the day it began.
type PoolCountsRequest struct {
	From        time.Time
	To          time.Time
	WindowDays  int
	AccountFrom map[PoolAccountKey]time.Time
}

// PoolCounts holds every desk account seen in the window, plus each
// account's newest article date at any time.
type PoolCounts struct {
	Accounts        map[PoolAccountKey]*PoolAccountMetrics
	LastArticleDate map[PoolAccountKey]time.Time
}

// Account returns the account's metrics, zero when it had nothing.
func (c *PoolCounts) Account(key PoolAccountKey) PoolAccountMetrics {
	if metrics := c.Accounts[key]; metrics != nil {
		return *metrics
	}
	return PoolAccountMetrics{}
}

type poolDocumentRow struct {
	DocumentID  int64
	SourceType  int
	FileName    string
	ArticleDate time.Time
	Status      string
}

type poolEventRow struct {
	SourceDocumentID  int64
	ParticipationType string
	RecommendDate     time.Time
}

type poolDocument struct {
	account     PoolAccountKey
	articleDate time.Time
}

// PoolAccountCounts aggregates the stored posts of every desk account.
func (s *Service) PoolAccountCounts(ctx context.Context, request PoolCountsRequest) (*PoolCounts, error) {
	from, to := dateOnlyUTC(request.From), dateOnlyUTC(request.To)
	if to.Before(from) {
		return nil, fmt.Errorf("pool counts window ends %s before it starts %s", to.Format(time.DateOnly), from.Format(time.DateOnly))
	}
	var documents []poolDocumentRow
	err := s.db.WithContext(ctx).
		Table("external_document_ingestions AS e").
		Select("e.document_id, e.source_type, e.file_name, e.article_date, d.status").
		Joins("JOIN documents AS d ON d.id = e.document_id").
		Where("e.source_type IN ?", []int{2, 3, 4}).
		Order("e.id").
		Scan(&documents).Error
	if err != nil {
		return nil, fmt.Errorf("load desk documents: %w", err)
	}
	counts := &PoolCounts{Accounts: map[PoolAccountKey]*PoolAccountMetrics{}, LastArticleDate: map[PoolAccountKey]time.Time{}}
	inWindow := func(key PoolAccountKey, date time.Time) bool {
		date = dateOnlyUTC(date)
		start := from
		if accountFrom, ok := request.AccountFrom[key]; ok && dateOnlyUTC(accountFrom).After(start) {
			start = dateOnlyUTC(accountFrom)
		}
		return !date.Before(start) && !date.After(to)
	}
	metricsOf := func(key PoolAccountKey) *PoolAccountMetrics {
		metrics := counts.Accounts[key]
		if metrics == nil {
			metrics = &PoolAccountMetrics{}
			counts.Accounts[key] = metrics
		}
		return metrics
	}
	byDocument := make(map[int64]poolDocument, len(documents))
	for _, row := range documents {
		key, ok := PoolAccountOfFile(row.SourceType, row.FileName)
		if !ok {
			continue
		}
		if _, seen := byDocument[row.DocumentID]; seen {
			continue
		}
		byDocument[row.DocumentID] = poolDocument{account: key, articleDate: row.ArticleDate}
		if last, ok := counts.LastArticleDate[key]; !ok || row.ArticleDate.After(last) {
			counts.LastArticleDate[key] = dateOnlyUTC(row.ArticleDate)
		}
		if !inWindow(key, row.ArticleDate) {
			continue
		}
		metrics := metricsOf(key)
		metrics.Docs++
		switch row.Status {
		case "PLANNED":
			metrics.AnalyzedDocs++
			metrics.RecommendedDocs++
		case "INVALID":
			metrics.AnalyzedDocs++
		}
	}

	var events []poolEventRow
	err = s.db.WithContext(ctx).
		Table("recommendation_events AS re").
		Select("re.source_document_id, re.participation_type, re.recommend_date").
		Where("re.status <> ?", "SUPERSEDED").
		Where("re.recommend_date >= ? AND re.recommend_date <= ?", from, to).
		Scan(&events).Error
	if err != nil {
		return nil, fmt.Errorf("load recommendation events: %w", err)
	}
	for _, event := range events {
		document, ok := byDocument[event.SourceDocumentID]
		if !ok || !inWindow(document.account, event.RecommendDate) {
			continue
		}
		metrics := metricsOf(document.account)
		metrics.EventCount++
		if participation := strings.TrimSpace(event.ParticipationType); participation != "" {
			metrics.LabelledEvents++
			if participation == "REPORT" {
				metrics.ReportEvents++
			}
		}
	}

	if request.WindowDays > 0 {
		rows, err := s.metricRows(ctx, Filter{WindowDays: request.WindowDays, DateFrom: &from, DateTo: &to})
		if err != nil {
			return nil, fmt.Errorf("load window metrics: %w", err)
		}
		articles := map[int64]*articleTally{}
		excess := map[PoolAccountKey][]float64{}
		for _, row := range rows {
			document, ok := byDocument[row.SourceDocumentID]
			if !ok || !inWindow(document.account, row.RecommendDate) {
				continue
			}
			tally := articles[row.SourceDocumentID]
			if tally == nil {
				tally = &articleTally{}
				articles[row.SourceDocumentID] = tally
			}
			if evaluation.Status(row.Status) != evaluation.StatusReady {
				continue
			}
			tally.evaluated = true
			switch {
			case row.WinFlag != nil && *row.WinFlag:
				tally.profitable++
			case row.DirectionReturnRatio != nil && *row.DirectionReturnRatio < 0:
				tally.losing++
			}
			if row.ExcessReturnRatio != nil {
				excess[document.account] = append(excess[document.account], *row.ExcessReturnRatio)
			}
		}
		for documentID, tally := range articles {
			if !tally.evaluated {
				continue
			}
			metrics := metricsOf(byDocument[documentID].account)
			metrics.EvaluatedArticles++
			if tally.profitable > tally.losing {
				metrics.ArticleWins++
			}
		}
		for key, values := range excess {
			value := round(rawMean(values), 8)
			metricsOf(key).AvgExcess = &value
		}
	}
	return counts, nil
}

// PoolRecord is one account's article record for the shrinkage prior.
type PoolRecord struct {
	Wins      int
	Evaluated int
}

// PoolPrior is the empirical Bayes beta prior of article win rates over a
// set of accounts, fitted like the rankings' shrinkage: Strength pseudo
// articles at Mean. Without a prior (fewer than two accounts with evaluated
// articles) the Jeffreys prior Beta(1/2, 1/2) applies.
type PoolPrior struct {
	Ready    bool
	Mean     float64
	Strength float64
}

// FitPoolPrior fits the prior on the records.
func FitPoolPrior(records []PoolRecord) PoolPrior {
	groups := make([]shrinkageGroup, 0, len(records))
	for _, record := range records {
		groups = append(groups, shrinkageGroup{wins: record.Wins, evaluated: record.Evaluated})
	}
	prior := estimateShrinkage(groups)
	return PoolPrior{Ready: prior.winReady, Mean: prior.winMean, Strength: prior.winStrength}
}

// PoolWinRate is the posterior article win rate and its 95% equal-tailed
// interval.
type PoolWinRate struct {
	Mean  float64
	Lower float64
	Upper float64
}

// Estimate combines the prior with wins out of evaluated articles; ok is
// false without evaluated articles.
func (p PoolPrior) Estimate(wins int, evaluated int) (PoolWinRate, bool) {
	if evaluated <= 0 {
		return PoolWinRate{}, false
	}
	wins = max(0, min(wins, evaluated))
	alpha, beta := 0.5, 0.5
	if p.Ready && p.Mean > 0 && p.Mean < 1 {
		alpha, beta = p.Strength*p.Mean, p.Strength*(1-p.Mean)
	}
	alpha += float64(wins)
	beta += float64(evaluated - wins)
	return PoolWinRate{
		Mean:  round(alpha/(alpha+beta), 8),
		Lower: round(betaQuantile(0.025, alpha, beta), 8),
		Upper: round(betaQuantile(0.975, alpha, beta), 8),
	}, true
}

// Median is the middle value, nil for none.
func Median(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	value := median(values)
	return &value
}

// betaNormalLimit is the pseudo-sample size above which the beta posterior
// is replaced by its normal approximation: the prior can carry up to
// maxShrinkageStrength pseudo articles, where the continued fraction would
// only lose precision.
const betaNormalLimit = 5000

// betaQuantile solves I_x(alpha, beta) = p by bisection.
func betaQuantile(p float64, alpha float64, beta float64) float64 {
	if alpha+beta > betaNormalLimit {
		mean := alpha / (alpha + beta)
		spread := math.Sqrt(mean * (1 - mean) / (alpha + beta + 1))
		z := z975
		if p < 0.5 {
			z = -z
		}
		return clamp(mean+z*spread, 0, 1)
	}
	low, high := 0.0, 1.0
	for iteration := 0; iteration < 60; iteration++ {
		middle := (low + high) / 2
		if regularizedIncompleteBeta(middle, alpha, beta) < p {
			low = middle
		} else {
			high = middle
		}
	}
	return (low + high) / 2
}

// regularizedIncompleteBeta is I_x(a, b), evaluated by its continued
// fraction (Lentz's method) on the side where it converges fast.
func regularizedIncompleteBeta(x float64, a float64, b float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	logA, _ := math.Lgamma(a)
	logB, _ := math.Lgamma(b)
	logAB, _ := math.Lgamma(a + b)
	front := math.Exp(logAB - logA - logB + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1)/(a+b+2) {
		return front * betaContinuedFraction(x, a, b) / a
	}
	return 1 - front*betaContinuedFraction(1-x, b, a)/b
}

func betaContinuedFraction(x float64, a float64, b float64) float64 {
	const (
		maxIterations = 500
		epsilon       = 1e-15
		tiny          = 1e-300
	)
	guard := func(value float64) float64 {
		if math.Abs(value) < tiny {
			return tiny
		}
		return value
	}
	c, d := 1.0, 1/guard(1-(a+b)*x/(a+1))
	h := d
	for m := 1; m <= maxIterations; m++ {
		step, twice := float64(m), float64(2*m)
		numerator := step * (b - step) * x / ((a - 1 + twice) * (a + twice))
		d = 1 / guard(1+numerator*d)
		c = guard(1 + numerator/c)
		h *= d * c
		numerator = -(a + step) * (a + b + step) * x / ((a + twice) * (a + 1 + twice))
		d = 1 / guard(1+numerator*d)
		c = guard(1 + numerator/c)
		delta := d * c
		h *= delta
		if math.Abs(delta-1) < epsilon {
			break
		}
	}
	return h
}
