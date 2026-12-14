package stats

import (
	"testing"
	"time"

	"finance-sys/internal/dal"

	"github.com/stretchr/testify/require"
)

func date(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

// weekdays lists count weekdays from start, as stand-in sessions.
func weekdays(start string, count int) []time.Time {
	days := make([]time.Time, 0, count)
	for day := date(start); len(days) < count; day = day.AddDate(0, 0, 1) {
		if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
			days = append(days, day)
		}
	}
	return days
}

// The price features read only bars before the entry, chain returns over the
// ex-rights reference close, and give up on a suspension.
func TestSignalTapeDescribesTheRunUpBeforeEntry(t *testing.T) {
	sessions := weekdays("2026-11-02", 23)
	bars := make([]dal.DailyChange, 0, len(sessions))
	close := 10.0
	for index, session := range sessions {
		previous := close
		close = previous * 1.01
		amount := 100.0
		if index == 21 {
			// A 10-for-10 bonus issue: the reference close halves, the return does not.
			previous, close = previous/2, previous/2*1.01
		}
		if index == 21 {
			amount = 300
		}
		bars = append(bars, dal.DailyChange{TSCode: "600001.SH", TradeDate: session, ClosePrice: close, PreClosePrice: previous, Amount: amount})
	}
	tape := &signalTape{bars: map[string][]dal.DailyChange{"600001.SH": bars}}

	// Bought at the open of session 22: sessions 0..21 are known.
	features := tape.before("600001.sh", sessions[22])
	require.NotNil(t, features.PreReturn5)
	require.InDelta(t, 1.01*1.01*1.01*1.01*1.01-1, *features.PreReturn5, 1e-8)
	require.InDelta(t, 0.01, *features.PrevReturn, 1e-8)
	require.NotNil(t, features.PreReturn20)
	require.InDelta(t, 3.0, *features.VolumeRatio, 1e-8, "300 against a baseline of 100")
	require.InDelta(t, (19*100.0+300)/20, *features.AvgAmount, 1e-8)

	// Too few sessions for the long run-up or the turnover baseline.
	early := tape.before("600001.SH", sessions[6])
	require.NotNil(t, early.PreReturn5)
	require.Nil(t, early.PreReturn20)
	require.Nil(t, early.VolumeRatio)

	// Three weeks without a bar is a suspension, not a run-up.
	require.Nil(t, tape.before("600001.SH", sessions[22].AddDate(0, 0, 21)).PreReturn5)
	require.Nil(t, tape.before("600009.SH", sessions[22]).PreReturn5, "no bars at all")

	// Sector indexes carry no reference close: the previous close stands in.
	index := &signalTape{bars: map[string][]dal.DailyChange{"885001.TI": {
		{TradeDate: sessions[0], ClosePrice: 100}, {TradeDate: sessions[1], ClosePrice: 110}, {TradeDate: sessions[2], ClosePrice: 99},
	}}}
	sector := index.before("885001.TI", sessions[3])
	require.InDelta(t, -0.1, *sector.PrevReturn, 1e-8)
	require.Nil(t, sector.PreReturn5)
}

func TestSignalStanceReadsTheThesisRegister(t *testing.T) {
	for thesis, want := range map[string]string{
		"作者叙述当日实际买入本川智能400手，属于实际买入记录。": signalStanceBought,
		"作者当日新进横河精密35000股，按试错仓管理。":     signalStanceBought,
		"作者明确表示继续持有指南针，属于继续持有意图。":      signalStanceHolding,
		"作者并未持有，属于关注性质的机会提示。":          signalStanceWatch,
		"研报投资建议中工程机械板块明确推荐标的。":         signalStanceReport,
		"与蓝箭电子同段，条件性参与：能涨停则图形不错。":      signalStanceConditional,
		"作者今日观察备选，震荡区间下边沿放量启动":         signalStanceWatch,
		"光储条目推荐标的。":                    signalStanceOther,
		"属于关注性质的机会提示，非无条件买入建议。":        signalStanceWatch,
	} {
		require.Equal(t, want, signalStance(thesis), thesis)
	}
}

