package stats

import (
	"testing"
	"time"

	"finance-sys/internal/dal"

	"github.com/stretchr/testify/require"
)

// The limit price rounds half up to the cent, as the exchanges price it.
func TestLimitUpCentsRoundHalfUp(t *testing.T) {
	for _, check := range []struct {
		preClose float64
		percent  int64
		cents    int64
	}{
		{1.35, 10, 149},   // 1.485
		{0.77, 10, 85},    // 0.847
		{10.05, 10, 1106}, // 11.055
		{1.25, 10, 138},   // 1.375
		{12.34, 20, 1481}, // 14.808
		{10, 30, 1300},
		{20.35, 10, 2239}, // 22.385
	} {
		require.Equal(t, check.cents, limitUpCents(check.preClose, check.percent), "%.2f +%d%%", check.preClose, check.percent)
	}
}

func TestASharePriceLimitFollowsTheBoard(t *testing.T) {
	for code, want := range map[string][2]int64{
		"600519.SH": {10, 5}, "000001.sz": {10, 5}, "002594.SZ": {10, 5},
		"300750.SZ": {20, 5}, "301236.SZ": {20, 5}, "302132.SZ": {20, 5},
		"688981.SH": {20, 5}, "689009.SH": {20, 5}, "830799.BJ": {30, 1},
	} {
		percent, free, ok := aSharePriceLimit(code)
		require.True(t, ok, code)
		require.Equal(t, want, [2]int64{percent, int64(free)}, code)
	}
	for _, code := range []string{"BK0145.DC", "00700.HK", "TS0018.SH", "885001.TI", "600519"} {
		_, _, ok := aSharePriceLimit(code)
		require.False(t, ok, code)
	}
}

// The check reads the last session before the entry: a close at the limit, a
// high at the limit that did not hold, or neither. It gives up on a stock
// without a bar that session, a fund, a new listing's free sessions and
// missing prices.
func TestSignalTapeJudgesTheLastSessionAgainstTheLimit(t *testing.T) {
	sessions := weekdays("2026-11-02", 30)
	bar := func(code string, session time.Time, preClose, high, close float64) dal.DailyChange {
		return dal.DailyChange{TSCode: code, TradeDate: session, PreClosePrice: preClose, HighPrice: high, ClosePrice: close, Amount: 100}
	}
	run := func(code string, until int, last dal.DailyChange) []dal.DailyChange {
		bars := make([]dal.DailyChange, 0, until+1)
		for index := 0; index < until; index++ {
			bars = append(bars, bar(code, sessions[index], 10, 10.2, 10))
		}
		return append(bars, last)
	}
	listed := sessions[25]
	long := date("2015-06-01")
	stock := tapeListing{assetType: "STOCK", listDate: &long}
	tape := &signalTape{sessions: sessions, bars: map[string][]dal.DailyChange{
		"600001.SH": run("600001.SH", 20, bar("600001.SH", sessions[20], 20.35, 22.39, 22.39)),
		"600002.SH": run("600002.SH", 20, bar("600002.SH", sessions[20], 20.35, 22.39, 21.5)),
		"600003.SH": run("600003.SH", 20, bar("600003.SH", sessions[20], 20.35, 22.38, 22.38)),
		"300001.SZ": run("300001.SZ", 20, bar("300001.SZ", sessions[20], 10, 11, 11)),
		"300002.SZ": run("300002.SZ", 20, bar("300002.SZ", sessions[20], 10, 12, 12)),
		"510500.SH": run("510500.SH", 20, bar("510500.SH", sessions[20], 1, 1.1, 1.1)),
		"600004.SH": run("600004.SH", 19, bar("600004.SH", sessions[19], 10, 11, 11)),
		"600005.SH": run("600005.SH", 20, bar("600005.SH", sessions[20], 10, 0, 11)),
		"603001.SH": {bar("603001.SH", sessions[25], 10, 14.4, 14.4), bar("603001.SH", sessions[26], 14.4, 17.28, 17.28)},
		"603002.SH": {bar("603002.SH", sessions[25], 10, 14.4, 14.4), bar("603002.SH", sessions[26], 14.4, 15.84, 15.84),
			bar("603002.SH", sessions[27], 15.84, 17.42, 17.42), bar("603002.SH", sessions[28], 17.42, 19.16, 19.16), bar("603002.SH", sessions[29], 19.16, 21.08, 21.08)},
	}, listings: map[string]tapeListing{
		"600001.SH": stock, "600002.SH": stock, "600003.SH": stock, "300001.SZ": stock, "300002.SZ": stock,
		"510500.SH": {assetType: "ETF", listDate: &long}, "600004.SH": stock, "600005.SH": stock,
		"603001.SH": {assetType: "STOCK", listDate: &listed}, "603002.SH": {assetType: "STOCK", listDate: &listed},
	}}
	entry := sessions[21]
	for code, want := range map[string]LimitUp{
		"600001.SH": LimitUpClosed,  // 20.35 × 1.1 = 22.385 → 22.39
		"600002.SH": LimitUpTouched, // reached 22.39, closed 21.50
		"600003.SH": LimitUpNone,    // a cent short
		"300001.SZ": LimitUpNone,    // ChiNext: 10% is half its limit
		"300002.SZ": LimitUpClosed,
		"510500.SH": LimitUpUnknown, // a fund has no stock listing
		"600004.SH": LimitUpUnknown, // no bar on the last session
		"600005.SH": LimitUpUnknown, // no high
		"600009.SH": LimitUpUnknown, // no bars at all
	} {
		require.Equal(t, want, tape.before(code, entry).LimitUp, code)
	}
	require.Equal(t, LimitUpUnknown, tape.before("603001.SH", sessions[27]).LimitUp, "its second session trades without a limit")
	require.Equal(t, LimitUpUnknown, tape.before("603002.SH", sessions[29]).LimitUp, "its fourth session trades without a limit")
	require.True(t, LimitUpClosed.Chase() && LimitUpTouched.Chase())
	require.False(t, LimitUpNone.Chase() || LimitUpUnknown.Chase())

	// The fifth session still trades free; from the sixth the limit applies.
	monday := date("2026-12-14")
	require.Equal(t, LimitUpUnknown, tape.before("603002.SH", monday).LimitUp, "its fifth session trades without a limit")
	sixth := &signalTape{sessions: append(append([]time.Time(nil), sessions...), monday), listings: tape.listings, bars: map[string][]dal.DailyChange{
		"603002.SH": append(append([]dal.DailyChange(nil), tape.bars["603002.SH"]...), bar("603002.SH", monday, 21.08, 23.19, 23.19)),
	}}
	require.Equal(t, LimitUpClosed, sixth.before("603002.SH", date("2026-12-15")).LimitUp, "its sixth session has the limit")
}