// A symbol's bloggers count over the look-back ending on the anchor day; it
// is a first mention when nobody recommended it in the span before that.
func TestMentionFeaturesCountTheLookBackAndTheSpanBefore(t *testing.T) {
	mentions := []signalMention{
		{BloggerID: 1, RecommendDate: date("2026-12-10")},
		{BloggerID: 2, RecommendDate: date("2026-12-09")},
		{BloggerID: 1, RecommendDate: date("2026-12-08")},
		{BloggerID: 3, RecommendDate: date("2026-12-11")}, // after the anchor
	}
	bloggers, first := mentionFeatures(mentions, date("2026-12-10"), 3, 30)
	require.Equal(t, 2, bloggers)
	require.True(t, first)

	mentions = append(mentions, signalMention{BloggerID: 4, RecommendDate: date("2026-11-20")})
	_, first = mentionFeatures(mentions, date("2026-12-10"), 3, 30)
	require.False(t, first, "recommended 18 days before the look-back")
	_, first = mentionFeatures(mentions, date("2026-12-10"), 3, 10)
	require.True(t, first, "outside a 10-day span")
}

// Blogger records count only windows closed before the entry session, over
// the ranking look-back.
func TestBloggerRatesAsOfCutAtTheEntry(t *testing.T) {
	win, loss := true, false
	exit := func(value string) *time.Time {
		parsed := date(value)
		return &parsed
	}
	records := []signalRecord{
		{BloggerID: 1, RecommendDate: date("2026-12-01"), ExitDate: exit("2026-12-04"), WinFlag: &win},
		{BloggerID: 1, RecommendDate: date("2026-12-02"), ExitDate: exit("2026-12-07"), WinFlag: &win},
		// Closes on the entry day itself: unknown that morning.
		{BloggerID: 1, RecommendDate: date("2026-12-03"), ExitDate: exit("2026-12-08"), WinFlag: &loss},
		// Before the ranking look-back.
		{BloggerID: 3, RecommendDate: date("2026-10-01"), ExitDate: exit("2026-10-09"), WinFlag: &win},
	}
	// One blogger leaves no spread to estimate a prior from: raw rates.
	require.Equal(t, map[int64]float64{1: 1}, bloggerRatesAsOf(records, date("2026-12-08"), 30))
	require.InDelta(t, 2.0/3, bloggerRatesAsOf(records, date("2026-12-09"), 30)[1], 1e-8, "the loss is known a day later")

	// Several bloggers with no spread beyond chance all sit at the overall rate.
	for blogger := int64(4); blogger <= 6; blogger++ {
		records = append(records,
			signalRecord{BloggerID: blogger, RecommendDate: date("2026-12-01"), ExitDate: exit("2026-12-04"), WinFlag: &win},
			signalRecord{BloggerID: blogger, RecommendDate: date("2026-12-02"), ExitDate: exit("2026-12-07"), WinFlag: &loss})
	}
	rates := bloggerRatesAsOf(records, date("2026-12-08"), 30)
	require.Len(t, rates, 4)
	require.InDelta(t, rates[4], rates[1], 1e-5)
	require.InDelta(t, 5.0/8, rates[1], 1e-5)
}

// The same-day difference pairs each bucket's signals with every signal of
// the same entry session, so a bucket that merely fell on good days gains
// nothing; the halves must agree, over enough signals, for the difference to
// count as stable.
func TestSignalBucketStatsPairsSignalsByDay(t *testing.T) {
	days := weekdays("2026-12-01", 4)
	var units []*signalUnit
	add := func(day time.Time, ret float64, quiet bool) {
		ratio := 1.5
		if quiet {
			ratio = 0.5
		}
		units = append(units, &signalUnit{entry: day, ret: ret, win: ret > 0, price: signalPriceFeatures{VolumeRatio: &ratio}})
	}
	// Ten quiet signals a day beat twenty others by 2 points every day; the
	// first day is a good day for all of them.
	for index, day := range days {
		base := -0.01
		if index == 0 {
			base = 0.05
		}
		for range 10 {
			add(day, base+0.02, true)
			add(day, base, false)
			add(day, base, false)
		}
	}
	dayMeans := map[time.Time]float64{}
	for _, day := range days {
		var values []float64
		for _, unit := range units {
			if unit.entry.Equal(day) {
				values = append(values, unit.ret)
			}
		}
		dayMeans[day] = rawMean(values)
	}
	buckets := rangeBuckets([]float64{0.8}, []string{"缩量", "放量"}, func(unit *signalUnit) *float64 { return unit.price.VolumeRatio })
	quiet := signalBucketStats(buckets[0], units, dayMeans, days[2])
	require.Equal(t, 40, quiet.SignalCount)
	require.Equal(t, 4, quiet.DayCount)
	require.InDelta(t, 0.02-0.02/3, *quiet.SameDayDiff, 1e-8)
	require.InDelta(t, *quiet.SameDayDiff, *quiet.SameDayDiffLower, 1e-8, "the same gap every day")
	require.InDelta(t, *quiet.SameDayDiff, *quiet.FirstHalfDiff, 1e-8)
	require.InDelta(t, *quiet.SameDayDiff, *quiet.SecondHalfDiff, 1e-8)
	require.True(t, quiet.Stable)
	require.Equal(t, 0.8, *quiet.Upper)
	require.Nil(t, quiet.Lower)
	require.Equal(t, 1.0, *quiet.WinRate)

	loud := signalBucketStats(buckets[1], units, dayMeans, days[2])
	require.Equal(t, 80, loud.SignalCount)
	require.InDelta(t, -0.02/3, *loud.SameDayDiff, 1e-8)
	require.True(t, loud.Stable)

	// The same gap from one quiet signal a day is too few to call stable.
	var sample []*signalUnit
	for index := 0; index < len(units); index += 30 {
		sample = append(sample, units[index:index+3]...)
	}
	few := signalBucketStats(buckets[0], sample, dayMeans, days[2])
	require.Equal(t, 4, few.SignalCount)
	require.Greater(t, *few.SameDayDiffLower, 0.0)
	require.False(t, few.Stable)

	unknown := signalBucketStats(buckets[2], units, dayMeans, days[2])
	require.Zero(t, unknown.SignalCount)
	require.Nil(t, unknown.SameDayDiff)
}

func TestSignalRuleJudgesWhatWasKnown(t *testing.T) {
	cap5, capVolume := 0.2, 2.0
	rule := SignalRule{MaxPreReturn5D: &cap5, MaxVolumeRatio: &capVolume, MaxBloggers: 3, FirstMentionOnly: true, Sources: []string{"ths", "xueqiu"}}
	require.True(t, rule.Active())
	require.NoError(t, rule.Validate())
	quiet, run := 1.5, 0.1
	price := signalPriceFeatures{PreReturn5: &run, VolumeRatio: &quiet}
	ths := map[string]struct{}{"ths": {}}
	require.True(t, rule.accept(price, 3, true, ths, nil))
	require.False(t, rule.accept(price, 4, true, ths, nil), "too many bloggers")
	require.False(t, rule.accept(price, 1, false, ths, nil), "mentioned before")
	require.False(t, rule.accept(price, 1, true, map[string]struct{}{"eastmoney": {}}, nil), "another source")
	require.False(t, rule.accept(signalPriceFeatures{VolumeRatio: &quiet}, 1, true, ths, nil), "an unknown run-up fails the cap")
	hot := 2.0
	require.False(t, rule.accept(signalPriceFeatures{PreReturn5: &run, VolumeRatio: &hot}, 1, true, ths, nil), "the cap is exclusive")

	require.False(t, SignalRule{}.Active())
	require.True(t, SignalRule{}.accept(signalPriceFeatures{}, 99, false, nil, nil))
	bought := SignalRule{Participation: []string{"BUY", "HOLD"}}
	require.True(t, bought.Active())
	require.NoError(t, bought.Validate())
	require.True(t, bought.accept(price, 1, false, nil, map[string]struct{}{"HOLD": {}, "": {}}))
	require.False(t, bought.accept(price, 1, false, nil, map[string]struct{}{"WATCH": {}, "": {}}), "another type")
	require.ErrorIs(t, SignalRule{Participation: []string{"hold"}}.Validate(), ErrInvalidFilter)
	require.ErrorIs(t, SignalRule{Participation: []string{""}}.Validate(), ErrInvalidFilter, "unlabelled is not a rule")
	bad := -1.0
	require.ErrorIs(t, SignalRule{MaxPreReturn5D: &bad}.Validate(), ErrInvalidFilter)
	require.ErrorIs(t, SignalRule{MaxVolumeRatio: &bad}.Validate(), ErrInvalidFilter)
	require.ErrorIs(t, SignalRule{Sources: []string{"weibo"}}.Validate(), ErrInvalidFilter)
	require.ErrorIs(t, SignalRule{MaxBloggers: -1}.Validate(), ErrInvalidFilter)
}

func TestQuantileEdgesSplitByCount(t *testing.T) {
	var units []*signalUnit
	for index := 1; index <= 10; index++ {
		value := float64(index)
		units = append(units, &signalUnit{bloggerRecord: &value})
	}
	units = append(units, &signalUnit{})
	record := func(unit *signalUnit) *float64 { return unit.bloggerRecord }
	require.Equal(t, []float64{3, 5, 7, 9}, quantileEdges(units, record, 5))
	require.Nil(t, quantileEdges(units[:2], record, 5))
	require.Equal(t, "ths", signalSourceKey(3))
	require.Equal(t, "manual", signalSourceKey(0))
	require.Equal(t, "source_9", signalSourceKey(9))
	require.Equal(t, "雪球", signalSourceLabel("xueqiu"))
}
